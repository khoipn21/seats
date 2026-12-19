package seats

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type eventSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Thumbnail string    `json:"thumbnail"`
	StartsAt  time.Time `json:"startsAt"`
	Capacity  int       `json:"capacity"`
	Confirmed int       `json:"confirmed"`
	Waiting   int       `json:"waiting"`
	Status    string    `json:"status"`
	Closed    bool      `json:"closed"`
	Listed    bool      `json:"listed"`
}

const summarySelect = `
		SELECT e.id, e.title, e.thumbnail, e.starts_at, e.capacity, e.status, e.listed,
		       e.starts_at <= statement_timestamp() OR e.status = 'canceled' AS closed,
		       count(r.id)
		FROM events e LEFT JOIN registrations r ON r.event_id = e.id`

func (s *server) directory(w http.ResponseWriter, r *http.Request) {
	s.writeSummaries(w, r, summarySelect+`
		WHERE e.listed AND e.status = 'open' AND e.starts_at > statement_timestamp()
		GROUP BY e.id ORDER BY e.starts_at, e.id`)
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireOrganizer(w, r)
	if !ok {
		return
	}
	s.writeSummaries(w, r, summarySelect+`
		WHERE e.organizer_id = $1
		GROUP BY e.id ORDER BY closed, e.starts_at, e.id`, user.ID)
}

func (s *server) writeSummaries(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	rows, err := s.db.Query(r.Context(), query, args...)
	if err != nil {
		storeError(w, err)
		return
	}
	defer rows.Close()
	events := []eventSummary{}
	for rows.Next() {
		var e eventSummary
		var total int
		if err := rows.Scan(&e.ID, &e.Title, &e.Thumbnail, &e.StartsAt, &e.Capacity,
			&e.Status, &e.Listed, &e.Closed, &total); err != nil {
			storeError(w, err)
			return
		}
		e.StartsAt = e.StartsAt.UTC()
		e.Confirmed = min(total, e.Capacity)
		e.Waiting = total - e.Confirmed
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]eventSummary{"events": events})
}

func (s *server) managedEvent(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireOrganizer(w, r)
	if !ok {
		return
	}
	// Organizer access never confers permission to act as a guest.
	e, err := readEvent(r.Context(), s.db, r.PathValue("id"), nil, &user.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

type eventInput struct {
	Title       string          `json:"title"`
	StartsAt    string          `json:"startsAt"`
	Capacity    int             `json:"capacity"`
	Description json.RawMessage `json:"description"`
	Listed      json.RawMessage `json:"listed"`
}

func (input eventInput) validate(w http.ResponseWriter) (eventDetails, bool) {
	title := strings.TrimSpace(input.Title)
	if !validText(title, 100) {
		problem(w, http.StatusBadRequest, "Enter an event title between 1 and 100 characters.")
		return eventDetails{}, false
	}
	start, err := time.Parse(time.RFC3339, input.StartsAt)
	if err != nil || !timestampPattern.MatchString(input.StartsAt) || start.UTC().Year() > 9999 {
		problem(w, http.StatusBadRequest, "Enter a valid start date and time with a time zone.")
		return eventDetails{}, false
	}
	if input.Capacity < 1 || input.Capacity > 1000 {
		problem(w, http.StatusBadRequest, "Enter a whole number of seats between 1 and 1000.")
		return eventDetails{}, false
	}
	var listed bool
	if input.Listed != nil && (string(input.Listed) == "null" || json.Unmarshal(input.Listed, &listed) != nil) {
		problem(w, http.StatusBadRequest, "Choose whether to list the event on the homepage.")
		return eventDetails{}, false
	}
	description, err := normalizeDescription(input.Description)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return eventDetails{}, false
	}
	return eventDetails{
		title: title, start: start.UTC().Truncate(time.Microsecond), capacity: input.Capacity,
		description: description, listed: listed,
	}, true
}

func (s *server) create(w http.ResponseWriter, r *http.Request, user organizer, input eventInput, photo []byte) {
	details, ok := input.validate(w)
	if !ok {
		return
	}
	var err error
	details.thumbnail, err = s.prepareThumbnail(r.Context(), "", user.ID, 0, details.start, photo)
	if err != nil {
		storeError(w, err)
		return
	}
	e, err := s.createEvent(r.Context(), user.ID, details)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *server) edit(w http.ResponseWriter, r *http.Request, user organizer, fields map[string]json.RawMessage, photo []byte) {
	// Require exactly one form of edit, including rejecting extra null fields.
	var edit eventEdit
	if json.Unmarshal(fields["version"], &edit.version) != nil || edit.version < 1 {
		problem(w, http.StatusBadRequest, "Include the event version.")
		return
	}
	id := r.PathValue("id")
	if status, present := fields["status"]; present {
		if len(fields) != 2 || photo != nil || json.Unmarshal(status, &edit.status) != nil ||
			(edit.status != "open" && edit.status != "paused" && edit.status != "canceled") {
			problem(w, http.StatusBadRequest, "Choose a valid event status.")
			return
		}
	} else {
		var input eventInput
		input.Description, edit.setDescription = fields["description"]
		delete(fields, "description")
		input.Listed, edit.setListed = fields["listed"]
		delete(fields, "listed")
		if remove, present := fields["removeThumbnail"]; present {
			if string(remove) == "null" || json.Unmarshal(remove, &edit.removeThumbnail) != nil ||
				(edit.removeThumbnail && photo != nil) {
				problem(w, http.StatusBadRequest, "Choose whether to remove or replace the thumbnail.")
				return
			}
			delete(fields, "removeThumbnail")
		}
		if len(fields) != 4 || json.Unmarshal(fields["title"], &input.Title) != nil ||
			json.Unmarshal(fields["startsAt"], &input.StartsAt) != nil || json.Unmarshal(fields["capacity"], &input.Capacity) != nil {
			problem(w, http.StatusBadRequest, "Send either a status or a title, start time and capacity.")
			return
		}
		var ok bool
		edit.details, ok = input.validate(w)
		if !ok {
			return
		}
		var err error
		edit.details.thumbnail, err = s.prepareThumbnail(r.Context(), id, user.ID, edit.version, edit.details.start, photo)
		if err != nil {
			storeError(w, err)
			return
		}
	}
	e, err := s.editEvent(r.Context(), id, user.ID, edit)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

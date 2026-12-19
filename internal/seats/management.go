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
	StartsAt  time.Time `json:"startsAt"`
	Capacity  int       `json:"capacity"`
	Confirmed int       `json:"confirmed"`
	Waiting   int       `json:"waiting"`
	Status    string    `json:"status"`
	Closed    bool      `json:"closed"`
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireOrganizer(w, r)
	if !ok {
		return
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT e.id, e.title, e.starts_at, e.capacity, e.status,
		       e.starts_at <= statement_timestamp() OR e.status = 'canceled' AS closed,
		       count(r.id)
		FROM events e LEFT JOIN registrations r ON r.event_id = e.id
		WHERE e.organizer_id = $1
		GROUP BY e.id ORDER BY closed, e.starts_at, e.id`, user.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	defer rows.Close()
	events := []eventSummary{}
	for rows.Next() {
		var e eventSummary
		var total int
		if err := rows.Scan(&e.ID, &e.Title, &e.StartsAt, &e.Capacity, &e.Status, &e.Closed, &total); err != nil {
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
	Title    string `json:"title"`
	StartsAt string `json:"startsAt"`
	Capacity int    `json:"capacity"`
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
	return eventDetails{title: title, start: start.UTC().Truncate(time.Microsecond), capacity: input.Capacity}, true
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireOrganizer(w, r)
	if !ok {
		return
	}
	var input eventInput
	if !readJSON(w, r, &input) {
		return
	}
	details, ok := input.validate(w)
	if !ok {
		return
	}
	e, err := s.createEvent(r.Context(), user.ID, details)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *server) edit(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireOrganizer(w, r)
	if !ok {
		return
	}
	// Require exactly one form of edit, including rejecting extra null fields.
	var fields map[string]json.RawMessage
	if !readJSON(w, r, &fields) {
		return
	}
	var edit eventEdit
	if json.Unmarshal(fields["version"], &edit.version) != nil || edit.version < 1 {
		problem(w, http.StatusBadRequest, "Include the event version.")
		return
	}
	var input eventInput
	switch {
	case len(fields) == 2 && json.Unmarshal(fields["status"], &edit.status) == nil:
		if edit.status != "open" && edit.status != "paused" && edit.status != "canceled" {
			problem(w, http.StatusBadRequest, "Choose a valid event status.")
			return
		}
	case len(fields) == 4 && json.Unmarshal(fields["title"], &input.Title) == nil &&
		json.Unmarshal(fields["startsAt"], &input.StartsAt) == nil && json.Unmarshal(fields["capacity"], &input.Capacity) == nil:
		edit.details, ok = input.validate(w)
		if !ok {
			return
		}
	default:
		problem(w, http.StatusBadRequest, "Send either a status or a title, start time and capacity.")
		return
	}
	e, err := s.editEvent(r.Context(), r.PathValue("id"), user.ID, edit)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

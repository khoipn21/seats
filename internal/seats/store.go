package seats

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_initial.sql
var bootstrap string

//go:embed migrations/002_organizers.sql
var organizerSchema string

//go:embed migrations/003_event_controls.sql
var eventSchema string

//go:embed migrations/004_event_content.sql
var contentSchema string

//go:embed migrations/005_event_directory.sql
var directorySchema string

// Migrate initializes the schema and demo together, safely across repeated starts.
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	return writeTx(ctx, db, func(tx pgx.Tx) error {
		for _, migration := range [...]string{bootstrap, organizerSchema, eventSchema, contentSchema, directorySchema} {
			if _, err := tx.Exec(ctx, migration); err != nil {
				return err
			}
		}
		return nil
	})
}

func writeTx(ctx context.Context, db *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
}

var (
	errEvent        = errors.New("Event not found. Check the link and try again.")
	errRegistration = errors.New("Registration not found for this browser. Refresh the event to see the current list.")
	errStart        = errors.New("Choose a start time in the future.")
	errClosed       = errors.New("This event has started. Registration and cancellation are closed.")
	errPaused       = errors.New("Signups are paused for this event.")
	errCanceled     = errors.New("This event has been canceled.")
	errDuplicate    = errors.New("That email is already registered for this event.")
)

type event struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	StartsAt  time.Time `json:"startsAt"`
	Capacity  int       `json:"capacity"`
	SeatsLeft int       `json:"seatsLeft"`
	Status    string    `json:"status"`
	Revision  int64     `json:"revision"`
	Version   int64     `json:"version"`
	Closed    bool      `json:"closed"`
	Listed    bool      `json:"listed"`
	Attendees []guest   `json:"attendees"`
	Waitlist  []guest   `json:"waitlist"`

	Description json.RawMessage `json:"description"`
	Thumbnail   string          `json:"thumbnail"`
}

type guest struct {
	Name           string `json:"name"`
	RegistrationID string `json:"registrationId,omitempty"`
}

type signup struct {
	Event          event  `json:"event"`
	RegistrationID string `json:"registrationId"`
	Status         string `json:"status"`
	Position       int    `json:"position,omitempty"`
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// A single statement gives GET a consistent snapshot. Foreign IDs never leave SQL.
// Send the document on the first row only, even for an unbounded waitlist.
func readEvent(ctx context.Context, db queryer, id string, owner []byte, organizerID *int64) (event, error) {
	rows, err := db.Query(ctx, `
		SELECT e.title, e.starts_at, e.capacity, e.status, e.revision, e.version, e.listed,
		       e.starts_at <= statement_timestamp() OR e.status = 'canceled',
		       CASE WHEN row_number() OVER (ORDER BY r.id) = 1 THEN e.description END, e.thumbnail,
		       COALESCE(r.name, ''), CASE WHEN r.owner_hash = $2 THEN r.id::text ELSE '' END
		FROM events e LEFT JOIN registrations r ON r.event_id = e.id
		WHERE e.id = $1 AND ($3::bigint IS NULL OR e.organizer_id = $3)
		ORDER BY r.id`, id, owner, organizerID)
	if err != nil {
		return event{}, err
	}
	defer rows.Close()
	e := event{ID: id}
	roster := []guest{}
	var description []byte
	for rows.Next() {
		var g guest
		if err := rows.Scan(&e.Title, &e.StartsAt, &e.Capacity, &e.Status, &e.Revision, &e.Version,
			&e.Listed, &e.Closed, &description, &e.Thumbnail, &g.Name, &g.RegistrationID); err != nil {
			return event{}, err
		}
		if description != nil {
			e.Description = description
		}
		if g.Name != "" { // An empty event produces one LEFT JOIN row with no guest.
			roster = append(roster, g)
		}
	}
	if err := rows.Err(); err != nil {
		return event{}, err
	}
	if e.Capacity == 0 {
		return event{}, errEvent
	}
	e.StartsAt = e.StartsAt.UTC()
	n := min(e.Capacity, len(roster))
	e.Attendees, e.Waitlist = roster[:n:n], roster[n:]
	e.SeatsLeft = e.Capacity - n
	return e, nil
}

type lockedEvent struct {
	organizerID int64
	status      string
	version     int64
	eventDetails
}

// Every roster and settings write takes this lock before deciding who can
// change what. Check the clock in a fresh statement after any lock wait.
func lockEvent(ctx context.Context, tx pgx.Tx, id string, organizerID *int64) (lockedEvent, error) {
	var current lockedEvent
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(organizer_id, 0), status, version, title, starts_at, capacity,
		       CASE WHEN $2::bigint IS NOT NULL THEN description END, thumbnail, listed
		FROM events WHERE id = $1 AND ($2::bigint IS NULL OR organizer_id = $2)
		FOR UPDATE`, id, organizerID).Scan(
		&current.organizerID, &current.status, &current.version, &current.title, &current.start, &current.capacity,
		(*[]byte)(&current.description), &current.thumbnail, &current.listed)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedEvent{}, errEvent
	}
	if err != nil {
		return lockedEvent{}, err
	}
	if organizerID != nil {
		if err := lockOrganizer(ctx, tx, *organizerID); err != nil {
			return lockedEvent{}, err
		}
	}
	if current.status == "canceled" {
		return lockedEvent{}, errCanceled
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return lockedEvent{}, err
	}
	if !current.start.After(now) {
		return lockedEvent{}, errClosed
	}
	return current, nil
}

func (s *server) changeRegistration(ctx context.Context, id string, owner []byte, change func(pgx.Tx, string) error) (event, error) {
	var e event
	var organizerID int64
	err := writeTx(ctx, s.db, func(tx pgx.Tx) error {
		current, err := lockEvent(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		organizerID = current.organizerID
		if err := change(tx, current.status); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE events SET revision = revision + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		e, err = readEvent(ctx, tx, id, owner, nil)
		return err
	})
	if err != nil {
		return event{}, err
	}
	s.updates.eventChanged(id, organizerID, e.Listed && e.Status == "open")
	return e, nil
}

func (s *server) register(ctx context.Context, id string, owner []byte, name, email string) (signup, error) {
	// Scope duplicate detection to one event. This digest is not proof of ownership.
	emailHash := sha256.Sum256([]byte(id + "\x00" + email))
	var registrationID string
	e, err := s.changeRegistration(ctx, id, owner, func(tx pgx.Tx, status string) error {
		if status == "paused" {
			return errPaused
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO registrations (event_id, name, email_hash, owner_hash)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (event_id, email_hash) DO NOTHING RETURNING id::text`,
			id, name, emailHash[:], owner).Scan(&registrationID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errDuplicate
		}
		return err
	})
	if err != nil {
		return signup{}, err
	}
	// The event lock and uncached sequence put this registration last.
	result := signup{Event: e, RegistrationID: registrationID, Status: "confirmed"}
	if n := len(e.Waitlist); n > 0 {
		result.Status, result.Position = "waitlisted", n
	}
	return result, nil
}

func (s *server) withdraw(ctx context.Context, id string, owner []byte, registrationID int64) (event, error) {
	return s.changeRegistration(ctx, id, owner, func(tx pgx.Tx, _ string) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM registrations WHERE event_id = $1 AND id = $2 AND owner_hash = $3`,
			id, registrationID, owner)
		if err == nil && tag.RowsAffected() == 0 {
			return errRegistration
		}
		return err
	})
}

package seats

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_initial.sql
var bootstrap string

// Migrate initializes the schema and demo together, safely across repeated starts.
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	return writeTx(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, bootstrap)
		return err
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
	errDuplicate    = errors.New("That email is already registered for this event.")
)

type event struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	StartsAt  time.Time `json:"startsAt"`
	Capacity  int       `json:"capacity"`
	SeatsLeft int       `json:"seatsLeft"`
	Closed    bool      `json:"closed"`
	Attendees []guest   `json:"attendees"`
	Waitlist  []guest   `json:"waitlist"`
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

func createEvent(ctx context.Context, db *pgxpool.Pool, title string, start time.Time, capacity int) (event, error) {
	e := event{
		ID: rand.Text(), Title: title, StartsAt: start.UTC().Truncate(time.Microsecond),
		Capacity: capacity, SeatsLeft: capacity, Attendees: []guest{}, Waitlist: []guest{},
	}
	err := writeTx(ctx, db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO events (id, title, starts_at, capacity)
			SELECT $1, $2, $3::timestamptz, $4 WHERE $3 > clock_timestamp()`,
			e.ID, e.Title, e.StartsAt, e.Capacity)
		if err == nil && tag.RowsAffected() == 0 {
			return errStart
		}
		return err
	})
	return e, err
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// A single statement gives GET a consistent snapshot. Foreign IDs never leave SQL.
func readEvent(ctx context.Context, db queryer, id string, owner []byte) (event, error) {
	rows, err := db.Query(ctx, `
		SELECT e.title, e.starts_at, e.capacity, e.starts_at <= statement_timestamp(),
		       COALESCE(r.name, ''), CASE WHEN r.owner_hash = $2 THEN r.id::text ELSE '' END
		FROM events e LEFT JOIN registrations r ON r.event_id = e.id
		WHERE e.id = $1 ORDER BY r.id`, id, owner)
	if err != nil {
		return event{}, err
	}
	defer rows.Close()
	e := event{ID: id}
	roster := []guest{}
	for rows.Next() {
		var g guest
		if err := rows.Scan(&e.Title, &e.StartsAt, &e.Capacity, &e.Closed, &g.Name, &g.RegistrationID); err != nil {
			return event{}, err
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

func changeRegistration(ctx context.Context, db *pgxpool.Pool, id string, owner []byte, change func(pgx.Tx) error) (event, error) {
	var e event
	err := writeTx(ctx, db, func(tx pgx.Tx) error {
		// Serialize this event before allocating an ID. The next READ COMMITTED
		// statement sees the previous writer's commit and the time after waiting.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		var closed bool
		err := tx.QueryRow(ctx, `SELECT starts_at <= clock_timestamp() FROM events WHERE id = $1`, id).Scan(&closed)
		if errors.Is(err, pgx.ErrNoRows) {
			return errEvent
		}
		if err != nil {
			return err
		}
		if closed {
			return errClosed
		}
		if err := change(tx); err != nil {
			return err
		}
		e, err = readEvent(ctx, tx, id, owner)
		return err
	})
	return e, err
}

func register(ctx context.Context, db *pgxpool.Pool, id string, owner []byte, name, email string) (signup, error) {
	// Scope duplicate detection to one event. This digest is not proof of ownership.
	emailHash := sha256.Sum256([]byte(id + "\x00" + email))
	var registrationID string
	e, err := changeRegistration(ctx, db, id, owner, func(tx pgx.Tx) error {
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

func withdraw(ctx context.Context, db *pgxpool.Pool, id string, owner []byte, registrationID int64) (event, error) {
	return changeRegistration(ctx, db, id, owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM registrations WHERE event_id = $1 AND id = $2 AND owner_hash = $3`,
			id, registrationID, owner)
		if err == nil && tag.RowsAffected() == 0 {
			return errRegistration
		}
		return err
	})
}

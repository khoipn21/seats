package seats

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	errInactiveOrganizer = errors.New("Sign in again to manage events.")
	errStaleVersion      = errors.New("This event has changed. Review the latest details and try again.")
	errTransition        = errors.New("The event already has that status.")
	errCapacity          = errors.New("Capacity cannot be lower than the number of confirmed guests.")
)

type eventDetails struct {
	title    string
	start    time.Time
	capacity int
}

type eventEdit struct {
	version int64
	status  string
	details eventDetails
}

// A revoke either wins before this check or waits until the write commits.
func lockOrganizer(ctx context.Context, tx pgx.Tx, id int64) error {
	tag, err := tx.Exec(ctx, `SELECT 1 FROM organizers WHERE id = $1 AND revoked_at IS NULL FOR SHARE`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return errInactiveOrganizer
	}
	return err
}

func (s *server) createEvent(ctx context.Context, organizerID int64, details eventDetails) (event, error) {
	e := event{
		ID: rand.Text(), Title: details.title, StartsAt: details.start, Capacity: details.capacity,
		SeatsLeft: details.capacity, Attendees: []guest{}, Waitlist: []guest{},
	}
	err := writeTx(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockOrganizer(ctx, tx, organizerID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO events (id, title, starts_at, capacity, organizer_id)
			SELECT $1, $2, $3::timestamptz, $4, $5 WHERE $3 > clock_timestamp()
			RETURNING status, revision, version`,
			e.ID, e.Title, e.StartsAt, e.Capacity, organizerID).Scan(&e.Status, &e.Revision, &e.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errStart
		}
		return err
	})
	if err != nil {
		return event{}, err
	}
	s.updates.eventChanged(e.ID, organizerID)
	return e, nil
}

func (s *server) editEvent(ctx context.Context, id string, organizerID int64, edit eventEdit) (event, error) {
	var e event
	err := writeTx(ctx, s.db, func(tx pgx.Tx) error {
		current, err := lockEvent(ctx, tx, id, &organizerID)
		if err != nil {
			return err
		}
		if current.version != edit.version {
			return errStaleVersion
		}
		if edit.status != "" {
			if edit.status == current.status {
				return errTransition
			}
			_, err = tx.Exec(ctx, `
				UPDATE events SET status = $2, revision = revision + 1, version = version + 1
				WHERE id = $1`, id, edit.status)
		} else if edit.details.title != current.title || edit.details.capacity != current.capacity ||
			!edit.details.start.Equal(current.start) {
			err = updateDetails(ctx, tx, id, current.capacity, edit.details)
		}
		if err != nil {
			return err
		}
		e, err = readEvent(ctx, tx, id, nil, &organizerID)
		return err
	})
	if err != nil {
		return event{}, err
	}
	if e.Version != edit.version {
		s.updates.eventChanged(id, organizerID)
	}
	return e, nil
}

func updateDetails(ctx context.Context, tx pgx.Tx, id string, capacity int, next eventDetails) error {
	if next.capacity < capacity {
		// A decrease displaces a confirmed guest iff the roster extends beyond
		// the new capacity. No need to count an arbitrarily long waitlist.
		var displaces bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM registrations WHERE event_id = $1 OFFSET $2)`,
			id, next.capacity).Scan(&displaces)
		if err != nil {
			return err
		}
		if displaces {
			return errCapacity
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE events SET title = $2, starts_at = $3, capacity = $4,
		       revision = revision + 1, version = version + 1
		WHERE id = $1 AND $3::timestamptz > clock_timestamp()`, id, next.title, next.start, next.capacity)
	if err == nil && tag.RowsAffected() == 0 {
		return errStart
	}
	return err
}

package seats

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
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
	title       string
	start       time.Time
	capacity    int
	description json.RawMessage
	thumbnail   string
	listed      bool
}

type eventEdit struct {
	version         int64
	status          string
	details         eventDetails
	setDescription  bool
	setListed       bool
	removeThumbnail bool
}

// A revoke either wins before this check or waits until the write commits.
func lockOrganizer(ctx context.Context, tx pgx.Tx, id int64) error {
	tag, err := tx.Exec(ctx, `SELECT 1 FROM organizers WHERE id = $1 AND revoked_at IS NULL FOR SHARE`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return errInactiveOrganizer
	}
	return err
}

// Preflight expensive uploads without holding locks. The write transaction
// rechecks ownership, version and the database clock after staging.
func (s *server) prepareThumbnail(ctx context.Context, id string, organizerID, version int64, start time.Time, photo []byte) (string, error) {
	if photo == nil {
		return "", nil
	}
	var now time.Time
	if version == 0 { // Creating an event.
		if err := s.db.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return "", err
		}
	} else {
		var currentVersion int64
		var status string
		var currentStart time.Time
		err := s.db.QueryRow(ctx, `
			SELECT version, status, starts_at, clock_timestamp()
			FROM events WHERE id = $1 AND organizer_id = $2`, id, organizerID).
			Scan(&currentVersion, &status, &currentStart, &now)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errEvent
		}
		if err != nil {
			return "", err
		}
		if status == "canceled" {
			return "", errCanceled
		}
		if !currentStart.After(now) {
			return "", errClosed
		}
		if currentVersion != version {
			return "", errStaleVersion
		}
	}
	if !start.After(now) {
		return "", errStart
	}
	return s.stageThumbnail(ctx, photo)
}

func (s *server) createEvent(ctx context.Context, organizerID int64, details eventDetails) (event, error) {
	e := event{
		ID: rand.Text(), Title: details.title, StartsAt: details.start, Capacity: details.capacity,
		Description: details.description, Thumbnail: details.thumbnail, Listed: details.listed,
		SeatsLeft: details.capacity, Attendees: []guest{}, Waitlist: []guest{},
	}
	err := writeTx(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockOrganizer(ctx, tx, organizerID); err != nil {
			return err
		}
		if e.Thumbnail != "" {
			if err := changeThumbnail(ctx, tx, "", e.Thumbnail); err != nil {
				return err
			}
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO events (id, title, starts_at, capacity, organizer_id, description, thumbnail, listed)
			SELECT $1, $2, $3::timestamptz, $4, $5, $6, $7, $8 WHERE $3 > clock_timestamp()
			RETURNING status, revision, version`,
			e.ID, e.Title, e.StartsAt, e.Capacity, organizerID, e.Description, e.Thumbnail, e.Listed).
			Scan(&e.Status, &e.Revision, &e.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errStart
		}
		return err
	})
	if err != nil {
		if details.thumbnail != "" {
			s.discardThumbnail(details.thumbnail)
		}
		return event{}, err
	}
	s.updates.eventChanged(e.ID, organizerID, e.Listed)
	return e, nil
}

func (s *server) editEvent(ctx context.Context, id string, organizerID int64, edit eventEdit) (event, error) {
	var e event
	var previousThumbnail string
	var wasPublished bool
	err := writeTx(ctx, s.db, func(tx pgx.Tx) error {
		current, err := lockEvent(ctx, tx, id, &organizerID)
		if err != nil {
			return err
		}
		wasPublished = current.listed && current.status == "open"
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
		} else {
			next := edit.details
			if !edit.setListed {
				next.listed = current.listed
			}
			if !edit.setDescription {
				next.description = current.description
			}
			if next.thumbnail == "" && !edit.removeThumbnail {
				next.thumbnail = current.thumbnail
			}
			if next.thumbnail != current.thumbnail {
				if err := changeThumbnail(ctx, tx, current.thumbnail, next.thumbnail); err != nil {
					return err
				}
				previousThumbnail = current.thumbnail
			}
			if next.title != current.title || next.capacity != current.capacity || !next.start.Equal(current.start) ||
				next.listed != current.listed || next.thumbnail != current.thumbnail || !bytes.Equal(next.description, current.description) {
				err = updateDetails(ctx, tx, id, current.capacity, next)
			}
		}
		if err != nil {
			return err
		}
		e, err = readEvent(ctx, tx, id, nil, &organizerID)
		return err
	})
	if err != nil {
		if edit.details.thumbnail != "" {
			s.discardThumbnail(edit.details.thumbnail)
		}
		return event{}, err
	}
	if e.Version != edit.version {
		s.updates.eventChanged(id, organizerID, wasPublished || (e.Listed && e.Status == "open"))
	}
	if previousThumbnail != "" {
		s.discardThumbnail(previousThumbnail)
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
		UPDATE events SET title = $2, starts_at = $3, capacity = $4, description = $5, thumbnail = $6,
		       listed = $7, revision = revision + 1, version = version + 1
		WHERE id = $1 AND $3::timestamptz > clock_timestamp()`,
		id, next.title, next.start, next.capacity, next.description, next.thumbnail, next.listed)
	if err == nil && tag.RowsAffected() == 0 {
		return errStart
	}
	return err
}

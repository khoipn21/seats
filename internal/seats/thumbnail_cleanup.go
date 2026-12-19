package seats

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const queueThumbnail = `INSERT INTO thumbnail_cleanup (key) VALUES ($1)`

func (s *server) trackThumbnail(ctx context.Context, key string) error {
	_, err := s.db.Exec(ctx, queueThumbnail, key)
	return err
}

// Only unclaimed objects have cleanup rows. Transfer ownership in the event
// transaction so a rollback also restores the previous cleanup state.
func changeThumbnail(ctx context.Context, tx pgx.Tx, previous, next string) error {
	if next != "" {
		tag, err := tx.Exec(ctx, `DELETE FROM thumbnail_cleanup WHERE key = $1`, next)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("thumbnail is no longer staged")
		}
	}
	if previous != "" {
		_, err := tx.Exec(ctx, queueThumbnail, previous)
		return err
	}
	return nil
}

func (s *server) discardThumbnail(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// An ambiguous commit may still be resolving. UPDATE waits for the event
	// transaction's DELETE and affects no rows if the attachment committed.
	tag, err := s.db.Exec(ctx, `UPDATE thumbnail_cleanup SET retry_at = DEFAULT WHERE key = $1`, key)
	if err != nil {
		log.Print("Could not claim thumbnail for cleanup; leaving it for retry.")
		return
	}
	if tag.RowsAffected() == 1 {
		removeClaimedThumbnail(ctx, s.db, s.images, key)
	}
}

func removeClaimedThumbnail(ctx context.Context, db *pgxpool.Pool, images ThumbnailStore, key string) {
	if err := images.remove(ctx, key); err != nil {
		log.Printf("Thumbnail removal failed (%T); leaving it for retry.", err)
		return
	}
	if _, err := db.Exec(ctx, `DELETE FROM thumbnail_cleanup WHERE key = $1`, key); err != nil {
		log.Print("Could not acknowledge thumbnail removal; leaving it for retry.")
	}
}

// RetryThumbnailCleanup reclaims abandoned uploads and retries failed deletes.
func RetryThumbnailCleanup(ctx context.Context, db *pgxpool.Pool, images ThumbnailStore) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	// Drain overdue work on startup as well as on the regular interval.
	for ctx.Err() == nil {
		keys, err := claimDueThumbnails(ctx, db)
		if err != nil {
			log.Print("Could not claim pending thumbnails for cleanup.")
		} else {
			for _, key := range keys {
				if ctx.Err() != nil {
					return
				}
				attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
				removeClaimedThumbnail(attempt, db, images, key)
				cancel()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func claimDueThumbnails(ctx context.Context, db *pgxpool.Pool) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, `
		WITH due AS (
			SELECT key FROM thumbnail_cleanup WHERE retry_at <= now()
			ORDER BY retry_at LIMIT 16 FOR UPDATE SKIP LOCKED
		)
		UPDATE thumbnail_cleanup c SET retry_at = DEFAULT
		FROM due WHERE c.key = due.key RETURNING c.key`)
	if err != nil {
		return nil, err
	}
	// Finish the statement and release all locks before touching storage.
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

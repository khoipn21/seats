package seats_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/khoipn21/seats/internal/seats"
)

func insertDirectoryEvent(t *testing.T, db *pgxpool.Pool, id, title string, startsAt time.Time, status string, listed bool) {
	t.Helper()
	if _, err := db.Exec(t.Context(), `
		INSERT INTO events (id, title, starts_at, capacity, status, listed)
		VALUES ($1, $2, $3, 2, $4, $5)`, id, title, startsAt, status, listed); err != nil {
		t.Fatal(err)
	}
}

func TestPublicDirectoryFiltersAndOrdersEvents(t *testing.T) {
	db, owner := setup(t)
	if _, err := db.Exec(t.Context(), `UPDATE events SET listed = false WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	insertDirectoryEvent(t, db, "directory-sooner", "Sooner", now.Add(1*time.Hour), "open", true)
	insertDirectoryEvent(t, db, "directory-alpha", "Alpha", now.Add(2*time.Hour), "open", true)
	insertDirectoryEvent(t, db, "directory-beta", "Beta", now.Add(2*time.Hour), "open", true)
	insertDirectoryEvent(t, db, "directory-paused", "Paused", now.Add(3*time.Hour), "paused", true)
	insertDirectoryEvent(t, db, "directory-opted-out", "Opted out", now.Add(4*time.Hour), "open", false)
	insertDirectoryEvent(t, db, "directory-canceled", "Canceled", now.Add(5*time.Hour), "canceled", true)
	insertDirectoryEvent(t, db, "directory-past", "Past", now.Add(-1*time.Hour), "open", true)
	if _, err := db.Exec(t.Context(), `
		INSERT INTO events (id, title, starts_at, capacity)
		VALUES ('directory-legacy', 'Legacy', $1, 2)`, now.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}

	visitor := &browser{handler: owner.handler}
	got := decode[eventSummaries](t, visitor.request("GET", "/api/events", ""), http.StatusOK)
	if len(got.Events) != 3 {
		t.Fatalf("directory returned %d events, want 3: %+v", len(got.Events), got.Events)
	}
	want := []struct {
		id, title string
		startsAt  time.Time
	}{
		{"directory-sooner", "Sooner", now.Add(1 * time.Hour)},
		{"directory-alpha", "Alpha", now.Add(2 * time.Hour)},
		{"directory-beta", "Beta", now.Add(2 * time.Hour)},
	}
	for i, event := range got.Events {
		if event.ID != want[i].id || event.Title != want[i].title || !event.Listed || event.Status != "open" || event.Closed || event.Capacity != 2 || event.Confirmed != 0 || event.Waiting != 0 {
			t.Fatalf("directory event %d = %+v, want listed open summary for %s", i, event, want[i].id)
		}
		if !event.StartsAt.Equal(want[i].startsAt.Truncate(time.Microsecond)) {
			t.Fatalf("directory event %d starts at %s, want %s", i, event.StartsAt, want[i].startsAt)
		}
	}
}

func TestUnlistedAndPastEventsRemainDirectlyAccessibleAndDirectoryCanBeEmpty(t *testing.T) {
	db, owner := setup(t)
	if _, err := db.Exec(t.Context(), `UPDATE events SET listed = false WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `
		INSERT INTO events (id, title, starts_at, capacity, listed)
		VALUES ('directory-link-only', 'Link only', clock_timestamp() + interval '1 hour', 1, false),
		       ('directory-link-past', 'Past link', clock_timestamp() - interval '1 hour', 1, false)`); err != nil {
		t.Fatal(err)
	}

	visitor := &browser{handler: owner.handler}
	if got := decode[eventSummaries](t, visitor.request("GET", "/api/events", ""), http.StatusOK); len(got.Events) != 0 {
		t.Fatalf("empty directory returned %+v", got.Events)
	}
	linkOnly := get(t, visitor, "/api/events/directory-link-only")
	if linkOnly.ID != "directory-link-only" || linkOnly.Listed {
		t.Fatalf("unlisted direct link changed: %+v", linkOnly)
	}
	past := get(t, visitor, "/api/events/directory-link-past")
	if past.ID != "directory-link-past" || past.Listed || !past.Closed {
		t.Fatalf("past direct link changed: %+v", past)
	}
}

func TestRepeatedMigrationDoesNotRelistHiddenDemo(t *testing.T) {
	db := database(t)
	var listed bool
	if err := db.QueryRow(t.Context(), `SELECT listed FROM events WHERE id = 'demo'`).Scan(&listed); err != nil {
		t.Fatal(err)
	}
	if !listed {
		t.Fatal("demo seed must start listed")
	}
	if _, err := db.Exec(t.Context(), `UPDATE events SET listed = false WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if err := seats.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := seats.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(t.Context(), `SELECT listed FROM events WHERE id = 'demo'`).Scan(&listed); err != nil {
		t.Fatal(err)
	}
	if listed {
		t.Fatal("repeated migration relisted a manually hidden demo")
	}
}

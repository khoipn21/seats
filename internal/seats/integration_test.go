package seats_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/khoipn21/seats/internal/seats"
)

func TestConcurrentLastSeat(t *testing.T) {
	db, a := setup(t)
	path := a.create(t)
	b := &browser{handler: a.handler}
	get(t, b, path)
	if b.cookie == nil || b.cookie.Value == a.cookie.Value {
		t.Fatal("GET did not establish a separate browser session")
	}

	// Hold each request at checkout until both have a real connection. A
	// goroutine start signal alone could let one request reuse the other's.
	cfg := db.Config()
	cfg.MaxConns = max(2, cfg.MaxConns)
	var arrivals atomic.Int32
	start := make(chan struct{})
	cfg.PrepareConn = func(ctx context.Context, _ *pgx.Conn) (bool, error) {
		if arrivals.Add(1) == 2 {
			close(start)
		}
		select {
		case <-start:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	a.handler = seats.NewHandler(pool, false, "test")
	b.handler = a.handler

	var first, second *http.Response
	var wg sync.WaitGroup
	wg.Go(func() { first = a.join(path, "Ada") })
	wg.Go(func() { second = b.join(path, "Bea") })
	wg.Wait()

	winner, runnerUp := decode[signup](t, first, 201), decode[signup](t, second, 201)
	winnerName, runnerUpName := "Ada", "Bea"
	if winner.Status == "waitlisted" {
		winner, runnerUp = runnerUp, winner
		winnerName, runnerUpName = runnerUpName, winnerName
		a, b = b, a
	}
	confirmed := winner.check(t, winnerName, 0)
	waiting := runnerUp.check(t, runnerUpName, 1)
	roster(t, winner.Event, confirmed)
	roster(t, runnerUp.Event, guest{"name": winnerName}, waiting)
	roster(t, get(t, a, path), confirmed, guest{"name": runnerUpName})
	roster(t, get(t, b, path), guest{"name": winnerName}, waiting)
}

func TestFIFOPromotionAndRejoin(t *testing.T) {
	_, owner := setup(t)
	path := owner.create(t)
	a := decode[signup](t, owner.join(path, "Ada"), 201).check(t, "Ada", 0)
	b := decode[signup](t, owner.join(path, "Bea"), 201).check(t, "Bea", 1)
	c := decode[signup](t, owner.join(path, "Cam"), 201).check(t, "Cam", 2)
	roster(t, get(t, owner, path), a, b, c)

	roster(t, decode[event](t, owner.withdraw(path, a), 200), b, c)
	newA := decode[signup](t, owner.join(path, "Ada"), 201).check(t, "Ada", 2)
	reject(t, owner.withdraw(path, a), 404)
	roster(t, get(t, owner, path), b, c, newA)
	roster(t, decode[event](t, owner.withdraw(path, c), 200), b, newA)
	roster(t, decode[event](t, owner.withdraw(path, b), 200), newA)
	roster(t, get(t, owner, path), newA)
}

func TestBrowserOwnershipAndEventScopedEmail(t *testing.T) {
	_, owner := setup(t)
	path := owner.create(t)
	original := owner.cookie.Value
	res := owner.request("POST", path+"/registrations", `{"name":" Ada ","email":"  ADA@Example.COM "}`)
	if len(res.Cookies()) != 1 || res.Cookies()[0].Value != original || res.Cookies()[0].MaxAge <= 0 {
		t.Fatal("signup did not renew the existing browser's cancellation access")
	}
	ada := decode[signup](t, res, 201).check(t, "Ada", 0)
	other := &browser{handler: owner.handler}
	reject(t, other.join(path, "Bea"), 403)
	roster(t, get(t, other, path), guest{"name": "Ada"})
	reject(t, other.join(path, "Ada"), 409)
	reject(t, other.withdraw(path, ada), 404)
	roster(t, get(t, other, path), guest{"name": "Ada"})

	second := owner.create(t)
	alsoAda := decode[signup](t, owner.join(second, "Ada"), 201).check(t, "Ada", 0)
	reject(t, owner.withdraw(second, ada), 404)
	roster(t, get(t, owner, path), ada)
	roster(t, get(t, owner, second), alsoAda)
}

func TestEventValidationAndCutoff(t *testing.T) {
	db, owner := setup(t)
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct{ title, start, capacity string }{
		{" ", future, "1"}, {"\u200b", future, "1"}, {strings.Repeat("界", 101), future, "1"},
		{"Art", future, "0"}, {"Art", future, "1001"}, {"Art", future, "1.5"},
		{"Art", "2000-01-01T00:00:00Z", "1"}, {"Art", strings.TrimSuffix(future, "Z"), "1"},
	} {
		body := fmt.Sprintf(`{"title":%q,"startsAt":%q,"capacity":%s}`, tc.title, tc.start, tc.capacity)
		t.Logf("invalid event: %s", body)
		reject(t, owner.request("POST", "/api/events", body), 400)
	}

	path := owner.create(t)
	reject(t, owner.request("POST", path+"/registrations", `{"name":"\u200b","email":"guest@example.org"}`), 400)
	if get(t, owner, path).SeatsLeft != 1 {
		t.Fatal("an invisible name took the last seat")
	}
	ada := decode[signup](t, owner.join(path, "Ada"), 201).check(t, "Ada", 0)
	_, err := db.Exec(t.Context(), `UPDATE events SET starts_at = clock_timestamp() - interval '1 hour' WHERE id = $1`, strings.TrimPrefix(path, "/api/events/"))
	if err != nil {
		t.Fatal(err)
	}
	if !get(t, owner, path).Closed {
		t.Fatal("started event still accepts registrations")
	}
	reject(t, owner.join(path, "Bea"), 409)
	reject(t, owner.withdraw(path, ada), 409)
	roster(t, get(t, owner, path), ada)
}

func setup(t *testing.T) (*pgxpool.Pool, *browser) {
	t.Helper()
	dsn, set := os.LookupEnv("TEST_DATABASE_URL")
	if !set {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	if strings.TrimSpace(dsn) == "" {
		t.Fatal("TEST_DATABASE_URL is set but empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	schema := pgx.Identifier{"seats_test_" + rand.Text()}.Sanitize()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err := db.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if err := seats.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db, &browser{handler: seats.NewHandler(db, false, "test")}
}

type browser struct {
	handler http.Handler
	cookie  *http.Cookie
}

func (b *browser) request(method, path, body string) *http.Response {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var payload io.Reader
	if body != "" {
		payload = strings.NewReader(body)
	}
	r := httptest.NewRequestWithContext(ctx, method, path, payload)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	res := w.Result()
	if cookies := res.Cookies(); len(cookies) > 0 {
		b.cookie = cookies[0]
	}
	return res
}

func (b *browser) create(t *testing.T) string {
	t.Helper()
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	body := fmt.Sprintf(`{"title":" Art ","startsAt":%q,"capacity":1}`, start.Format(time.RFC3339))
	e := decode[event](t, b.request("POST", "/api/events", body), 201)
	if e.ID == "" || e.Title != "Art" || !e.StartsAt.Equal(start) || e.Closed || e.Capacity != 1 || e.SeatsLeft != 1 || !reflect.DeepEqual(e.Attendees, []guest{}) || !reflect.DeepEqual(e.Waitlist, []guest{}) {
		t.Fatalf("unexpected new event: %+v", e)
	}
	path := "/api/events/" + e.ID
	get(t, b, path)
	if b.cookie == nil || !b.cookie.HttpOnly || b.cookie.Path != "/" || b.cookie.Domain != "" || b.cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("expected host-only HttpOnly SameSite=Lax session at /")
	}
	return path
}

func get(t *testing.T, b *browser, path string) event {
	t.Helper()
	return decode[event](t, b.request("GET", path, ""), 200)
}

func (b *browser) join(path, name string) *http.Response {
	return b.request("POST", path+"/registrations", fmt.Sprintf(`{"name":%q,"email":"%s@example.com"}`, name, name))
}

func (b *browser) withdraw(path string, g guest) *http.Response {
	return b.request("DELETE", path+"/registrations/"+g["registrationId"], "")
}

// Compare complete guest objects so a leaked field (even a null foreign ID) fails.
type guest map[string]string

type event struct {
	ID, Title           string
	StartsAt            time.Time
	Capacity, SeatsLeft int
	Closed              bool
	Attendees, Waitlist []guest
}

type signup struct {
	Event                  event
	RegistrationID, Status string
	Position               json.RawMessage
}

type problem struct{ Error string }

func decode[T event | signup | problem](t *testing.T, res *http.Response, status int) T {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != status {
		t.Fatalf("got HTTP %d, want %d", res.StatusCode, status)
	}
	cache := res.Header.Get("Cache-Control")
	if !strings.Contains(cache, "no-store") || !strings.Contains(cache, "private") {
		t.Fatalf("unsafe API cache policy: %q", cache)
	}
	var got T
	d := json.NewDecoder(res.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func reject(t *testing.T, res *http.Response, status int) {
	t.Helper()
	msg := decode[problem](t, res, status).Error
	if strings.TrimSpace(msg) == "" || strings.Contains(strings.ToLower(msg), "@example.com") {
		t.Fatal("missing error message or exposed guest email")
	}
}

func (s signup) check(t *testing.T, name string, position int) guest {
	t.Helper()
	status, rank := "confirmed", ""
	if position > 0 {
		status, rank = "waitlisted", strconv.Itoa(position)
	}
	if s.RegistrationID == "" || s.Status != status || string(s.Position) != rank {
		t.Fatalf("%s: got %q position %s, want %q position %s and a registration ID", name, s.Status, s.Position, status, rank)
	}
	return guest{"name": name, "registrationId": s.RegistrationID}
}

func roster(t *testing.T, e event, confirmed guest, waiting ...guest) {
	t.Helper()
	if waiting == nil {
		waiting = []guest{}
	}
	if e.Capacity != 1 || e.SeatsLeft != 0 || !reflect.DeepEqual(e.Attendees, []guest{confirmed}) || !reflect.DeepEqual(e.Waitlist, waiting) {
		t.Fatalf("got %d seats left, attendees %v and waitlist %v; want full with %v and waitlist %v", e.SeatsLeft, e.Attendees, e.Waitlist, confirmed, waiting)
	}
}

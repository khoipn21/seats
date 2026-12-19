package seats_test

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/khoipn21/seats/internal/seats"
)

func TestUnauthorizedAndCrossTenantAccess(t *testing.T) {
	_, owner := setup(t)
	path := owner.create(t)
	visitor := owner.newGuest(t, path)
	reject(t, visitor.request("POST", "/api/events", `{"title":"Nope","startsAt":"2099-01-01T00:00:00Z","capacity":1}`), 401)
	reject(t, visitor.request("GET", "/api/organizer/events", ""), 401)
	reject(t, visitor.request("GET", managementPath(path), ""), 401)

	link := issueInvitation(t, owner, "Tenant two")
	c := newCredentials("organizer")
	organizer := &browser{handler: owner.handler}
	checkSignIn(t, organizer.redeem(link, c), 201, session{c.Username, "organizer"})
	if organizer.cookie.Name == visitor.cookie.Name {
		t.Fatal("organizer session would overwrite guest cancellation access")
	}
	reject(t, organizer.request("POST", "/api/invitations", `{"label":"Another organizer"}`), 403)
	reject(t, organizer.request("GET", managementPath(path), ""), 404)
	reject(t, organizer.request("PATCH", managementPath(path), `{"version":1,"status":"paused"}`), 404)
	if get(t, visitor, path).Status != "open" {
		t.Fatal("another organizer paused the event")
	}

	ownPath := organizer.create(t)
	events := decode[organizerEvents](t, organizer.request("GET", "/api/organizer/events", ""), 200).Events
	if len(events) != 1 || "/api/events/"+events[0].ID != ownPath {
		t.Fatal("the organizer dashboard should contain only its own event")
	}
	reject(t, owner.request("GET", managementPath(ownPath), ""), 404)
}

func TestStaleOrganizerPageAfterAccountChange(t *testing.T) {
	_, b := setup(t)
	displayed := decode[session](t, b.request("GET", "/api/session", ""), 200).Username
	link := issueInvitation(t, b, "Second account")
	next := newCredentials("organizer")
	checkSignIn(t, b.redeem(link, next), 201, session{next.Username, "organizer"})
	path := b.create(t)

	// The cookie changed in another window, but this page still shows the owner.
	handler := b.handler
	b.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Seats-Organizer", displayed)
		handler.ServeHTTP(w, r)
	})
	reject(t, b.request("GET", "/api/organizer/events", ""), 403)
	reject(t, b.request("POST", "/api/events", `{"title":"Stale draft","startsAt":"2099-01-01T00:00:00Z","capacity":1}`), 403)
	reject(t, b.request("DELETE", "/api/session", ""), 403)

	// Reloading under the new account must still work, with only its original event.
	displayed = next.Username
	events := decode[organizerEvents](t, b.request("GET", "/api/organizer/events", ""), 200).Events
	if len(events) != 1 || "/api/events/"+events[0].ID != path {
		t.Fatal("a stale page created an event under the new account")
	}
	anonymous := &browser{handler: b.handler}
	reject(t, anonymous.request("GET", "/api/organizer/events", ""), 401)
}

func TestSessionRevocationInvalidatesExistingAndFutureAccess(t *testing.T) {
	_, owner := setup(t)
	link := issueInvitation(t, owner, "Revocable")
	// Listing an invitation exposes its metadata, never the redemption token.
	pending := decode[struct {
		Invitations []struct{ ID, Label, ExpiresAt, Username, Status string }
	}](t, owner.request("GET", "/api/invitations", ""), 200).Invitations
	if len(pending) != 1 || pending[0].ID != link.ID || pending[0].Label != "Revocable" || pending[0].Status != "pending" || pending[0].Username != "" {
		t.Fatal("expected one pending invitation with no account yet")
	}
	c := newCredentials("organizer")
	organizer := &browser{handler: owner.handler}
	want := session{c.Username, "organizer"}
	checkSignIn(t, organizer.redeem(link, c), 201, want)
	if decode[session](t, organizer.request("GET", "/api/session", ""), 200) != want {
		t.Fatal("redeeming an invitation did not establish the organizer session")
	}

	res := owner.request("DELETE", "/api/invitations/"+link.ID, "")
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("revoking access returned HTTP %d, want 204", res.StatusCode)
	}
	reject(t, organizer.request("GET", "/api/session", ""), 401)
	reject(t, organizer.request("GET", "/api/organizer/events", ""), 401)
	fresh := &browser{handler: owner.handler}
	reject(t, fresh.login(c), 401)
}

func TestConcurrentInvitationRedemption(t *testing.T) {
	db, owner := setup(t)
	link := issueInvitation(t, owner, "One use")
	handler := concurrentHandler(t, db)
	a, b := &browser{handler: handler}, &browser{handler: handler}
	winner, loser := newCredentials("first"), newCredentials("second")
	var accepted, rejected *http.Response
	var wg sync.WaitGroup
	wg.Go(func() { accepted = a.redeem(link, winner) })
	wg.Go(func() { rejected = b.redeem(link, loser) })
	wg.Wait()

	if accepted.StatusCode == 409 {
		accepted, rejected = rejected, accepted
		winner, loser = loser, winner
	}
	checkSignIn(t, accepted, 201, session{winner.Username, "organizer"})
	reject(t, rejected, 409)
	// Losing the claim must also roll back the new account.
	fresh := &browser{handler: handler}
	reject(t, fresh.login(loser), 401)
}

func TestEventControlsPreserveQueue(t *testing.T) {
	_, owner := setup(t)
	path := owner.create(t)
	visitor := owner.newGuest(t, path)
	ada := decode[signup](t, visitor.join(path, "Ada"), 201).check(t, "Ada", 0)
	bea := decode[signup](t, visitor.join(path, "Bea"), 201).check(t, "Bea", 1)
	current := get(t, owner, managementPath(path))
	paused := decode[event](t, owner.setStatus(current, "paused"), 200)
	if paused.Status != "paused" || paused.Closed {
		t.Fatal("pausing must block signups without closing withdrawals")
	}
	reject(t, visitor.join(path, "Cam"), 409)
	roster(t, decode[event](t, visitor.withdraw(path, bea), 200), 1, ada)
	reopened := decode[event](t, owner.setStatus(paused, "open"), 200)
	if reopened.Status != "open" || reopened.Closed || reopened.Version <= paused.Version {
		t.Fatal("reopening did not restore signups and advance the settings version")
	}

	bea = decode[signup](t, visitor.join(path, "Bea"), 201).check(t, "Bea", 1)
	cam := decode[signup](t, visitor.join(path, "Cam"), 201).check(t, "Cam", 2)
	increased := decode[event](t, owner.edit(reopened, reopened.Title, 2), 200)
	roster(t, increased, 2, guest{"name": "Ada"}, guest{"name": "Bea"}, guest{"name": "Cam"})
	roster(t, get(t, visitor, path), 2, ada, bea, cam)
	reject(t, owner.edit(increased, increased.Title, 1), 409)
	roster(t, get(t, visitor, path), 2, ada, bea, cam)

	canceled := decode[event](t, owner.setStatus(increased, "canceled"), 200)
	if canceled.Status != "canceled" || !canceled.Closed {
		t.Fatal("canceling did not close the event")
	}
	reject(t, visitor.join(path, "Drew"), 409)
	reject(t, visitor.withdraw(path, ada), 409)
	reject(t, owner.setStatus(canceled, "open"), 409)
	roster(t, get(t, visitor, path), 2, ada, bea, cam)
}

func TestStaleOrganizerEditsAreRejected(t *testing.T) {
	_, owner := setup(t)
	path := owner.create(t)
	current := get(t, owner, managementPath(path))
	updated := decode[event](t, owner.edit(current, "Updated title", 1), 200)
	if updated.Title != "Updated title" || updated.Version <= current.Version {
		t.Fatal("edit did not update the title and advance the settings version")
	}
	reject(t, owner.edit(current, "Stale title", 2), 409)
	final := get(t, owner, managementPath(path))
	if final.Title != updated.Title || final.Capacity != 1 || final.Version != updated.Version {
		t.Fatal("a stale edit changed the event")
	}
}

func TestConcurrentSignupAndPause(t *testing.T) {
	db, owner := setup(t)
	path := owner.create(t)
	visitor := owner.newGuest(t, path)
	current := get(t, owner, managementPath(path))
	owner.handler = concurrentHandler(t, db)
	visitor.handler = owner.handler
	var joinResponse, pauseResponse *http.Response
	var wg sync.WaitGroup
	wg.Go(func() { joinResponse = visitor.join(path, "Ada") })
	wg.Go(func() { pauseResponse = owner.setStatus(current, "paused") })
	wg.Wait()

	// Signup advances the roster revision, never the settings version.
	paused := decode[event](t, pauseResponse, 200)
	final := get(t, visitor, path)
	wantRevision := current.Revision + 1
	if joinResponse.StatusCode == 201 {
		joined := decode[signup](t, joinResponse, 201)
		ada := joined.check(t, "Ada", 0)
		roster(t, joined.Event, 1, ada)
		roster(t, paused, 1, guest{"name": "Ada"})
		roster(t, final, 1, ada)
		wantRevision++
	} else {
		reject(t, joinResponse, 409)
		roster(t, paused, 1)
		roster(t, final, 1)
	}
	for _, snapshot := range []event{paused, final} {
		if snapshot.Status != "paused" || snapshot.Closed || snapshot.Version != current.Version+1 || snapshot.Revision != wantRevision {
			t.Fatalf("expected paused version %d revision %d, got %+v", current.Version+1, wantRevision, snapshot)
		}
	}
}

func TestLegacyEventRemainsPublicAndGuestManageable(t *testing.T) {
	db := database(t)
	_, err := db.Exec(t.Context(), `INSERT INTO events (id, title, starts_at, capacity)
		VALUES ('legacy', 'Legacy event', clock_timestamp() + interval '1 hour', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/events/legacy"
	visitor := &browser{handler: seats.NewHandler(db, false, "test", seats.LocalThumbnails(db))}
	get(t, visitor, path)
	ada := decode[signup](t, visitor.join(path, "Ada"), 201).check(t, "Ada", 0)

	owner := bootstrapOwner(t, db)
	reject(t, owner.request("GET", managementPath(path), ""), 404)
	events := decode[organizerEvents](t, owner.request("GET", "/api/organizer/events", ""), 200).Events
	if len(events) != 1 || events[0].ID != "demo" {
		t.Fatal("owner bootstrap should adopt only the seeded demo")
	}
	legacy := get(t, visitor, path)
	if legacy.ID != "legacy" || legacy.Title != "Legacy event" {
		t.Fatal("owner bootstrap changed the legacy event")
	}
	roster(t, legacy, 1, ada)
	roster(t, decode[event](t, visitor.withdraw(path, ada), 200), 1)
}

type session struct{ Username, Role string }
type credentials struct{ Username, Password string }
type invitation struct{ ID, Token, ExpiresAt string }

type organizerEvents struct {
	Events []struct {
		ID, Title, StartsAt, Status  string
		Thumbnail                    string
		Capacity, Confirmed, Waiting int
		Closed                       bool
	}
}

func newCredentials(prefix string) credentials {
	return credentials{Username: prefix + "_" + strings.ToLower(rand.Text()[:12]), Password: rand.Text()}
}

func bootstrapOwner(t *testing.T, db *pgxpool.Pool) *browser {
	t.Helper()
	c := newCredentials("owner")
	if err := seats.CreateOwner(t.Context(), db, c.Username, c.Password); err != nil {
		t.Fatal(err)
	}
	owner := &browser{handler: seats.NewHandler(db, false, "test", seats.LocalThumbnails(db))}
	checkSignIn(t, owner.login(c), 200, session{c.Username, "owner"})
	return owner
}

func (b *browser) login(c credentials) *http.Response {
	return b.request("POST", "/api/session", fmt.Sprintf(`{"username":%q,"password":%q}`, c.Username, c.Password))
}

func checkSignIn(t *testing.T, res *http.Response, status int, want session) {
	t.Helper()
	got := decode[session](t, res, status)
	cookies := res.Cookies()
	if got != want || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Value == "" {
		t.Fatal("expected the signed-in account and an HttpOnly session cookie")
	}
}

func issueInvitation(t *testing.T, owner *browser, label string) invitation {
	t.Helper()
	link := decode[invitation](t, owner.request("POST", "/api/invitations", fmt.Sprintf(`{"label":%q}`, label)), 201)
	if link.ID == "" || link.Token == "" || link.ExpiresAt == "" {
		t.Fatal("invitation missing ID, token, or expiry")
	}
	return link
}

func (b *browser) redeem(link invitation, c credentials) *http.Response {
	return b.request("POST", "/api/invitations/redeem", fmt.Sprintf(
		`{"token":%q,"username":%q,"password":%q}`, link.Token, c.Username, c.Password))
}

func managementPath(path string) string {
	return "/api/organizer/events/" + strings.TrimPrefix(path, "/api/events/")
}

func (b *browser) setStatus(e event, status string) *http.Response {
	return b.request("PATCH", "/api/organizer/events/"+e.ID, fmt.Sprintf(`{"version":%d,"status":%q}`, e.Version, status))
}

func (b *browser) edit(e event, title string, capacity int) *http.Response {
	return b.request("PATCH", "/api/organizer/events/"+e.ID, fmt.Sprintf(
		`{"version":%d,"title":%q,"startsAt":%q,"capacity":%d}`, e.Version, title, e.StartsAt.Format(time.RFC3339Nano), capacity))
}

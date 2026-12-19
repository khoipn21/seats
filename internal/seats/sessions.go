package seats

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func (s *server) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/viewer", s.viewer)
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("POST /api/session", s.signIn)
	mux.HandleFunc("DELETE /api/session", s.signOut)
	mux.HandleFunc("POST /api/invitations/redeem", s.redeemInvitation)
	mux.HandleFunc("GET /api/invitations", s.ownerOnly(s.listInvitations))
	mux.HandleFunc("POST /api/invitations", s.ownerOnly(s.createInvitation))
	mux.HandleFunc("DELETE /api/invitations/{id}", s.ownerOnly(s.revokeInvitation))
}

func accountToken() string {
	var secret [32]byte
	rand.Read(secret[:])
	return hex.EncodeToString(secret[:])
}

const sessionSeconds = 12 * 60 * 60

func (s *server) setSession(w http.ResponseWriter, token string) {
	age := sessionSeconds
	if token == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName + "-organizer", Value: token, Path: "/", MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.secure,
	})
}

func (s *server) sessionHash(r *http.Request) []byte {
	cookie, err := r.Cookie(s.cookieName + "-organizer")
	if err != nil || !tokenPattern.MatchString(cookie.Value) {
		return nil
	}
	return ownerHash(cookie.Value)
}

func (s *server) issueSession(r *http.Request, tx pgx.Tx, id int64, token string) error {
	ctx := r.Context()
	// Revocation can race password verification. Lock and recheck before
	// inserting, so a later revocation always sees and deletes this session.
	tag, err := tx.Exec(ctx, `
		INSERT INTO organizer_sessions (token_hash, organizer_id, expires_at)
		SELECT $1, id, clock_timestamp() + $3::int * interval '1 second'
		FROM organizers WHERE id = $2 AND revoked_at IS NULL FOR SHARE`,
		ownerHash(token), id, sessionSeconds)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	// Rotate this browser's old session and collect expired rows in small batches.
	_, err = tx.Exec(ctx, `
		DELETE FROM organizer_sessions WHERE token_hash = $1 OR token_hash IN (
			SELECT token_hash FROM organizer_sessions WHERE expires_at <= statement_timestamp()
			LIMIT 64 FOR UPDATE SKIP LOCKED
		)`, s.sessionHash(r))
	return err
}

func (s *server) currentOrganizer(r *http.Request) (organizer, error) {
	hash := s.sessionHash(r)
	if hash == nil {
		return organizer{}, pgx.ErrNoRows
	}
	var actor organizer
	err := s.db.QueryRow(r.Context(), `
		SELECT o.id, o.username, o.role
		FROM organizer_sessions s JOIN organizers o ON o.id = s.organizer_id
		WHERE s.token_hash = $1 AND s.expires_at > statement_timestamp() AND o.revoked_at IS NULL`,
		hash).Scan(&actor.ID, &actor.Username, &actor.Role)
	return actor, err
}

const organizerHeader = "X-Seats-Organizer"

func (s *server) requireOrganizer(w http.ResponseWriter, r *http.Request) (organizer, bool) {
	actor, err := s.currentOrganizer(r)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusUnauthorized, "Sign in to continue.")
		return organizer{}, false
	}
	if err != nil {
		storeError(w, err)
		return organizer{}, false
	}
	// The cookie authenticates the request. The page can only narrow it to
	// the account it displayed before another window changed that cookie.
	if expected := r.Header.Values(organizerHeader); expected != nil && (len(expected) != 1 || expected[0] != actor.Username) {
		problem(w, http.StatusForbidden, "The signed-in account changed. Reload the page.")
		return organizer{}, false
	}
	return actor, true
}

func (s *server) ownerOnly(next func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.requireOrganizer(w, r)
		if !ok {
			return
		}
		if actor.Role != "owner" {
			problem(w, http.StatusForbidden, "Only the site owner can manage invitations.")
			return
		}
		next(w, r, actor.ID)
	}
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	if actor, ok := s.requireOrganizer(w, r); ok {
		writeJSON(w, http.StatusOK, actor)
	}
}

func (s *server) viewer(w http.ResponseWriter, r *http.Request) {
	var result struct {
		Session *organizer `json:"session"`
	}
	actor, err := s.currentOrganizer(r)
	if err == nil {
		result.Session = &actor
	} else if !errors.Is(err, pgx.ErrNoRows) {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	if r.Header.Values(organizerHeader) != nil {
		if _, ok := s.requireOrganizer(w, r); !ok {
			return
		}
	}
	if hash := s.sessionHash(r); hash != nil {
		var id int64
		err := s.db.QueryRow(r.Context(), `DELETE FROM organizer_sessions
			WHERE token_hash = $1 RETURNING organizer_id`, hash).Scan(&id)
		if err == nil {
			s.updates.organizerChanged(id)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			storeError(w, err)
			return
		}
	}
	s.setSession(w, "")
	w.WriteHeader(http.StatusNoContent)
}

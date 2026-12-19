package seats

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type organizer struct {
	ID        int64     `json:"-"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"-"`
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

func (c *credentials) validate() error {
	if !usernamePattern.MatchString(c.Username) {
		return errors.New("Use 3–32 letters, numbers, hyphens or underscores for the username.")
	}
	if len(c.Password) < 12 || len(c.Password) > 72 || !utf8.ValidString(c.Password) {
		return errors.New("Use a password between 12 and 72 UTF-8 bytes.")
	}
	c.Username = strings.ToLower(c.Username)
	return nil
}

var errUsernameTaken = errors.New("That username is already taken. Choose another one.")

func (o *organizer) insert(ctx context.Context, tx pgx.Tx, hash []byte) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO organizers (username, password_hash, role) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING RETURNING id`, o.Username, hash, o.Role).Scan(&o.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUsernameTaken
	}
	return err
}

// CreateOwner bootstraps the single site owner. Never change an existing account
// or adopt events that predate organizer accounts, except for the seeded demo.
func CreateOwner(ctx context.Context, db *pgxpool.Pool, username, password string) error {
	input := credentials{Username: username, Password: password}
	if err := input.validate(); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("could not protect the owner password")
	}
	err = writeTx(ctx, db, func(tx pgx.Tx) error {
		owner := organizer{Username: input.Username, Role: "owner"}
		if err := owner.insert(ctx, tx, hash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE events SET organizer_id = $1
			WHERE id = 'demo' AND organizer_id IS NULL`, owner.ID)
		return err
	})
	if errors.Is(err, errUsernameTaken) {
		return errors.New("a site owner or that username already exists; no changes made")
	}
	if err != nil {
		return errors.New("could not create the site owner")
	}
	return nil
}

// Limit bcrypt work across all callers and per normalized username. The global
// budget also bounds the map, without trusting forwarded client addresses.
type authLimiter struct {
	mu       sync.Mutex
	reset    time.Time
	attempts map[string]int
	total    int
	active   int
}

func (l *authLimiter) start(w http.ResponseWriter, input *credentials) bool {
	if err := input.validate(); err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return false
	}
	l.mu.Lock()
	now := time.Now()
	if !now.Before(l.reset) {
		l.reset = now.Add(time.Minute)
		l.attempts = make(map[string]int)
		l.total = 0
	}
	if l.active >= 8 || l.total >= 120 || l.attempts[input.Username] >= 10 {
		l.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusTooManyRequests, "Too many attempts. Wait a minute and try again.")
		return false
	}
	l.attempts[input.Username]++
	l.total++
	l.active++
	l.mu.Unlock()
	return true
}

func (l *authLimiter) finish() {
	l.mu.Lock()
	l.active--
	l.mu.Unlock()
}

func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	var input credentials
	if !readJSON(w, r, &input) || !s.limiter.start(w, &input) {
		return
	}
	defer s.limiter.finish()

	ctx := r.Context()
	actor := organizer{Username: input.Username}
	var hash []byte
	err := s.db.QueryRow(ctx, `SELECT id, role, password_hash FROM organizers
		WHERE username = $1 AND revoked_at IS NULL`, input.Username).Scan(&actor.ID, &actor.Role, &hash)
	const denied = "Incorrect username or password."
	if errors.Is(err, pgx.ErrNoRows) {
		// Spend the same bcrypt cost for unknown and revoked accounts.
		if _, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost); err != nil {
			storeError(w, err)
			return
		}
		problem(w, http.StatusUnauthorized, denied)
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		problem(w, http.StatusUnauthorized, denied)
		return
	}

	token := accountToken()
	err = writeTx(ctx, s.db, func(tx pgx.Tx) error {
		return s.issueSession(r, tx, actor.ID, token)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusUnauthorized, denied)
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.setSession(w, token)
	writeJSON(w, http.StatusOK, actor)
}

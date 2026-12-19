package seats

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type server struct {
	db         *pgxpool.Pool
	cookieName string
	secure     bool
}

// NewHandler serves the API and the compiled frontend from the same origin.
func NewHandler(db *pgxpool.Pool, secureCookies bool, revision string) http.Handler {
	s := &server{db: db, cookieName: "seats", secure: secureCookies}
	if secureCookies {
		s.cookieName = "__Host-seats"
	}
	if revision == "" {
		revision = "dev"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			problem(w, http.StatusServiceUnavailable, "Database unavailable.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "revision": revision})
	})
	mux.HandleFunc("POST /api/events", s.create)
	mux.HandleFunc("GET /api/events/{id}", eventRoute(s.show))
	mux.HandleFunc("POST /api/events/{id}/registrations", eventRoute(s.join))
	mux.HandleFunc("DELETE /api/events/{id}/registrations/{registrationId}", eventRoute(s.cancel))

	dist := os.DirFS("web/dist")
	index := func(w http.ResponseWriter, r *http.Request) {
		// Opt out of Cloudflare's automatic analytics script injection.
		w.Header().Set("Cache-Control", "private, no-store, no-transform")
		http.ServeFileFS(w, r, dist, "index.html")
	}
	mux.HandleFunc("GET /{$}", index)
	mux.HandleFunc("GET /e/{id}", eventRoute(index))
	asset := func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if path.Ext(file) == "" || file == "index.html" || strings.HasPrefix(file, ".") || strings.ContainsAny(file, `/\`) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Vite fingerprints these filenames. Personalized rosters stay private.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		http.ServeFileFS(w, r, dist, strings.TrimPrefix(r.URL.Path, "/"))
	}
	mux.HandleFunc("GET /assets/{file}", asset)
	mux.HandleFunc("GET /{file}", asset)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "Page not found.")
	})

	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "private, no-store")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if err := protection.Check(r); err != nil {
			problem(w, http.StatusForbidden, "Open the event link and try again from this site.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

var eventID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func eventRoute(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		if !eventID.MatchString(r.PathValue("id")) {
			problem(w, http.StatusNotFound, errEvent.Error())
			return
		}
		handler(w, r)
	}
}

var tokenPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *server) token(r *http.Request) string {
	cookie, err := r.Cookie(s.cookieName)
	if err != nil || !tokenPattern.MatchString(cookie.Value) {
		return ""
	}
	return cookie.Value
}

// The first event read establishes a cookie before a browser can join.
// Renew the same token after signup so older bookings remain manageable.
func (s *server) setToken(w http.ResponseWriter, token string) {
	if token == "" {
		var secret [32]byte
		rand.Read(secret[:])
		token = hex.EncodeToString(secret[:])
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName, Value: token, Path: "/", MaxAge: 365 * 24 * 60 * 60,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure,
	})
}

func ownerHash(token string) []byte {
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title    string `json:"title"`
		StartsAt string `json:"startsAt"`
		Capacity int    `json:"capacity"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	title := strings.TrimSpace(input.Title)
	if !validText(title, 100) {
		problem(w, http.StatusBadRequest, "Enter an event title between 1 and 100 characters.")
		return
	}
	start, err := time.Parse(time.RFC3339, input.StartsAt)
	if err != nil || !timestampPattern.MatchString(input.StartsAt) || start.UTC().Year() > 9999 {
		problem(w, http.StatusBadRequest, "Enter a valid start date and time with a time zone.")
		return
	}
	if input.Capacity < 1 || input.Capacity > 1000 {
		problem(w, http.StatusBadRequest, "Enter a whole number of seats between 1 and 1000.")
		return
	}
	e, err := createEvent(r.Context(), s.db, title, start, input.Capacity)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *server) show(w http.ResponseWriter, r *http.Request) {
	token := s.token(r)
	e, err := readEvent(r.Context(), s.db, r.PathValue("id"), ownerHash(token))
	if err != nil {
		storeError(w, err)
		return
	}
	if token == "" {
		s.setToken(w, token)
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *server) join(w http.ResponseWriter, r *http.Request) {
	token := s.token(r)
	if token == "" {
		problem(w, http.StatusForbidden, "Enable cookies and refresh the event before registering.")
		return
	}
	var input struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if !validText(name, 60) {
		problem(w, http.StatusBadRequest, "Enter a name between 1 and 60 characters.")
		return
	}
	email := strings.ToLower(strings.TrimSpace(input.Email))
	if !validEmail(email) {
		problem(w, http.StatusBadRequest, "Enter a valid email address.")
		return
	}
	result, err := register(r.Context(), s.db, r.PathValue("id"), ownerHash(token), name, email)
	if err != nil {
		storeError(w, err)
		return
	}
	s.setToken(w, token)
	writeJSON(w, http.StatusCreated, result)
}

func (s *server) cancel(w http.ResponseWriter, r *http.Request) {
	token := s.token(r)
	id := r.PathValue("registrationId")
	registrationID, err := strconv.ParseInt(id, 10, 64)
	if token == "" || err != nil || registrationID <= 0 || strconv.FormatInt(registrationID, 10) != id {
		problem(w, http.StatusNotFound, errRegistration.Error())
		return
	}
	e, err := withdraw(r.Context(), s.db, r.PathValue("id"), ownerHash(token), registrationID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func storeError(w http.ResponseWriter, err error) {
	switch err {
	case errStart:
		problem(w, http.StatusBadRequest, err.Error())
	case errEvent, errRegistration:
		problem(w, http.StatusNotFound, err.Error())
	case errDuplicate, errClosed:
		problem(w, http.StatusConflict, err.Error())
	default:
		log.Printf("database operation failed (%T)", err)
		problem(w, http.StatusServiceUnavailable, "Could not reach the event. Refresh and try again.")
	}
}

func problem(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("could not write response (%T)", err)
	}
}

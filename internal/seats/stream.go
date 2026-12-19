package seats

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Public event links and private organizer views have separate audiences.
type audience struct {
	eventID     string
	organizerID int64
}

type updateHub struct {
	mu        sync.Mutex
	listeners map[audience]map[chan struct{}]struct{}
}

func (h *updateHub) subscribe(key audience) chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listeners == nil {
		h.listeners = make(map[audience]map[chan struct{}]struct{})
	}
	if h.listeners[key] == nil {
		h.listeners[key] = make(map[chan struct{}]struct{})
	}
	ch := make(chan struct{}, 1)
	h.listeners[key][ch] = struct{}{}
	return ch
}

func (h *updateHub) unsubscribe(key audience, ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.listeners[key], ch)
	if len(h.listeners[key]) == 0 {
		delete(h.listeners, key)
	}
}

func (h *updateHub) notify(key audience) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.listeners[key] {
		select {
		case ch <- struct{}{}:
		default: // An outstanding invalidation already covers the latest commit.
		}
	}
}

func (h *updateHub) organizerChanged(id int64) {
	h.notify(audience{organizerID: id})
}

func (h *updateHub) eventChanged(id string, organizerID int64) {
	h.notify(audience{eventID: id})
	if organizerID != 0 { // Historical events may have no organizer.
		h.organizerChanged(organizerID)
	}
}

func (s *server) eventStream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE id = $1)`, id).Scan(&exists)
	cancel()
	if err != nil {
		storeError(w, err)
		return
	}
	if !exists {
		storeError(w, errEvent)
		return
	}
	s.stream(w, r, audience{eventID: id})
}

func (s *server) organizerStream(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	user, ok := s.requireOrganizer(w, r.WithContext(ctx))
	cancel()
	if !ok {
		return
	}
	s.stream(w, r, audience{organizerID: user.ID})
}

func (s *server) stream(w http.ResponseWriter, r *http.Request, key audience) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		return
	}
	controller := http.NewResponseController(w)
	send := func(frame string) bool {
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return false
		}
		if _, err := io.WriteString(w, frame); err != nil || controller.Flush() != nil {
			return false
		}
		// Leave no absolute deadline running while waiting for the next frame.
		return controller.SetWriteDeadline(time.Time{}) == nil
	}

	// Subscribe before prompting the initial fetch so concurrent writes cannot
	// slip between the browser's snapshot and subscription, even on reconnect.
	changes := s.updates.subscribe(key)
	defer s.updates.unsubscribe(key, changes)
	const changed = "data: changed\n\n"
	if !send(changed) {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		var frame string
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			frame = "event: heartbeat\ndata:\n\n"
		case <-changes:
			frame = changed
		}
		if key.organizerID != 0 {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			user, err := s.currentOrganizer(r.WithContext(ctx))
			cancel()
			if errors.Is(err, pgx.ErrNoRows) {
				// Let the ordinary private GET surface the expired or revoked session.
				send(changed)
				return
			}
			if err != nil || user.ID != key.organizerID {
				return
			}
		}
		if !send(frame) {
			return
		}
	}
}

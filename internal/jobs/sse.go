package jobs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/bytefoss/printery/internal/auth"
)

const subBuffer = 16

type subscriber struct {
	userID int64
	admin  bool
	ch     chan Job
}

// Hub fans job updates out to SSE subscribers and wakes the poller. Use NewHub.
type Hub struct {
	// PingEvery is the SSE keep-alive interval (default 25s).
	PingEvery time.Duration

	mu   sync.Mutex
	done chan struct{} // closed by Close: ends every SSE handler
	once sync.Once
	subs map[*subscriber]struct{}
	kick chan struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[*subscriber]struct{}{}, kick: make(chan struct{}, 1), done: make(chan struct{})}
}

// Subscribe returns a buffered channel of updates for the user (all jobs for admins) and an
// idempotent unsubscribe. The channel is closed on unsubscribe or when the subscriber falls behind.
func (h *Hub) Subscribe(u auth.User) (<-chan Job, func()) {
	s := &subscriber{userID: u.ID, admin: u.IsAdmin(), ch: make(chan Job, subBuffer)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s.ch, func() {
		h.mu.Lock()
		h.drop(s)
		h.mu.Unlock()
	}
}

func (h *Hub) drop(s *subscriber) { // h.mu held
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.ch)
	}
}

// Publish never blocks: a subscriber whose buffer is full is dropped, and its browser reconnects.
func (h *Hub) Publish(userID *int64, j Job) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if !s.admin && (userID == nil || *userID != s.userID) {
			continue
		}
		select {
		case s.ch <- j:
		default:
			h.drop(s)
		}
	}
}

// Kick wakes the poller without blocking.
func (h *Hub) Kick() {
	if h == nil {
		return
	}
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// Close ends all SSE streams (wire to http.Server.RegisterOnShutdown).
func (h *Hub) Close() { h.once.Do(func() { close(h.done) }) }

func (h *Hub) events(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // the server's WriteTimeout must not cut the stream
	ch, unsub := h.Subscribe(u)
	defer unsub()

	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(format string, a ...any) bool {
		if _, err := fmt.Fprintf(w, format, a...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(": ok\n\n") {
		return
	}
	every := h.PingEvery
	if every <= 0 {
		every = 25 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.done:
			return
		case <-tick.C:
			if !send(": ping\n\n") {
				return
			}
		case j, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(j)
			if err != nil || !send("event: job\ndata: %s\n\n", b) {
				return
			}
		}
	}
}

package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
)

func i64(n int64) *int64 { return &n }

func TestHubFiltersByUser(t *testing.T) {
	h := NewHub()
	alice, bob, admin := auth.User{ID: 1, Role: "user"}, auth.User{ID: 2, Role: "user"}, auth.User{ID: 3, Role: "admin"}
	ca, _ := h.Subscribe(alice)
	cb, _ := h.Subscribe(bob)
	cadm, _ := h.Subscribe(admin)
	h.Publish(i64(1), Job{ID: 10})
	h.Publish(nil, Job{ID: 11}) // owner deleted: admins only
	require.Equal(t, int64(10), (<-ca).ID)
	require.Len(t, ca, 0)
	require.Len(t, cb, 0)
	require.Equal(t, int64(10), (<-cadm).ID)
	require.Equal(t, int64(11), (<-cadm).ID)
}

func TestHubDropsSlowSubscriber(t *testing.T) {
	h := NewHub()
	slow, _ := h.Subscribe(auth.User{ID: 1, Role: "user"})
	fast, _ := h.Subscribe(auth.User{ID: 1, Role: "user"})
	done := make(chan struct{})
	go func() { // Publish must never block, however many events pile up.
		defer close(done)
		for i := 0; i < subBuffer+5; i++ {
			h.Publish(i64(1), Job{ID: int64(i)})
			select {
			case <-fast:
			default:
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}
	n := 0
	for range slow { // drains the buffer, then sees the close
		n++
	}
	require.Equal(t, subBuffer, n)
	h.mu.Lock()
	require.Len(t, h.subs, 1)
	h.mu.Unlock()
}

func TestHubKickNeverBlocks(t *testing.T) {
	h := NewHub()
	for i := 0; i < 5; i++ {
		h.Kick()
	}
	require.Len(t, h.kick, 1)
	var nilHub *Hub
	nilHub.Kick()
	nilHub.Publish(nil, Job{})
}

// syncWriter is a ResponseWriter whose body can be read while the handler is still writing.
type syncWriter struct {
	mu   sync.Mutex
	h    http.Header
	code int
	buf  strings.Builder
}

func (w *syncWriter) Header() http.Header { return w.h }
func (w *syncWriter) WriteHeader(c int)   { w.code = c }
func (w *syncWriter) Flush()              {}
func (w *syncWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(b)
}
func (w *syncWriter) body() string { w.mu.Lock(); defer w.mu.Unlock(); return w.buf.String() }

func TestSSEStreamsPingsAndStopsOnCancel(t *testing.T) {
	e := newEnv(t)
	h := e.svc.Hub
	h.PingEvery = 10 * time.Millisecond
	u := e.alice
	ctx, cancel := context.WithCancel(context.Background())
	w, done := startSSE(ctx, t, e, u)

	require.Eventually(t, func() bool { return strings.Contains(w.body(), ": ping") }, 2*time.Second, 5*time.Millisecond)
	h.Publish(i64(e.bob.ID), Job{ID: 5, State: "queued"}) // someone else's: filtered
	h.Publish(i64(u.ID), Job{ID: 6, State: "queued"})
	require.Eventually(t, func() bool { return strings.Contains(w.body(), "event: job\ndata: {") }, 2*time.Second, 5*time.Millisecond)
	require.Contains(t, w.body(), `"id":6`)
	require.NotContains(t, w.body(), `"id":5`)
	require.Equal(t, "text/event-stream", w.h.Get("Content-Type"))
	require.Equal(t, "no-cache", w.h.Get("Cache-Control"))
	require.Equal(t, "no", w.h.Get("X-Accel-Buffering"))

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not exit on ctx done")
	}
	h.mu.Lock()
	require.Empty(t, h.subs, "unsubscribed")
	h.mu.Unlock()
}

func TestSSEHandlerReturnsWhenDropped(t *testing.T) {
	e := newEnv(t)
	h := e.svc.Hub
	_, done := startSSE(context.Background(), t, e, e.alice)
	require.Eventually(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.subs) == 1 }, 2*time.Second, time.Millisecond)
	h.mu.Lock()
	for s := range h.subs {
		h.drop(s)
	}
	h.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not exit after being dropped")
	}
}

// startSSE runs the events handler behind the real session middleware and returns its writer and a done channel.
func startSSE(ctx context.Context, t *testing.T, e *env, u auth.User) (*syncWriter, chan struct{}) {
	t.Helper()
	st := &auth.Store{DB: e.svc.DB}
	tok, err := st.NewSession(context.Background(), u.ID)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/api/v1/jobs/events", nil).WithContext(ctx)
	r.AddCookie(&http.Cookie{Name: "printery_session", Value: tok})
	w := &syncWriter{h: http.Header{}}
	done := make(chan struct{})
	h := (&auth.Middleware{Store: st}).Session(http.HandlerFunc(e.svc.Hub.events))
	go func() { defer close(done); h.ServeHTTP(w, r) }()
	return w, done
}

func TestSSEHandlerReturnsOnHubClose(t *testing.T) {
	e := newEnv(t)
	_, done := startSSE(context.Background(), t, e, e.alice)
	require.Eventually(t, func() bool { e.svc.Hub.mu.Lock(); defer e.svc.Hub.mu.Unlock(); return len(e.svc.Hub.subs) == 1 }, 2*time.Second, time.Millisecond)
	e.svc.Hub.Close()
	e.svc.Hub.Close() // idempotent
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not exit after Hub.Close")
	}
}

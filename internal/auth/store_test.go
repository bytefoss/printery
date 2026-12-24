package auth

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/db"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return &Store{DB: d, Now: c.now, SessionTTL: 30 * 24 * time.Hour}, c
}

func TestCreateFirstAdminOnce(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	need, err := s.SetupNeeded(ctx)
	require.NoError(t, err)
	require.True(t, need)
	u, err := s.CreateFirstAdmin(ctx, "alice", "password1")
	require.NoError(t, err)
	require.Equal(t, "admin", u.Role)
	require.True(t, u.IsAdmin())
	need, _ = s.SetupNeeded(ctx)
	require.False(t, need)
	_, err = s.CreateFirstAdmin(ctx, "bob", "password1")
	require.ErrorIs(t, err, ErrSetupDone)
}

func TestCreateFirstAdminConcurrent(t *testing.T) {
	s, _ := newStore(t)
	const n = 10
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = s.CreateFirstAdmin(context.Background(), "admin"+string(rune('a'+i)), "password1")
		}(i)
	}
	close(start)
	wg.Wait()
	ok, done := 0, 0
	for _, e := range errs {
		switch e {
		case nil:
			ok++
		case ErrSetupDone:
			done++
		default:
			t.Fatalf("unexpected error: %v", e)
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, n-1, done)
	var c int
	require.NoError(t, s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&c))
	require.Equal(t, 1, c)
}

func TestUsernameAndPasswordRules(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	for _, bad := range []string{"a b", "", strings.Repeat("a", 65), "é"} {
		_, err := s.CreateFirstAdmin(ctx, bad, "password1")
		require.ErrorIs(t, err, ErrInvalidUsername, bad)
	}
	_, err := s.CreateFirstAdmin(ctx, "ok", "short")
	require.ErrorIs(t, err, ErrWeakPassword)
	_, err = s.CreateFirstAdmin(ctx, strings.Repeat("a", 64), "password1")
	require.NoError(t, err)
}

func TestAuthenticate(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	_, err := s.CreateFirstAdmin(ctx, "Alice", "password1")
	require.NoError(t, err)
	u, err := s.Authenticate(ctx, "alice", "password1")
	require.NoError(t, err)
	require.Equal(t, "Alice", u.Username)
	_, err = s.Authenticate(ctx, "alice", "nope")
	require.ErrorIs(t, err, ErrBadCredentials)
	_, err = s.Authenticate(ctx, "ghost", "password1")
	require.ErrorIs(t, err, ErrBadCredentials)
}

func TestSessionLifecycle(t *testing.T) {
	s, c := newStore(t)
	ctx := context.Background()
	u, _ := s.CreateFirstAdmin(ctx, "alice", "password1")
	tok, err := s.NewSession(ctx, u.ID)
	require.NoError(t, err)
	got, _, err := s.UserForToken(ctx, tok)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	require.NoError(t, s.DeleteSession(ctx, tok))
	_, _, err = s.UserForToken(ctx, tok)
	require.ErrorIs(t, err, ErrNoSession)

	tok, _ = s.NewSession(ctx, u.ID)
	c.t = c.t.Add(31 * 24 * time.Hour)
	_, _, err = s.UserForToken(ctx, tok)
	require.ErrorIs(t, err, ErrNoSession)
	_, _, err = s.UserForToken(ctx, "bogus")
	require.ErrorIs(t, err, ErrNoSession)
}

func TestSessionSlides(t *testing.T) {
	s, c := newStore(t)
	ctx := context.Background()
	u, _ := s.CreateFirstAdmin(ctx, "alice", "password1")
	start := c.t
	tok, _ := s.NewSession(ctx, u.ID)
	exp := func() int64 {
		var e int64
		require.NoError(t, s.DB.QueryRow(`SELECT expires_at FROM sessions`).Scan(&e))
		return e
	}
	c.t = start.Add(10 * 24 * time.Hour) // more than half left: unchanged
	_, _, err := s.UserForToken(ctx, tok)
	require.NoError(t, err)
	require.Equal(t, start.Add(30*24*time.Hour).Unix(), exp())
	c.t = start.Add(16 * 24 * time.Hour)
	_, _, err = s.UserForToken(ctx, tok)
	require.NoError(t, err)
	require.Equal(t, start.Add(46*24*time.Hour).Unix(), exp())
}

func TestTokenNotStoredPlain(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	u, _ := s.CreateFirstAdmin(ctx, "alice", "password1")
	tok, _ := s.NewSession(ctx, u.ID)
	var h string
	require.NoError(t, s.DB.QueryRow(`SELECT token_hash FROM sessions`).Scan(&h))
	require.NotEqual(t, tok, h)
	require.Len(t, tok, 43)
}

func TestGuestDoesNotCountForSetup(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	g, err := s.EnsureGuest(ctx)
	require.NoError(t, err)
	require.True(t, g.IsGuest)
	require.Equal(t, "user", g.Role)
	needed, err := s.SetupNeeded(ctx)
	require.NoError(t, err)
	require.True(t, needed)
	_, err = s.CreateFirstAdmin(ctx, "admin", "password1")
	require.NoError(t, err)
	g2, err := s.EnsureGuest(ctx)
	require.NoError(t, err)
	require.Equal(t, g.ID, g2.ID)
}

func TestGuestCannotLogIn(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.EnsureGuest(context.Background())
	require.NoError(t, err)
	_, err = s.Authenticate(context.Background(), "guest", "anything-long")
	require.ErrorIs(t, err, ErrBadCredentials)
}

func TestEnsureGuestNameTaken(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.CreateFirstAdmin(context.Background(), "Guest", "password1")
	require.NoError(t, err)
	_, err = s.EnsureGuest(context.Background())
	require.ErrorIs(t, err, ErrGuestNameTaken)
}

func TestUserByName(t *testing.T) {
	s, _ := newStore(t)
	a, err := s.CreateFirstAdmin(context.Background(), "admin", "password1")
	require.NoError(t, err)
	u, err := s.UserByName(context.Background(), "ADMIN")
	require.NoError(t, err)
	require.Equal(t, a.ID, u.ID)
	_, err = s.UserByName(context.Background(), "nobody")
	require.ErrorIs(t, err, ErrNoUser)
}

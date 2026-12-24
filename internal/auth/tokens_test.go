package auth

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPITokenLifecycle(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	u, err := s.CreateFirstAdmin(ctx, "alice", "password1")
	require.NoError(t, err)

	_, _, err = s.NewAPIToken(ctx, u.ID, "   ")
	require.ErrorIs(t, err, ErrTokenName)
	_, _, err = s.NewAPIToken(ctx, u.ID, strings.Repeat("x", 65))
	require.ErrorIs(t, err, ErrTokenName)

	tok, plain, err := s.NewAPIToken(ctx, u.ID, "  Home Assistant ")
	require.NoError(t, err)
	require.Equal(t, "Home Assistant", tok.Name)
	require.True(t, strings.HasPrefix(plain, "printery_"))
	require.Len(t, plain, 52)
	var stored string
	require.NoError(t, s.DB.QueryRow(`SELECT token_hash FROM api_tokens`).Scan(&stored))
	require.NotContains(t, stored, plain[9:])

	got, err := s.UserForAPIToken(ctx, plain)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	list, err := s.ListAPITokens(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.NotNil(t, list[0].LastUsedAt)

	empty, err := s.ListAPITokens(ctx, u.ID+99)
	require.NoError(t, err)
	require.NotNil(t, empty)
	require.ErrorIs(t, s.DeleteAPIToken(ctx, u.ID+99, tok.ID), ErrNoToken)
	_, err = s.UserForAPIToken(ctx, "nope")
	require.ErrorIs(t, err, ErrNoSession)

	require.NoError(t, s.DeleteAPIToken(ctx, u.ID, tok.ID))
	_, err = s.UserForAPIToken(ctx, plain)
	require.ErrorIs(t, err, ErrNoSession)
}

func TestTokenCascadeOnUserDelete(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	u, err := s.CreateFirstAdmin(ctx, "alice", "password1")
	require.NoError(t, err)
	_, _, err = s.NewAPIToken(ctx, u.ID, "x")
	require.NoError(t, err)
	_, err = s.DB.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
	require.NoError(t, err)
	var n int
	require.NoError(t, s.DB.QueryRow(`SELECT COUNT(*) FROM api_tokens`).Scan(&n))
	require.Zero(t, n)
}

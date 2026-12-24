package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$"))
	ok, err := VerifyPassword(h, "correct horse")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = VerifyPassword(h, "wrong horse")
	require.NoError(t, err)
	require.False(t, ok)
	_, err = VerifyPassword("garbage", "x")
	require.Error(t, err)
}

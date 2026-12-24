//go:build integration

package discovery

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBrowseSmoke(t *testing.T) {
	_, err := DNSSDBrowser{}.Browse(context.Background(), 2*time.Second)
	require.NoError(t, err)
}

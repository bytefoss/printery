package testpage

import (
	"bytes"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/stretchr/testify/require"
)

func pages(t *testing.T, b []byte) int {
	t.Helper()
	require.NoError(t, api.Validate(t.Context(), bytes.NewReader(b), nil, nil))
	n, err := api.PageCount(t.Context(), bytes.NewReader(b), nil)
	require.NoError(t, err)
	return n
}

func TestTestPagePDF(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)
	b := PDF("Office (2nd floor)", now)
	require.True(t, bytes.HasPrefix(b, []byte("%PDF-1.4")))
	require.True(t, bytes.HasSuffix(bytes.TrimSpace(b), []byte("%%EOF")))
	require.Equal(t, 1, pages(t, b))
	for _, s := range []string{"Printery", `Office \(2nd floor\)`, "2026-12-16"} {
		require.Contains(t, string(b), s)
	}

	b = PDF(`a\b)(`, now)
	require.Contains(t, string(b), `a\\b\)\(`)
	require.Equal(t, 1, pages(t, b))

	b = PDF("Принтер", now)
	require.Contains(t, string(b), "???????")
	require.Equal(t, 1, pages(t, b))
}

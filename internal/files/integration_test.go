//go:build integration

package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Needs cupsfilter (runs in the container test target).
func TestCupsfilterToPDF(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out.pdf")
	require.NoError(t, CupsfilterToPDF(1<<20)(context.Background(), "testdata/hello.txt", dst))
	n, err := pdfPages(context.Background(), dst, 1<<20)
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, 1)
	_, err = os.Stat(dst)
	require.NoError(t, err)
}

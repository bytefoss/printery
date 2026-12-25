package files

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/stretchr/testify/require"
)

// sizedPDF builds a PDF whose page i is widths[i] points wide, so pages can be told apart.
func sizedPDF(widths ...int) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range widths {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, len(widths)))
	for _, w := range widths {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d 200] >>", w))
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return b.Bytes()
}

func TestTrimKeepsOnlyTheChosenPages(t *testing.T) {
	s := newBareStore(t)
	for _, r := range []string{" 2 - 3 ", "1,3"} {
		path, err := s.Trim(context.Background(), File{PrintPath: "testdata/three.pdf"}, r)
		require.NoError(t, err, r)
		require.Equal(t, s.Dir, filepath.Dir(path))
		n, err := pdfPages(context.Background(), path, s.MaxBytes)
		require.NoError(t, err)
		require.Equal(t, 2, n, r)
		require.NoError(t, os.Remove(path))
	}
	_, err := s.Trim(context.Background(), File{PrintPath: "testdata/truncated.pdf"}, "1")
	require.ErrorIs(t, err, ErrCorrupt)
	requireEmptyDir(t, s)
}

func TestTrimKeepsTheRightPagesInDocumentOrder(t *testing.T) {
	s := newBareStore(t)
	src := filepath.Join(t.TempDir(), "sized.pdf")
	require.NoError(t, os.WriteFile(src, sizedPDF(100, 200, 300, 400, 500), 0o600))
	path, err := s.Trim(context.Background(), File{PrintPath: src}, "4,2-3")
	require.NoError(t, err)
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	dims, err := api.PageDims(context.Background(), f, pdfConf(s.MaxBytes))
	require.NoError(t, err)
	var widths []float64
	for _, d := range dims {
		widths = append(widths, d.Width)
	}
	require.Equal(t, []float64{200, 300, 400}, widths)
}

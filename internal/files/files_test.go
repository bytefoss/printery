package files

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s := newBareStore(t)
	_, err := s.DB.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES('u','x','user',1)`)
	require.NoError(t, err)
	return s
}

func newBareStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	dir := filepath.Join(t.TempDir(), "uploads")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	return &Store{DB: d, Dir: dir, MaxBytes: 1 << 20, Now: func() time.Time { return time.Unix(1000, 0) }}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return b
}

func requireEmptyDir(t *testing.T, s *Store) {
	t.Helper()
	ents, err := os.ReadDir(s.Dir)
	require.NoError(t, err)
	require.Empty(t, ents)
}

func TestSaveCountsPDFPages(t *testing.T) {
	s := newStore(t)
	f, err := s.Save(context.Background(), 1, "a.pdf", bytes.NewReader(fixture(t, "three.pdf")))
	require.NoError(t, err)
	require.Equal(t, 3, f.Pages)
	require.Equal(t, KindPDF, f.Kind)
	require.Equal(t, f.Path, f.PrintPath)
	got, err := s.Get(context.Background(), f.ID)
	require.NoError(t, err)
	require.Equal(t, f.ID, got.ID)
	require.EqualValues(t, len(fixture(t, "three.pdf")), got.Size)
}

func TestSaveImages(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"tiny.jpg", "tiny.png"} {
		f, err := s.Save(context.Background(), 1, n, bytes.NewReader(fixture(t, n)))
		require.NoError(t, err)
		require.Equal(t, 1, f.Pages)
	}
}

func TestSaveRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"encrypted": {fixture(t, "encrypted.pdf"), ErrEncrypted},
		"corrupt":   {fixture(t, "truncated.pdf"), ErrCorrupt},
		"empty":     {nil, ErrEmpty},
		"zip":       {fixture(t, "zip-as.pdf"), ErrUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			_, err := s.Save(context.Background(), 1, "x.pdf", bytes.NewReader(tc.data))
			require.ErrorIs(t, err, tc.want)
			requireEmptyDir(t, s)
			var n int
			require.NoError(t, s.DB.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n))
			require.Zero(t, n)
		})
	}
}

func TestSaveTooLarge(t *testing.T) {
	s := newStore(t)
	s.MaxBytes = 1024
	r := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("a"), 2048))}
	_, err := s.Save(context.Background(), 1, "big.txt", r)
	require.ErrorIs(t, err, ErrTooLarge)
	requireEmptyDir(t, s)
	require.LessOrEqual(t, r.n, 1025)
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestSaveTextConvertsToPDF(t *testing.T) {
	s := newStore(t)
	s.ToPDF = func(_ context.Context, src, dst string) error {
		require.True(t, strings.HasPrefix(src, s.Dir))
		return os.WriteFile(dst, fixture(t, "one.pdf"), 0o644)
	}
	f, err := s.Save(context.Background(), 1, "hello.txt", bytes.NewReader(fixture(t, "hello.txt")))
	require.NoError(t, err)
	require.Equal(t, KindText, f.Kind)
	require.True(t, strings.HasSuffix(f.PrintPath, ".pdf"))
	require.Equal(t, 1, f.Pages)
}

func TestSaveTextConversionFailureCleansUp(t *testing.T) {
	s := newStore(t)
	s.ToPDF = func(_ context.Context, _, dst string) error {
		os.WriteFile(dst, []byte("partial"), 0o644)
		return io.ErrUnexpectedEOF
	}
	_, err := s.Save(context.Background(), 1, "hello.txt", bytes.NewReader(fixture(t, "hello.txt")))
	require.Error(t, err)
	requireEmptyDir(t, s)
}

func TestSaveStoresOnlyIDOnDisk(t *testing.T) {
	s := newStore(t)
	f, err := s.Save(context.Background(), 1, `..\..\evil/../x.pdf`, bytes.NewReader(fixture(t, "one.pdf")))
	require.NoError(t, err)
	require.Equal(t, "x.pdf", f.OriginalName)
	require.Equal(t, filepath.Join(s.Dir, f.ID), f.Path)
	long := strings.Repeat("é", 200)
	f, err = s.Save(context.Background(), 1, long, bytes.NewReader(fixture(t, "one.pdf")))
	require.NoError(t, err)
	require.LessOrEqual(t, len(f.OriginalName), 255)
}

func TestSavePanicInCounterIsCorrupt(t *testing.T) {
	s := newStore(t)
	s.Count = func(context.Context, string) (int, error) { panic("boom") }
	_, err := s.Save(context.Background(), 1, "a.pdf", bytes.NewReader(fixture(t, "one.pdf")))
	require.ErrorIs(t, err, ErrCorrupt)
	requireEmptyDir(t, s)
}

func TestSaveTimeoutIsErrTooSlow(t *testing.T) {
	s := newStore(t)
	s.Timeout = 20 * time.Millisecond
	s.Count = func(ctx context.Context, _ string) (int, error) { <-ctx.Done(); return 0, ctx.Err() }
	_, err := s.Save(context.Background(), 1, "a.pdf", bytes.NewReader(fixture(t, "one.pdf")))
	require.ErrorIs(t, err, ErrTooSlow)
	requireEmptyDir(t, s)
}

func TestSlotsBoundConcurrency(t *testing.T) {
	s := newStore(t)
	s.Slots = make(chan struct{}, 1)
	release := make(chan struct{})
	started := make(chan struct{})
	s.Count = func(context.Context, string) (int, error) { close(started); <-release; return 1, nil }
	done := make(chan error, 1)
	go func() {
		_, err := s.Save(context.Background(), 1, "a.pdf", bytes.NewReader(fixture(t, "one.pdf")))
		done <- err
	}()
	<-started
	// the second parse cannot get a slot and gives up with its context
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := s.Save(ctx, 1, "b.pdf", bytes.NewReader(fixture(t, "one.pdf")))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	close(release)
	require.NoError(t, <-done)
}

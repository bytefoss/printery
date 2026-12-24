package scans

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/db"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/escl/escltest"
	"github.com/bytefoss/printery/internal/printers"
)

type fakeScanners map[string]printers.Scanner

func (f fakeScanners) Scanner(_ context.Context, id string) (printers.Scanner, error) {
	if s, ok := f[id]; ok {
		return s, nil
	}
	return printers.Scanner{}, printers.ErrNotFound
}

type env struct {
	*Service
	fake *escltest.Fake
	skip atomic.Int64 // how far the clock was moved
	ann  auth.User
	bob  auth.User
}

func newEnv(t *testing.T) *env {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	e := &env{fake: escltest.New(t)}
	start := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	e.Service = &Service{
		DB: d, Dir: filepath.Join(t.TempDir(), "scans"),
		Scanners: fakeScanners{"p_1": {ID: "p_1", Name: "Office", URI: e.fake.URL}},
		Client:   &escl.Client{Retry: time.Millisecond},
		Now:      func() time.Time { return start.Add(time.Duration(e.skip.Load())) },
	}
	for i, u := range []*auth.User{&e.ann, &e.bob} {
		*u = auth.User{Username: []string{"ann", "bob"}[i], Role: "user"}
		res, err := d.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES(?,'x','user',1)`, u.Username)
		require.NoError(t, err)
		u.ID, _ = res.LastInsertId()
	}
	t.Cleanup(e.close)
	return e
}

func (e *env) forward(d time.Duration) { e.skip.Add(int64(d)) }

func (e *env) begin(t *testing.T, u auth.User) Session {
	x, _, err := e.Start(context.Background(), u, false, "p_1")
	require.NoError(t, err)
	return x
}

var feederSet = escl.Settings{Source: "feeder", Color: "color", Resolution: 100, Size: "a4"}

// idle waits until the session's background work is over.
func (e *env) idle(t *testing.T, u auth.User, id string) (x Session) {
	require.Eventually(t, func() bool {
		var err error
		x, err = e.Get(u, id)
		return err == nil && x.State != "scanning" && x.State != "saving"
	}, 20*time.Second, 2*time.Millisecond)
	return x
}

func (e *env) scan(t *testing.T, u auth.User, id string) Session {
	require.NoError(t, e.Scan(context.Background(), u, id, feederSet))
	return e.idle(t, u, id)
}

func (e *env) finish(t *testing.T, u auth.User, id string) Session {
	require.NoError(t, e.Finish(u, id, "pdf"))
	x := e.idle(t, u, id)
	require.Equal(t, "finished", x.State, x.Error)
	return x
}

func sheets(n int) (out [][]byte) {
	for range n {
		out = append(out, escltest.JPEG(40, 60, true))
	}
	return out
}

func TestScanAndFinish(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(2)
	id := e.begin(t, e.ann).ID
	x := e.scan(t, e.ann, id)
	require.Equal(t, "ready", x.State)
	require.Empty(t, x.Error)
	require.Equal(t, []Page{{ID: 1, Width: 40, Height: 60, dpi: 100}, {ID: 2, Width: 40, Height: 60, dpi: 100}}, x.Pages)
	require.NoError(t, e.RemovePage(e.ann, id, 1))
	require.ErrorIs(t, e.RemovePage(e.ann, id, 1), ErrNotFound)
	x = e.finish(t, e.ann, id)
	require.Equal(t, "scan-Office-2026-12-22-0930.pdf", x.FileName)

	b, err := os.ReadFile(filepath.Join(e.Dir, id, "result"))
	require.NoError(t, err)
	n, err := api.PageCount(t.Context(), bytes.NewReader(b), nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	log, err := e.Log(context.Background(), e.ann.ID, false)
	require.NoError(t, err)
	require.Equal(t, []Entry{{ID: 1, Username: "ann", ScannerName: "Office", Pages: 1, Format: "pdf", CreatedAt: log[0].CreatedAt}}, log)
	require.True(t, e.Now().Equal(log[0].CreatedAt))
	log, _ = e.Log(context.Background(), e.bob.ID, false)
	require.Empty(t, log)
	log, _ = e.Log(context.Background(), e.bob.ID, true)
	require.Len(t, log, 1)
}

func TestLock(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(1)
	ctx := context.Background()
	id := e.begin(t, e.ann).ID
	_, _, err := e.Start(ctx, e.bob, false, "p_1")
	require.EqualError(t, err, "Scanner busy (in use by ann)")
	require.ErrorIs(t, err, ErrInUse)
	require.NoError(t, e.Cancel(e.ann, id))
	id = e.begin(t, e.bob).ID

	e.scan(t, e.bob, id)
	e.finish(t, e.bob, id)
	e.begin(t, e.ann)

	e.forward(10*time.Minute + time.Second)
	e.begin(t, e.bob)
	_, _, err = e.Start(ctx, e.bob, false, "p_9")
	require.ErrorIs(t, err, printers.ErrNotFound)
}

func TestResume(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(2)
	x, created, err := e.Start(context.Background(), e.ann, false, "p_1")
	require.NoError(t, err)
	require.True(t, created)
	require.Len(t, x.ID, 32)
	e.scan(t, e.ann, x.ID)
	again, created, err := e.Start(context.Background(), e.ann, false, "p_1")
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, x.ID, again.ID)
	require.Len(t, again.Pages, 2)
}

func TestGuestsDoNotShareSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	x, _, err := e.Start(ctx, e.ann, true, "p_1")
	require.NoError(t, err)
	for _, guest := range []bool{true, false} {
		_, _, err = e.Start(ctx, e.ann, guest, "p_1")
		require.ErrorIs(t, err, ErrInUse)
	}
	_, err = e.Get(e.ann, x.ID) // the first guest still reaches it by its id
	require.NoError(t, err)
}

func TestIdleExpiry(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(1)
	id := e.begin(t, e.ann).ID
	e.scan(t, e.ann, id)
	e.forward(9*time.Minute + 59*time.Second)
	e.sweep()
	require.DirExists(t, filepath.Join(e.Dir, id))
	e.forward(2 * time.Second)
	e.sweep()
	_, err := e.Get(e.ann, id)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoDirExists(t, filepath.Join(e.Dir, id))

	id = e.begin(t, e.ann).ID
	e.fake.Lock()
	e.fake.Block = make(chan struct{})
	e.fake.Unlock()
	require.NoError(t, e.Scan(context.Background(), e.ann, id, feederSet))
	e.forward(30 * time.Minute)
	e.sweep()
	x, err := e.Get(e.ann, id)
	require.NoError(t, err)
	require.Equal(t, "scanning", x.State)
	close(e.fake.Block)
	e.idle(t, e.ann, id)
	e.sweep() // a scan that just ended counts as activity
	_, err = e.Get(e.ann, id)
	require.NoError(t, err)
}

func TestJamKeepsPages(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages, e.fake.FailAfter, e.fake.FailState = sheets(9), 6, "ScannerAdfJam"
	id := e.begin(t, e.ann).ID
	x := e.scan(t, e.ann, id)
	require.Len(t, x.Pages, 6)
	require.Equal(t, "ready", x.State)
	require.Equal(t, "Paper jam. Clear it, then scan the remaining pages.", x.Error)

	e.fake.Lock()
	e.fake.Pages, e.fake.FailAfter, e.fake.AdfState = sheets(3), 0, ""
	e.fake.Unlock()
	x = e.scan(t, e.ann, id)
	require.Len(t, x.Pages, 9)
	require.Empty(t, x.Error)
}

func TestCancelWhileScanning(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages, e.fake.Block = sheets(1), make(chan struct{})
	id := e.begin(t, e.ann).ID
	require.NoError(t, e.Scan(context.Background(), e.ann, id, feederSet))
	require.ErrorIs(t, e.Scan(context.Background(), e.ann, id, feederSet), ErrWorking)
	require.ErrorIs(t, e.Finish(e.ann, id, "pdf"), ErrWorking)
	require.Eventually(t, func() bool { e.fake.Lock(); defer e.fake.Unlock(); return e.fake.Asked == 1 }, 10*time.Second, 2*time.Millisecond)
	require.NoError(t, e.Cancel(e.ann, id))
	require.NoDirExists(t, filepath.Join(e.Dir, id))
	e.fake.Lock()
	require.Equal(t, 1, e.fake.Deleted)
	e.fake.Unlock()
	e.begin(t, e.bob)
}

func TestScanRefusals(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.begin(t, e.ann).ID
	bad := feederSet
	bad.Resolution = 1200
	require.ErrorIs(t, e.Scan(ctx, e.ann, id, bad), escl.ErrUnsupported)
	require.ErrorIs(t, e.Scan(ctx, e.bob, id, feederSet), ErrNotFound)
	require.ErrorIs(t, e.Finish(e.ann, id, "pdf"), ErrNoPages)
	require.ErrorIs(t, e.Finish(e.ann, id, "tiff"), ErrFormat)
	e.fake.Close()
	require.ErrorIs(t, e.Scan(ctx, e.ann, id, feederSet), escl.ErrUnreachable)
	x, err := e.Get(e.ann, id)
	require.NoError(t, err)
	require.Equal(t, "ready", x.State)
}

func TestBadPageRefused(t *testing.T) {
	huge := escltest.JPEG(40, 60, true)
	i := bytes.Index(huge, []byte{0xff, 0xc0})
	require.Positive(t, i)
	binary.BigEndian.PutUint16(huge[i+5:], 20000)
	binary.BigEndian.PutUint16(huge[i+7:], 20000)
	for name, body := range map[string][]byte{"not a jpeg": []byte("<html>"), "huge": huge} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.fake.Pages = [][]byte{sheets(1)[0], body}
			id := e.begin(t, e.ann).ID
			x := e.scan(t, e.ann, id)
			require.Len(t, x.Pages, 1)
			require.Equal(t, "ready", x.State)
			require.NotEmpty(t, x.Error)
			files, err := os.ReadDir(filepath.Join(e.Dir, id))
			require.NoError(t, err)
			require.Len(t, files, 1)
		})
	}
}

func TestPageLimit(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(203)
	id := e.begin(t, e.ann).ID
	x := e.scan(t, e.ann, id)
	require.Len(t, x.Pages, 200)
	require.Contains(t, x.Error, "200 pages")
	require.ErrorIs(t, e.Scan(context.Background(), e.ann, id, feederSet), errLimit)
}

func TestStartupEmptiesDir(t *testing.T) {
	e := newEnv(t)
	old := filepath.Join(e.Dir, "old")
	require.NoError(t, os.MkdirAll(old, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(old, "page-1.jpg"), []byte("x"), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.Run(ctx) }()
	require.Eventually(t, func() bool { _, err := os.Stat(old); return os.IsNotExist(err) }, 10*time.Second, 2*time.Millisecond)

	e.fake.Pages = sheets(1)
	id := e.begin(t, e.ann).ID
	e.scan(t, e.ann, id)
	cancel()
	<-done
	left, err := os.ReadDir(e.Dir)
	require.NoError(t, err)
	require.Empty(t, left)
}

func TestLogSurvivesRemovals(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(1)
	id := e.begin(t, e.ann).ID
	e.scan(t, e.ann, id)
	_, err := e.DB.Exec(`DELETE FROM users WHERE id = ?`, e.ann.ID) // even while the session is open
	require.NoError(t, err)
	delete(e.Scanners.(fakeScanners), "p_1")
	e.finish(t, e.ann, id)
	log, err := e.Log(context.Background(), e.bob.ID, true)
	require.NoError(t, err)
	require.Len(t, log, 1)
	require.Equal(t, "ann", log[0].Username)
	require.Equal(t, "Office", log[0].ScannerName)
}

func TestFileNameIsSafe(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	require.Equal(t, "scan-a-b--c--2026-12-22-0930", baseName("a/b:\"c\n", at))
	require.Equal(t, "scan-Büro 2-2026-12-22-0930", baseName("Büro 2", at))
}

func TestSaveFailureKeepsPages(t *testing.T) {
	e := newEnv(t)
	e.fake.Pages = sheets(1)
	id := e.begin(t, e.ann).ID
	e.scan(t, e.ann, id)
	require.NoError(t, os.Remove(filepath.Join(e.Dir, id, "page-1.jpg")))
	require.NoError(t, e.Finish(e.ann, id, "png"))
	x := e.idle(t, e.ann, id)
	require.Equal(t, "ready", x.State)
	require.Len(t, x.Pages, 1)
	require.Contains(t, x.Error, "Couldn't save the file")
}

func TestStorePageLimit(t *testing.T) {
	_, _, err := storePage(filepath.Join(t.TempDir(), "p"), io.LimitReader(zeros{}, maxPageBytes+10))
	require.ErrorIs(t, err, errBadPage)
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

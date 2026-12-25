package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/db"
	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/files"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/printers"
)

type fakeRunner struct {
	mu       sync.Mutex
	calls    [][]string
	nextID   int
	failLp   map[int]bool // 1-based lp call number that fails
	cancelFn func(args []string) error
	lps      int
	onLp     func()
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	switch name {
	case "lp":
		f.lps++
		if f.onLp != nil {
			f.onLp()
		}
		if f.failLp[f.lps] {
			return nil, errors.New("lp: exit status 1: printer is on fire")
		}
		f.nextID++
		return []byte(fmt.Sprintf("request id is %s-%d (1 file(s))\n", args[1], 100+f.nextID)), nil
	case "cancel":
		if f.cancelFn != nil {
			return nil, f.cancelFn(args)
		}
	}
	return nil, nil
}

func (f *fakeRunner) names() (out []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c[0] == "lp" {
			out = append(out, c[len(c)-1])
		}
	}
	return
}

type env struct {
	svc        *Service
	run        *fakeRunner
	pid        string
	alice, bob auth.User
	admin      auth.User
	caps       *ipp.Capabilities // what the fake printer reports
	queryErr   error
}

var testCaps = ipp.Capabilities{Sides: []string{"one-sided", "two-sided-long-edge"}, MaxCopies: 9}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	e := &env{run: &fakeRunner{}}
	pr := &printers.Service{
		DB: d, Cups: &cups.Client{R: &fakeRunner{}},
		Query: func(context.Context, string) (ipp.Capabilities, error) {
			if e.queryErr != nil {
				return ipp.Capabilities{}, e.queryErr
			}
			c := testCaps
			return c, nil
		},
		Browser: emptyBrowser{}, CupsPPDDir: t.TempDir(), PPDCacheDir: t.TempDir(),
	}
	p, err := pr.Add(context.Background(), "Office", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	e.pid = p.ID
	e.svc = &Service{
		DB: d, Printers: pr, Files: &files.Store{DB: d}, Cups: &cups.Client{R: e.run}, Hub: NewHub(),
		Now: func() time.Time { return time.Unix(5000, 0) },
	}
	mk := func(name, role string) auth.User {
		res, err := d.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES(?,?,?,1)`, name, "x", role)
		require.NoError(t, err)
		id, _ := res.LastInsertId()
		return auth.User{ID: id, Username: name, Role: role}
	}
	e.alice, e.bob, e.admin = mk("alice", "user"), mk("bob", "user"), mk("root", "admin")
	return e
}

type emptyBrowser struct{}

func (emptyBrowser) Browse(context.Context, time.Duration) ([]discovery.Found, error) {
	return nil, nil
}

func (e *env) addFile(t *testing.T, id string, owner auth.User, pages int) {
	t.Helper()
	_, err := e.svc.DB.Exec(`INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES(?,?,?,?,?,?,?,?,1)`, id, owner.ID, id+".pdf", "pdf", 10, pages, "/up/"+id, "/up/"+id+".pdf")
	require.NoError(t, err)
}

func (e *env) jobCount(t *testing.T) (n int) {
	require.NoError(t, e.svc.DB.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n))
	return
}

func TestSubmitOneJobPerFileInOrder(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 3)
	e.addFile(t, "f2", e.alice, 3)
	js, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f2", "f1"}, Options{Copies: 2, Sides: "one-sided"})
	require.NoError(t, err)
	require.Len(t, js, 2)
	require.Equal(t, []string{"/up/f2.pdf", "/up/f1.pdf"}, e.run.names())
	call := e.run.calls[0]
	require.Equal(t, []string{"lp", "-d", e.pid, "-t", "f2.pdf", "-n", "2", "-o", "sides=one-sided", "--", "/up/f2.pdf"}, call)
	for i, j := range js {
		require.Equal(t, "queued", j.State)
		require.Equal(t, "alice", j.Username)
		require.Equal(t, "Office", j.PrinterName)
		require.True(t, j.FileAvailable)
		require.Equal(t, []string{"f2.pdf", "f1.pdf"}[i], j.FileName)
	}
	var cid int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT cups_job_id FROM jobs WHERE id=?`, js[0].ID).Scan(&cid))
	require.Equal(t, 101, cid)
}

func TestSubmitPartialLpFailure(t *testing.T) {
	e := newEnv(t)
	e.run.failLp = map[int]bool{2: true}
	e.addFile(t, "f1", e.alice, 1)
	e.addFile(t, "f2", e.alice, 1)
	e.addFile(t, "f3", e.alice, 1)
	js, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1", "f2", "f3"}, Options{})
	require.NoError(t, err)
	require.Equal(t, "queued", js[0].State)
	require.Equal(t, "failed", js[1].State)
	require.Contains(t, js[1].Reason, "printer is on fire")
	require.Equal(t, "queued", js[2].State)
}

func TestSubmitRejectsOthersFile(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "mine", e.alice, 1)
	e.addFile(t, "theirs", e.bob, 1)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"mine", "theirs"}, Options{})
	require.ErrorIs(t, err, files.ErrNotFound)
	require.Empty(t, e.run.names(), "no lp may run")
	require.Equal(t, 0, e.jobCount(t))
	// admins may print anyone's file
	_, err = e.svc.Submit(context.Background(), e.admin, e.pid, []string{"theirs"}, Options{})
	require.NoError(t, err)
}

func TestSubmitInvalidRangeIs400(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 3)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{PageRanges: "1-999"})
	require.ErrorIs(t, err, ErrBadRange)
	w := serve(t, e, e.alice, "POST", "/api/v1/jobs", fmt.Sprintf(`{"printer_id":%q,"file_ids":["f1"],"options":{"page_ranges":"1 2"}}`, e.pid))
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), `1 2`)
}

func TestSubmitValidatesAllBeforeAnyLp(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "ok", e.alice, 5)
	e.addFile(t, "short", e.alice, 2)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"ok", "short"}, Options{PageRanges: "4-5"})
	require.ErrorIs(t, err, ErrBadRange)
	require.Contains(t, err.Error(), "short.pdf")
	require.Empty(t, e.run.names())
	require.Equal(t, 0, e.jobCount(t))
}

func TestSubmitRefreshesMissingCapabilities(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 1)
	_, err := e.svc.DB.Exec(`UPDATE printers SET capabilities_json=NULL, capabilities_at=NULL`)
	require.NoError(t, err)
	_, err = e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{Sides: "two-sided-long-edge"})
	require.NoError(t, err)

	_, err = e.svc.DB.Exec(`UPDATE printers SET capabilities_json=NULL, capabilities_at=NULL`)
	require.NoError(t, err)
	e.queryErr = ipp.ErrUnreachable
	_, err = e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.ErrorIs(t, err, ErrUnreachable)
	w := serve(t, e, e.alice, "POST", "/api/v1/jobs", fmt.Sprintf(`{"printer_id":%q,"file_ids":["f1"]}`, e.pid))
	require.Equal(t, 502, w.Code)
	require.Contains(t, w.Body.String(), "printer is not reachable")
}

func TestSubmitPublishesAndKicks(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 1)
	ch, unsub := e.svc.Hub.Subscribe(e.alice)
	defer unsub()
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.NoError(t, err)
	require.Equal(t, "queued", (<-ch).State)
	require.Len(t, e.svc.Hub.kick, 1)
}

func TestCancelRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addFile(t, "f1", e.alice, 1)
	submit := func() Job {
		js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f1"}, Options{})
		require.NoError(t, err)
		return js[0]
	}
	setState := func(id int64, st string) {
		_, err := e.svc.DB.Exec(`UPDATE jobs SET state=? WHERE id=?`, st, id)
		require.NoError(t, err)
	}
	done := submit()
	setState(done.ID, "done")
	require.ErrorIs(t, e.svc.Cancel(ctx, e.alice, done.ID), ErrNotCancellable)

	j := submit()
	require.ErrorIs(t, e.svc.Cancel(ctx, e.bob, j.ID), ErrNotFound)
	require.ErrorIs(t, e.svc.Cancel(ctx, e.alice, 9999), ErrNotFound)

	ch, unsub := e.svc.Hub.Subscribe(e.alice)
	defer unsub()
	require.NoError(t, e.svc.Cancel(ctx, e.admin, j.ID))
	got, err := getJob(ctx, e.svc.DB, j.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", got.State)
	require.Equal(t, "cancelled", (<-ch).State, "cancel must publish without waiting for the poller")
	require.Equal(t, []string{"cancel", e.pid + "-102"}, e.run.calls[len(e.run.calls)-1])

	// CUPS already forgot the job: still cancelled locally.
	j2 := submit()
	e.run.cancelFn = func([]string) error { return errors.New("cancel: cancel-job failed: Job #103 does not exist.") }
	require.NoError(t, e.svc.Cancel(ctx, e.alice, j2.ID))
	// A real CUPS failure is surfaced and leaves the row alone.
	j3 := submit()
	e.run.cancelFn = func([]string) error { return errors.New("cancel: Forbidden") }
	require.Error(t, e.svc.Cancel(ctx, e.alice, j3.ID))
	got, _ = getJob(ctx, e.svc.DB, j3.ID)
	require.Equal(t, "queued", got.State)
}

func TestReprintFileGone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addFile(t, "f1", e.alice, 2)
	js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f1"}, Options{Copies: 3, PageRanges: "1-2"})
	require.NoError(t, err)

	again, err := e.svc.Reprint(ctx, e.alice, js[0].ID)
	require.NoError(t, err)
	require.Equal(t, js[0].Options, again[0].Options)
	require.NotEqual(t, js[0].ID, again[0].ID)
	_, err = e.svc.Reprint(ctx, e.bob, js[0].ID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = e.svc.DB.Exec(`UPDATE files SET deleted_at=9 WHERE id='f1'`)
	require.NoError(t, err)
	_, err = e.svc.Reprint(ctx, e.alice, js[0].ID)
	require.ErrorIs(t, err, ErrFileGone)
	w := serve(t, e, e.alice, "POST", fmt.Sprintf("/api/v1/jobs/%d/reprint", js[0].ID), "")
	require.Equal(t, 410, w.Code)
	list, err := e.svc.List(ctx, e.alice, false, 50, 0)
	require.NoError(t, err)
	require.False(t, list[0].FileAvailable)
}

func TestListScopeAllIgnoredForUsers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addFile(t, "a", e.alice, 1)
	e.addFile(t, "b", e.bob, 1)
	_, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"a"}, Options{})
	require.NoError(t, err)
	_, err = e.svc.Submit(ctx, e.bob, e.pid, []string{"b"}, Options{})
	require.NoError(t, err)

	mine, err := e.svc.List(ctx, e.alice, true, 50, 0)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	require.Equal(t, "alice", mine[0].Username)
	all, err := e.svc.List(ctx, e.admin, true, 50, 0)
	require.NoError(t, err)
	require.Len(t, all, 2)
	require.Equal(t, "bob", all[0].Username, "newest first")
	adminMine, err := e.svc.List(ctx, e.admin, false, 50, 0)
	require.NoError(t, err)
	require.Empty(t, adminMine)
	page, err := e.svc.List(ctx, e.admin, true, 50, all[0].ID)
	require.NoError(t, err)
	require.Len(t, page, 1)
}

func TestListOwnerDeletedKeepsUsername(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "a", e.alice, 1)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"a"}, Options{})
	require.NoError(t, err)
	// user_id goes NULL when the user is deleted; owner_label survives. (files cascade, so drop FK use.)
	_, err = e.svc.DB.Exec(`UPDATE jobs SET user_id=NULL`)
	require.NoError(t, err)
	all, err := e.svc.List(context.Background(), e.admin, true, 50, 0)
	require.NoError(t, err)
	require.Nil(t, all[0].UserID)
	require.Equal(t, "alice", all[0].Username)
}

func TestSubmitSurvivesRequestCancel(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 1)
	e.addFile(t, "f2", e.alice, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.run.onLp = cancel // the client disconnects while the first lp runs
	js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f1", "f2"}, Options{})
	require.NoError(t, err)
	require.Len(t, js, 2)
	require.Equal(t, []string{"/up/f1.pdf", "/up/f2.pdf"}, e.run.names())
	require.Equal(t, 2, e.jobCount(t))
	require.Len(t, e.svc.Hub.kick, 1)
}

func TestCancelWhenPollerRecordedItFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addFile(t, "f1", e.alice, 1)
	js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f1"}, Options{})
	require.NoError(t, err)
	e.run.cancelFn = func([]string) error { // CUPS reports state 7 and the poller wins the race
		_, err := e.svc.DB.Exec(`UPDATE jobs SET state='cancelled' WHERE id=?`, js[0].ID)
		return err
	}
	require.NoError(t, e.svc.Cancel(ctx, e.alice, js[0].ID))
}

func TestRefreshFailureOtherThanUnreachableIsNotBadGateway(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 1)
	_, err := e.svc.DB.Exec(`UPDATE printers SET capabilities_json=NULL, capabilities_at=NULL`)
	require.NoError(t, err)
	e.queryErr = errors.New("disk on fire")
	_, err = e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrUnreachable)
	w := serve(t, e, e.alice, "POST", "/api/v1/jobs", fmt.Sprintf(`{"printer_id":%q,"file_ids":["f1"]}`, e.pid))
	require.Equal(t, 500, w.Code)
}

func TestRemovingPrinterKeepsJobHistory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addFile(t, "f1", e.alice, 1)
	js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f1", "f1"}, Options{})
	require.NoError(t, err)
	_, err = e.svc.DB.Exec(`UPDATE jobs SET state='done' WHERE id=?`, js[0].ID)
	require.NoError(t, err)

	require.NoError(t, e.svc.Printers.Remove(ctx, e.pid))

	require.Equal(t, 2, e.jobCount(t), "history survives the printer")
	list, err := e.svc.List(ctx, e.alice, false, 50, 0)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, j := range list {
		require.Nil(t, j.PrinterID)
		require.Equal(t, "", j.PrinterName)
	}

	_, err = e.svc.Reprint(ctx, e.alice, js[0].ID)
	require.ErrorIs(t, err, ErrPrinterGone)
	w := serve(t, e, e.alice, "POST", fmt.Sprintf("/api/v1/jobs/%d/reprint", js[0].ID), "")
	require.Equal(t, 410, w.Code)
	require.Contains(t, w.Body.String(), "printer was removed")

	// An active job of a removed printer is cancelled by Remove (so it can't pin its file);
	// a later Cancel reports it finished and doesn't call CUPS.
	got, err := getJob(ctx, e.svc.DB, js[1].ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", got.State)
	require.Equal(t, "printer was removed", got.Reason)
	before := len(e.run.calls)
	require.ErrorIs(t, e.svc.Cancel(ctx, e.alice, js[1].ID), ErrNotCancellable)
	require.Len(t, e.run.calls, before)
}

// pdftopdf picks page-ranges after putting pages on sheets, so the pages are cut out first.
func TestSubmitRangeWithSeveralPagesPerSheet(t *testing.T) {
	old := testCaps.NumberUp
	testCaps.NumberUp = []int{1, 2}
	t.Cleanup(func() { testCaps.NumberUp = old })
	e := newEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	e.svc.Files.Dir, e.svc.Files.MaxBytes = dir, 1<<20
	src := filepath.Join(t.TempDir(), "three.pdf")
	b, err := os.ReadFile("../files/testdata/three.pdf")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(src, b, 0o600))
	add := func(id, kind, path string) {
		e.addFile(t, id, e.alice, 3)
		_, err := e.svc.DB.Exec(`UPDATE files SET kind=?, print_path=? WHERE id=?`, kind, path, id)
		require.NoError(t, err)
	}
	add("doc", "pdf", src)
	add("pic", "png", "/up/pic")
	add("bad", "pdf", "../files/testdata/truncated.pdf")

	var printed string
	var existed bool
	e.run.onLp = func() {
		call := e.run.calls[len(e.run.calls)-1]
		printed = call[len(call)-1]
		_, err := os.Stat(printed)
		existed = err == nil
	}
	requireNoTemp := func() {
		ents, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, ents)
	}
	submit := func(id string, o Options) Job {
		js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{id}, o)
		require.NoError(t, err)
		return js[0]
	}
	lastArgs := func() []string { return e.run.calls[len(e.run.calls)-1] }
	o := Options{PageRanges: "2-3", NumberUp: 2}

	j := submit("doc", o)
	require.NotEqual(t, src, printed)
	require.Equal(t, dir, filepath.Dir(printed))
	require.True(t, existed, "the copy is there while lp reads it")
	require.Contains(t, lastArgs(), "number-up=2")
	require.NotContains(t, lastArgs(), "page-ranges=2-3")
	requireNoTemp()
	require.Equal(t, "2-3", j.Options.PageRanges)
	var charge int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT pages_charged FROM jobs WHERE id=?`, j.ID).Scan(&charge))
	require.Equal(t, 1, charge)

	submit("doc", Options{PageRanges: "2-3"})
	require.Equal(t, src, printed)
	require.Contains(t, lastArgs(), "page-ranges=2-3")

	submit("pic", Options{PageRanges: "1", NumberUp: 2})
	require.Equal(t, "/up/pic", printed)
	require.Contains(t, lastArgs(), "page-ranges=1")

	e.run.failLp = map[int]bool{e.run.lps + 1: true}
	require.Equal(t, "failed", submit("doc", o).State)
	requireNoTemp()

	before := len(e.run.calls)
	j = submit("bad", o)
	require.Equal(t, "failed", j.State)
	require.Equal(t, "couldn't pick out the pages: PDF is damaged or unreadable", j.Reason)
	require.False(t, slices.ContainsFunc(e.run.calls[before:], func(c []string) bool { return c[0] == "lp" }), "nothing may print")
	requireNoTemp()
}

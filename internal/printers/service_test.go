package printers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/db"
	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/ipp"
)

type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string
	fail  func(args []string) error
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	if f.fail != nil {
		return nil, f.fail(args)
	}
	return nil, nil
}

type fakeBrowser struct{ found []discovery.Found }

func (b fakeBrowser) Browse(context.Context, time.Duration) ([]discovery.Found, error) {
	return b.found, nil
}

func newSvc(t *testing.T) (*Service, *fakeRunner) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	r := &fakeRunner{}
	return &Service{
		DB: d, Cups: &cups.Client{R: r},
		Query: func(_ context.Context, uri string) (ipp.Capabilities, error) {
			return ipp.Capabilities{MakeModel: "Test", UUID: "urn:uuid:ABC-1"}, nil
		},
		Browser:    fakeBrowser{},
		CupsPPDDir: t.TempDir(), PPDCacheDir: filepath.Join(t.TempDir(), "ppd"),
		Now: func() time.Time { return time.Unix(1000, 0) },
	}, r
}

func count(t *testing.T, s *Service, table string) (n int) {
	require.NoError(t, s.DB.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&n))
	return
}

func TestAddCreatesQueueAndRows(t *testing.T) {
	s, r := newSvc(t)
	p, err := s.Add(context.Background(), " Office ", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	require.Regexp(t, `^p_[a-z0-9]{8}$`, p.ID)
	require.Equal(t, "Office", p.Name)
	require.Equal(t, "10.0.0.5", p.Host)
	require.Equal(t, "abc-1", p.UUID)
	require.Equal(t, "Test", p.Capabilities.MakeModel)
	require.Equal(t, []string{"lpadmin", "-p", p.ID, "-E", "-v", "ipp://10.0.0.5/ipp/print", "-m", "everywhere"}, r.calls[0])
	got, err := s.Get(context.Background(), p.ID)
	require.NoError(t, err)
	require.Equal(t, p.Name, got.Name)
	require.Equal(t, 1, count(t, s, "devices"))
	require.Equal(t, 1, count(t, s, "printers"))
}

func TestAddBadName(t *testing.T) {
	s, _ := newSvc(t)
	for _, n := range []string{"", "   ", strings.Repeat("x", 65)} {
		_, err := s.Add(context.Background(), n, "ipp://h/ipp/print")
		require.ErrorIs(t, err, ErrBadName)
	}
}

func TestAddUnreachableCreatesNothing(t *testing.T) {
	s, r := newSvc(t)
	s.Query = func(context.Context, string) (ipp.Capabilities, error) {
		return ipp.Capabilities{}, fmt.Errorf("%w: dial", ipp.ErrUnreachable)
	}
	_, err := s.Add(context.Background(), "A", "ipp://h/ipp/print")
	require.ErrorIs(t, err, ipp.ErrUnreachable)
	require.Empty(t, r.calls)
	require.Equal(t, 0, count(t, s, "devices"))
}

func TestAddDuplicateUUID(t *testing.T) {
	s, _ := newSvc(t)
	_, err := s.Add(context.Background(), "A", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	_, err = s.Add(context.Background(), "B", "ipps://other/ipp/print") // same UUID, different URI
	require.ErrorIs(t, err, ErrDuplicate)
	require.Equal(t, 1, count(t, s, "printers"))
}

func TestAddDuplicateURIWithoutUUID(t *testing.T) {
	s, _ := newSvc(t)
	s.Query = func(context.Context, string) (ipp.Capabilities, error) { return ipp.Capabilities{}, nil }
	_, err := s.Add(context.Background(), "A", "ipp://h/ipp/print")
	require.NoError(t, err)
	_, err = s.Add(context.Background(), "B", "ipp://h/ipp/print")
	require.ErrorIs(t, err, ErrDuplicate)
}

func TestAddRollsBackQueueOnDBError(t *testing.T) {
	s, r := newSvc(t)
	_, err := s.DB.Exec("CREATE TRIGGER boom BEFORE INSERT ON printers BEGIN SELECT RAISE(ABORT, 'boom'); END")
	require.NoError(t, err)
	_, err = s.Add(context.Background(), "A", "ipp://h/ipp/print")
	require.Error(t, err)
	last := r.calls[len(r.calls)-1]
	require.Equal(t, "-x", last[1]) // RemoveQueue
	require.Equal(t, 0, count(t, s, "devices"))
}

func TestRenameRemove(t *testing.T) {
	s, r := newSvc(t)
	ctx := context.Background()
	p, _ := s.Add(ctx, "A", "ipp://h/ipp/print")
	require.NoError(t, s.Rename(ctx, p.ID, " B "))
	got, _ := s.Get(ctx, p.ID)
	require.Equal(t, "B", got.Name)
	require.ErrorIs(t, s.Rename(ctx, p.ID, ""), ErrBadName)
	require.ErrorIs(t, s.Rename(ctx, "p_zzzzzzzz", "x"), ErrNotFound)
	require.NoError(t, s.Remove(ctx, p.ID))
	require.Equal(t, []string{"lpadmin", "-x", p.ID}, r.calls[len(r.calls)-1])
	require.Equal(t, 0, count(t, s, "devices"))
	require.ErrorIs(t, s.Remove(ctx, p.ID), ErrNotFound)
}

func TestRefreshCapabilities(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	p, _ := s.Add(ctx, "A", "ipp://h/ipp/print")
	s.Query = func(context.Context, string) (ipp.Capabilities, error) {
		return ipp.Capabilities{MakeModel: "New"}, nil
	}
	c, err := s.RefreshCapabilities(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "New", c.MakeModel)
	got, _ := s.Get(ctx, p.ID)
	require.Equal(t, "New", got.Capabilities.MakeModel)
	s.Query = func(context.Context, string) (ipp.Capabilities, error) {
		return ipp.Capabilities{}, ipp.ErrUnreachable
	}
	_, err = s.RefreshCapabilities(ctx, p.ID)
	require.ErrorIs(t, err, ipp.ErrUnreachable)
}

func TestReconcileContinuesPastFailure(t *testing.T) {
	s, r := newSvc(t)
	ctx := context.Background()
	s.Query = func(_ context.Context, uri string) (ipp.Capabilities, error) {
		return ipp.Capabilities{UUID: uri}, nil
	}
	a, _ := s.Add(ctx, "A", "ipp://a/ipp/print")
	b, _ := s.Add(ctx, "B", "ipp://b/ipp/print")
	r.calls = nil
	r.fail = func(args []string) error {
		if args[1] == a.ID {
			return errors.New("boom")
		}
		return nil
	}
	require.NoError(t, s.Reconcile(ctx))
	require.Len(t, r.calls, 2)
	require.Equal(t, b.ID, r.calls[1][2])
}

func TestDiscoverMarksAdded(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	p, _ := s.Add(ctx, "A", "ipp://10.0.0.5/ipp/print")
	s.Browser = fakeBrowser{found: []discovery.Found{
		{Name: "Mine", Host: "10.0.0.5", UUID: "ABC-1", URI: "ipp://10.0.0.5/ipp/print"},
		{Name: "Other", Host: "10.0.0.9", UUID: "zzz", URI: "ipp://10.0.0.9/ipp/print"},
	}}
	got, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "", got[1].AddedAs) // sorted by name: Mine, Other
	require.Equal(t, p.ID, got[0].AddedAs)
}

func TestDiscoverFollowsAddressChange(t *testing.T) {
	s, r := newSvc(t)
	ctx := context.Background()
	p, _ := s.Add(ctx, "A", "ipp://10.0.0.5/ipp/print")
	s.Browser = fakeBrowser{found: []discovery.Found{
		{Name: "A", Host: "10.0.0.77", UUID: "urn:uuid:abc-1", URI: "ipp://10.0.0.77/ipp/print"},
	}}
	got, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Equal(t, p.ID, got[0].AddedAs)
	require.Equal(t, []string{"lpadmin", "-p", p.ID, "-E", "-v", "ipp://10.0.0.77/ipp/print", "-m", "everywhere"}, r.calls[len(r.calls)-1])
	pp, _ := s.Get(ctx, p.ID)
	require.Equal(t, "ipp://10.0.0.77/ipp/print", pp.URI)
	require.Equal(t, "10.0.0.77", pp.Host)
	require.Equal(t, 1, count(t, s, "printers"))
}

func TestDiscoverKeepsOldURIWhenAddQueueFails(t *testing.T) {
	s, r := newSvc(t)
	ctx := context.Background()
	p, _ := s.Add(ctx, "A", "ipp://10.0.0.5/ipp/print")
	r.fail = func([]string) error { return errors.New("boom") }
	s.Browser = fakeBrowser{found: []discovery.Found{{Name: "A", Host: "10.0.0.77", UUID: "abc-1", URI: "ipp://10.0.0.77/ipp/print"}}}
	_, err := s.Discover(ctx)
	require.NoError(t, err)
	pp, _ := s.Get(ctx, p.ID)
	require.Equal(t, "ipp://10.0.0.5/ipp/print", pp.URI)
}

func TestURIsCompareNormalised(t *testing.T) {
	ctx := context.Background()
	// With a UUID: discovery's URI has a port and ipps; the probe-style one has neither. No follow.
	s, r := newSvc(t)
	p, _ := s.Add(ctx, "A", "ipp://Printer.local/ipp/print")
	n := len(r.calls)
	s.Browser = fakeBrowser{found: []discovery.Found{{Name: "A", UUID: "abc-1", URI: "ipps://printer.local:631/ipp/print", Secure: true}}}
	got, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Equal(t, p.ID, got[0].AddedAs)
	require.Len(t, r.calls, n)
	pp, _ := s.Get(ctx, p.ID)
	require.Equal(t, "ipp://Printer.local/ipp/print", pp.URI)

	// Without a UUID: matched by URI, and re-adding the discovered URI is a duplicate.
	s, _ = newSvc(t)
	s.Query = func(context.Context, string) (ipp.Capabilities, error) { return ipp.Capabilities{}, nil }
	p, _ = s.Add(ctx, "A", "ipps://10.0.0.5/ipp/print")
	s.Browser = fakeBrowser{found: []discovery.Found{{Name: "A", URI: "ipps://10.0.0.5:631/ipp/print"}}}
	got, _ = s.Discover(ctx)
	require.Equal(t, p.ID, got[0].AddedAs)
	_, err = s.Add(ctx, "B", "ipps://10.0.0.5:631/ipp/print")
	require.ErrorIs(t, err, ErrDuplicate)
}

func TestAddBadURI(t *testing.T) {
	s, r := newSvc(t)
	for _, u := range []string{"", "not a uri", "http://h/ipp/print", "ipp:///ipp/print", "ftp://h/x"} {
		_, err := s.Add(context.Background(), "A", u)
		require.ErrorIs(t, err, ErrBadURI, u)
	}
	require.Empty(t, r.calls)
}

func TestReconcilePPDChoice(t *testing.T) {
	s, r := newSvc(t)
	ctx := context.Background()
	s.Query = func(_ context.Context, uri string) (ipp.Capabilities, error) {
		return ipp.Capabilities{UUID: uri}, nil
	}
	// cupsd wrote a PPD for the first printer only; it is cached on Add.
	a, _ := s.Add(ctx, "A", "ipp://a/ipp/print")
	require.NoError(t, os.WriteFile(filepath.Join(s.CupsPPDDir, "px.ppd"), []byte("ppd"), 0o644))
	b, _ := s.Add(ctx, "B", "ipp://b/ipp/print")
	c, _ := s.Add(ctx, "C", "ipp://c/ipp/print")
	require.NoError(t, os.MkdirAll(s.PPDCacheDir, 0o755))
	require.NoError(t, os.WriteFile(s.ppdCache(b.ID), []byte("ppd"), 0o644))
	_, err := s.DB.Exec(`UPDATE printers SET ppd_path = '/vendor.ppd' WHERE device_id = ?`, c.ID)
	require.NoError(t, err)

	r.calls = nil
	require.NoError(t, s.Reconcile(ctx))
	byID := map[string][]string{}
	for _, call := range r.calls {
		byID[call[2]] = call
	}
	require.Equal(t, []string{"-m", "everywhere"}, byID[a.ID][len(byID[a.ID])-2:])
	require.Equal(t, []string{"-P", s.ppdCache(b.ID)}, byID[b.ID][len(byID[b.ID])-2:])
	require.Equal(t, []string{"-P", "/vendor.ppd"}, byID[c.ID][len(byID[c.ID])-2:])
}

func TestAddCachesPPDAndRemoveDeletesIt(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	// Pre-seed the file cupsd would write; the id is random, so hook the runner.
	r := s.Cups.R.(*fakeRunner)
	r.fail = func(args []string) error {
		if args[0] == "-p" {
			os.WriteFile(filepath.Join(s.CupsPPDDir, args[1]+".ppd"), []byte("ppd"), 0o644)
		}
		return nil
	}
	p, err := s.Add(ctx, "A", "ipp://h/ipp/print")
	require.NoError(t, err)
	require.FileExists(t, s.ppdCache(p.ID))
	require.NoError(t, s.Remove(ctx, p.ID))
	require.NoFileExists(t, s.ppdCache(p.ID))
}

const goodPPD = "*PPD-Adobe: \"4.3\"\n*ModelName: \"Old Laser\"\n"

func addOne(t *testing.T, s *Service) Printer {
	t.Helper()
	p, err := s.Add(context.Background(), "A", "ipp://a/ipp/print")
	require.NoError(t, err)
	return p
}

func TestSetPPD(t *testing.T) {
	s, r := newSvc(t)
	p := addOne(t, s)
	r.calls = nil
	require.NoError(t, s.SetPPD(context.Background(), p.ID, strings.NewReader(goodPPD)))
	final := filepath.Join(s.PPDCacheDir, p.ID+".ppd")
	b, err := os.ReadFile(final)
	require.NoError(t, err)
	require.Equal(t, goodPPD, string(b))
	require.Len(t, r.calls, 1)
	require.Equal(t, "lpadmin", r.calls[0][0])
	require.Contains(t, r.calls[0], "-P")
	got, _ := s.Get(context.Background(), p.ID)
	require.Equal(t, final, got.PPDPath)
	require.Equal(t, "ppd", got.Driver)
	_, err = os.Stat(final + ".new")
	require.True(t, os.IsNotExist(err))
}

func TestSetPPDRejectsNonPPD(t *testing.T) {
	s, r := newSvc(t)
	p := addOne(t, s)
	r.calls = nil
	for _, body := range []string{"%PDF-1.4 not a driver", "*PPD-Adobe: \"4.3\"\n" + strings.Repeat("x", 4<<20)} {
		require.ErrorIs(t, s.SetPPD(context.Background(), p.ID, strings.NewReader(body)), ErrBadPPD)
	}
	require.Empty(t, r.calls)
	_, err := os.Stat(filepath.Join(s.PPDCacheDir, p.ID+".ppd"))
	require.True(t, os.IsNotExist(err))
	require.ErrorIs(t, s.SetPPD(context.Background(), "p_zzzzzzzz", strings.NewReader(goodPPD)), ErrNotFound)
}

func TestSetPPDLpadminFailsKeepsOld(t *testing.T) {
	s, r := newSvc(t)
	p := addOne(t, s)
	require.NoError(t, s.SetPPD(context.Background(), p.ID, strings.NewReader(goodPPD)))
	r.fail = func([]string) error { return errors.New("lpadmin: exit status 1: Unable to copy PPD file") }
	err := s.SetPPD(context.Background(), p.ID, strings.NewReader("*PPD-Adobe: \"4.3\"\n*ModelName: \"New\"\n"))
	require.ErrorIs(t, err, ErrPPDRejected)
	require.Contains(t, err.Error(), "Unable to copy PPD file")
	final := filepath.Join(s.PPDCacheDir, p.ID+".ppd")
	b, _ := os.ReadFile(final)
	require.Equal(t, goodPPD, string(b))
	got, _ := s.Get(context.Background(), p.ID)
	require.Equal(t, final, got.PPDPath)
	_, err = os.Stat(final + ".new")
	require.True(t, os.IsNotExist(err))
}

func TestClearPPD(t *testing.T) {
	s, r := newSvc(t)
	p := addOne(t, s)
	require.NoError(t, s.SetPPD(context.Background(), p.ID, strings.NewReader(goodPPD)))
	r.calls = nil
	require.NoError(t, s.ClearPPD(context.Background(), p.ID))
	require.Equal(t, []string{"-m", "everywhere"}, r.calls[0][len(r.calls[0])-2:])
	got, _ := s.Get(context.Background(), p.ID)
	require.Equal(t, "", got.PPDPath)
	require.Equal(t, "everywhere", got.Driver)
	_, err := os.Stat(filepath.Join(s.PPDCacheDir, p.ID+".ppd"))
	require.True(t, os.IsNotExist(err))

	// with a cached driverless PPD, the queue is rebuilt from it (works while the printer is off)
	require.NoError(t, os.WriteFile(s.ppdCache(p.ID), []byte("ppd"), 0o644))
	r.calls = nil
	require.NoError(t, s.ClearPPD(context.Background(), p.ID))
	require.Equal(t, []string{"-P", s.ppdCache(p.ID)}, r.calls[0][len(r.calls[0])-2:])
}

func TestRemoveDeletesVendorPPD(t *testing.T) {
	s, _ := newSvc(t)
	p := addOne(t, s)
	require.NoError(t, s.SetPPD(context.Background(), p.ID, strings.NewReader(goodPPD)))
	require.NoError(t, s.Remove(context.Background(), p.ID))
	_, err := os.Stat(filepath.Join(s.PPDCacheDir, p.ID+".ppd"))
	require.True(t, os.IsNotExist(err))
}

// An older IPP printer that can't print driverless: the admin is told to bring its PPD, and nothing is left behind.
func TestAddDriverlessFailureAsksForDriver(t *testing.T) {
	s, r := newSvc(t)
	r.fail = func(a []string) error { return errors.New("lpadmin: Unable to create PPD file") }
	_, err := s.Add(context.Background(), "Old", "ipp://old/ipp/print")
	require.ErrorIs(t, err, ErrNeedsDriver)
	require.Equal(t, 0, count(t, s, "printers"))
}

func TestAddWithPPD(t *testing.T) {
	s, r := newSvc(t)
	p, err := s.AddWithPPD(context.Background(), "Old", "ipp://old/ipp/print", strings.NewReader(goodPPD))
	require.NoError(t, err)
	final := filepath.Join(s.PPDCacheDir, p.ID+".ppd")
	require.Equal(t, "ppd", p.Driver)
	require.Equal(t, final, p.PPDPath)
	require.Len(t, r.calls, 1)
	require.Contains(t, r.calls[0], final)
	_, err = os.Stat(s.ppdCache(p.ID))
	require.True(t, os.IsNotExist(err), "a vendor PPD is never cached as the driverless one")
}

func TestAddWithPPDRejected(t *testing.T) {
	s, r := newSvc(t)
	_, err := s.AddWithPPD(context.Background(), "Old", "ipp://old/ipp/print", strings.NewReader("hello"))
	require.ErrorIs(t, err, ErrBadPPD)
	require.Empty(t, r.calls)
	r.fail = func([]string) error { return errors.New("bad PPD") }
	_, err = s.AddWithPPD(context.Background(), "Old", "ipp://old/ipp/print", strings.NewReader(goodPPD))
	require.ErrorIs(t, err, ErrPPDRejected)
	require.Equal(t, 0, count(t, s, "printers"))
	left, _ := os.ReadDir(s.PPDCacheDir)
	require.Empty(t, left)
}

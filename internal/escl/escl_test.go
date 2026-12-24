package escl

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/escl/escltest"
)

var client = &Client{Retry: time.Millisecond}

func glass() Settings {
	return Settings{Source: "glass", Color: "color", Resolution: 300, Size: "a4"}
}
func feeder() Settings {
	return Settings{Source: "feeder", Color: "color", Resolution: 300, Size: "a4"}
}

// scan runs a job and returns the pages it delivered.
func scan(f *escltest.Fake, s Settings) (pages [][]byte, err error) {
	err = client.Scan(context.Background(), f.URL, s, func(r io.Reader) error {
		b, err := io.ReadAll(r)
		pages = append(pages, b)
		return err
	})
	return pages, err
}

func sizes(s Source) (ids []string) {
	for _, z := range s.Sizes {
		ids = append(ids, z.ID)
	}
	return ids
}

func TestCapabilities(t *testing.T) {
	c, err := client.Capabilities(context.Background(), escltest.New(t).URL)
	require.NoError(t, err)
	require.Equal(t, "Acme Scan 9", c.MakeModel)
	require.Equal(t, "urn:uuid:SCAN-1", c.UUID)
	require.Len(t, c.Sources, 3)
	g, a, d := c.Sources[0], c.Sources[1], c.Sources[2]
	require.Equal(t, []string{"glass", "feeder", "feeder-duplex"}, []string{g.ID, a.ID, d.ID})
	require.Equal(t, []int{100, 300}, g.Resolutions)
	require.Equal(t, []int{75, 100, 150, 200, 300, 400, 600}, a.Resolutions)
	require.Equal(t, []string{"a4", "letter", "a5", "max"}, sizes(g))
	require.Equal(t, []string{"a4", "letter", "legal", "a5", "max"}, sizes(a))
	require.Equal(t, []string{"color", "gray", "bw"}, g.Colors)

	require.NoError(t, c.Check(glass()))
	for _, bad := range []Settings{
		{Source: "tray", Color: "color", Resolution: 300, Size: "a4"},
		{Source: "glass", Color: "cmyk", Resolution: 300, Size: "a4"},
		{Source: "glass", Color: "color", Resolution: 1200, Size: "a4"},
		{Source: "glass", Color: "color", Resolution: 300, Size: "legal"},
	} {
		require.ErrorIs(t, c.Check(bad), ErrUnsupported)
	}
}

func TestScanFeeder(t *testing.T) {
	f := escltest.New(t)
	f.Pages = [][]byte{[]byte("one"), []byte("two")}
	s := feeder()
	s.Source = "feeder-duplex"
	pages, err := scan(f, s)
	require.NoError(t, err)
	require.Equal(t, f.Pages, pages)
	require.Equal(t, 1, f.Deleted)
	for _, want := range []string{"<pwg:InputSource>Feeder</pwg:InputSource>", "<scan:Duplex>true</scan:Duplex>",
		"<pwg:DocumentFormat>image/jpeg</pwg:DocumentFormat>", "<pwg:ContentRegionUnits>escl:ThreeHundredthsOfInches</pwg:ContentRegionUnits>",
		"<pwg:Width>2480</pwg:Width>", "<pwg:Height>3508</pwg:Height>", "<scan:ColorMode>RGB24</scan:ColorMode>", "<scan:XResolution>300</scan:XResolution>"} {
		require.Contains(t, f.Settings[0], want)
	}
}

func TestScanGlassStopsAfterOne(t *testing.T) {
	f := escltest.New(t)
	f.Pages = [][]byte{[]byte("one"), []byte("two")}
	pages, err := scan(f, glass())
	require.NoError(t, err)
	require.Len(t, pages, 1)
	require.Equal(t, 1, f.Asked)
	require.Contains(t, f.Settings[0], "<pwg:InputSource>Platen</pwg:InputSource>")
	require.NotContains(t, f.Settings[0], "Duplex")
}

func TestBlackAndWhiteScansGrey(t *testing.T) {
	f := escltest.New(t)
	f.Pages = [][]byte{[]byte("one")}
	s := glass()
	s.Color = "bw"
	_, err := scan(f, s)
	require.NoError(t, err)
	require.Contains(t, f.Settings[0], "<scan:ColorMode>Grayscale8</scan:ColorMode>")
}

func TestScanWaitsWhileNotReady(t *testing.T) {
	f := escltest.New(t)
	f.Pages, f.Unready = [][]byte{[]byte("one")}, 2
	pages, err := scan(f, glass())
	require.NoError(t, err)
	require.Len(t, pages, 1)
	require.Equal(t, 3, f.Asked)
}

func TestErrors(t *testing.T) {
	one := [][]byte{[]byte("one")}
	for name, c := range map[string]struct {
		set   func(*escltest.Fake)
		s     Settings
		want  error
		pages int
		jobs  int
	}{
		"refused":         {func(f *escltest.Fake) { f.Busy = true }, glass(), ErrBusy, 0, 0},
		"in use":          {func(f *escltest.Fake) { f.State = "Processing" }, glass(), ErrBusy, 0, 0},
		"feeder empty":    {func(f *escltest.Fake) { f.AdfState = "ScannerAdfEmpty" }, feeder(), ErrFeederEmpty, 0, 0},
		"glass, no paper": {func(f *escltest.Fake) { f.AdfState = "ScannerAdfEmpty" }, glass(), nil, 1, 1},
		"nothing came":    {func(f *escltest.Fake) { f.Pages = nil }, feeder(), ErrFeederEmpty, 0, 1},
		"jam":             {func(f *escltest.Fake) { f.FailAfter, f.FailState = 1, "ScannerAdfJam" }, feeder(), ErrJam, 1, 1},
		"jam, then 404":   {func(f *escltest.Fake) { f.FailAfter, f.FailState, f.FailCode = 1, "ScannerAdfJam", 404 }, feeder(), ErrJam, 1, 1},
		"glass fails":     {func(f *escltest.Fake) { f.AdfState, f.Location = "ScannerAdfEmpty", "/eSCL/broken" }, glass(), ErrStopped, 0, 1},
		"cover open":      {func(f *escltest.Fake) { f.AdfState = "ScannerAdfHatchOpen" }, feeder(), ErrCoverOpen, 0, 0},
		"ends oddly":      {func(f *escltest.Fake) { f.FailAfter, f.FailState = 1, "ScannerAdfEmpty" }, feeder(), nil, 1, 1},
		"unknown":         {func(f *escltest.Fake) { f.FailAfter = 1 }, feeder(), ErrStopped, 1, 1},
		"off":             {func(f *escltest.Fake) { f.Close() }, glass(), ErrUnreachable, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := escltest.New(t)
			f.Pages = one
			c.set(f)
			pages, err := scan(f, c.s)
			if c.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, c.want)
			}
			require.Len(t, pages, c.pages)
			require.Len(t, f.Settings, c.jobs)
		})
	}
}

func TestJobStaysOnScanner(t *testing.T) {
	for _, loc := range []string{"http://evil.test/eSCL/ScanJobs/9", "/eSCL/ScanJobs/9"} {
		f := escltest.New(t)
		f.Pages, f.Location = [][]byte{[]byte("one")}, loc
		pages, err := scan(f, glass())
		require.NoError(t, err)
		require.Len(t, pages, 1)
	}
}

func TestRedirectStaysOnScanner(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(strings.Replace(other.URL, "127.0.0.1", "localhost", 1), http.StatusFound))
	defer srv.Close()
	_, err := client.Capabilities(context.Background(), srv.URL+"/eSCL")
	require.ErrorIs(t, err, ErrUnreachable)
	require.False(t, hit)
}

// "Redirect to HTTPS" is a setting on many office printers.
func TestScanThroughRedirect(t *testing.T) {
	ctx := context.Background()
	f := escltest.New(t)
	f.Pages = [][]byte{[]byte("one")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.TrimSuffix(f.URL, "/eSCL")+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	uri, _, err := client.Probe(ctx, srv.URL+"/eSCL")
	require.NoError(t, err)
	require.Equal(t, f.URL, uri)
	n := 0
	require.NoError(t, client.Scan(ctx, srv.URL+"/eSCL", glass(), func(io.Reader) error { n++; return nil }))
	require.Equal(t, 1, n)
}

func TestCancelDeletesJob(t *testing.T) {
	f := escltest.New(t)
	f.Pages, f.Block = [][]byte{[]byte("one")}, make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- client.Scan(ctx, f.URL, glass(), func(io.Reader) error { return nil }) }()
	require.Eventually(t, func() bool { f.Lock(); defer f.Unlock(); return f.Asked == 1 }, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	f.Lock()
	defer f.Unlock()
	require.Equal(t, 1, f.Deleted)
}

func TestProbe(t *testing.T) {
	ctx := context.Background()
	f := escltest.New(t)
	uri, caps, err := client.Probe(ctx, f.URL)
	require.NoError(t, err)
	require.Equal(t, f.URL, uri)
	require.Equal(t, "Acme Scan 9", caps.MakeModel)
	_, _, err = client.Probe(ctx, "ftp://x")
	require.ErrorIs(t, err, ErrBadURI)
	f.Close()
	_, _, err = client.Probe(ctx, f.URL)
	require.ErrorIs(t, err, ErrUnreachable)
}

package printers

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/ipp"
)

const (
	printURI = "ipp://10.0.0.5/ipp/print"
	scanURI  = "http://10.0.0.5:80/eSCL"
)

// fakeScan knows the scanners in uris; Probe answers with the first one on the host asked for.
type fakeScan struct {
	uris   map[string]string // base address -> UUID
	probed []string
}

func (f *fakeScan) Capabilities(_ context.Context, uri string) (escl.Capabilities, error) {
	u, ok := f.uris[uri]
	if !ok {
		return escl.Capabilities{}, escl.ErrUnreachable
	}
	return escl.Capabilities{MakeModel: "Acme", UUID: u}, nil
}

func (f *fakeScan) Probe(ctx context.Context, host string) (string, escl.Capabilities, error) {
	f.probed = append(f.probed, host)
	for uri := range f.uris {
		if uri == host || hostOf(uri) == host {
			c, err := f.Capabilities(ctx, uri)
			return uri, c, err
		}
	}
	return "", escl.Capabilities{}, escl.ErrUnreachable
}

func newScanSvc(t *testing.T) (*Service, *fakeRunner) {
	s, r := newSvc(t)
	s.Scan = &fakeScan{uris: map[string]string{scanURI: "urn:uuid:ABC-1"}}
	return s, r
}

func hear(s *Service, found ...discovery.Found) { s.Browser = fakeBrowser{found: found} }

var (
	heardPrinter = discovery.Found{Name: "MFP", Host: "10.0.0.5", Port: 631, UUID: "ABC-1", URI: printURI}
	heardScanner = discovery.Found{Name: "MFP", Host: "10.0.0.5", Port: 80, UUID: "ABC-1", ScanURI: scanURI}
)

func TestAddScannerOnly(t *testing.T) {
	s, r := newScanSvc(t)
	ctx := context.Background()
	sc, err := s.AddScanner(ctx, " Desk ", scanURI)
	require.NoError(t, err)
	require.Equal(t, Scanner{ID: sc.ID, Name: "Desk", Host: "10.0.0.5", URI: scanURI}, sc)
	all, err := s.Scanners(ctx)
	require.NoError(t, err)
	require.Equal(t, []Scanner{sc}, all)
	ps, _ := s.List(ctx)
	require.Empty(t, ps)

	require.NoError(t, s.Rename(ctx, sc.ID, "Hall"))
	sc, _ = s.Scanner(ctx, sc.ID)
	require.Equal(t, "Hall", sc.Name)
	require.NoError(t, s.Remove(ctx, sc.ID))
	require.Empty(t, r.calls)
	require.Equal(t, 0, count(t, s, "devices"))
	require.ErrorIs(t, s.Remove(ctx, sc.ID), ErrNotFound)
	_, err = s.Scanner(ctx, sc.ID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = s.AddScanner(ctx, "", scanURI)
	require.ErrorIs(t, err, ErrBadName)
	_, err = s.AddScanner(ctx, "X", "ftp://10.0.0.5/eSCL")
	require.ErrorIs(t, err, escl.ErrBadURI)
	_, err = s.AddScanner(ctx, "X", "http://10.0.0.9/eSCL")
	require.ErrorIs(t, err, escl.ErrUnreachable)
}

func TestDiscoverLinksExistingPrinter(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", printURI)
	require.NoError(t, err)
	hear(s, heardPrinter, heardScanner)
	d, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Len(t, d, 1)
	require.Equal(t, p.ID, d[0].AddedAs)
	require.Equal(t, scanURI, d[0].ScanURI)
	sc, err := s.Scanner(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, Scanner{ID: p.ID, Name: "Office", Host: "10.0.0.5", URI: scanURI}, sc)
}

func TestDiscoverScanOnlyRecordOfPrinter(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", printURI)
	require.NoError(t, err)
	hear(s, heardScanner) // the printer's own announcement was missed
	d, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Len(t, d, 1)
	require.Equal(t, p.ID, d[0].AddedAs)
	_, err = s.Scanner(ctx, p.ID)
	require.NoError(t, err)
}

func TestDiscoverUnknownScanner(t *testing.T) {
	s, _ := newScanSvc(t)
	hear(s, heardScanner)
	d, err := s.Discover(context.Background())
	require.NoError(t, err)
	require.Len(t, d, 1)
	require.Empty(t, d[0].AddedAs)
	require.Empty(t, d[0].URI)
	require.Equal(t, 0, count(t, s, "scanners"))
}

func TestDiscoverFollowsScannerAddress(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	sc, err := s.AddScanner(ctx, "Desk", scanURI)
	require.NoError(t, err)
	moved := heardScanner
	moved.Host, moved.ScanURI = "10.0.0.7", "http://10.0.0.7:80/eSCL"
	hear(s, moved)
	d, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Equal(t, sc.ID, d[0].AddedAs)
	sc, _ = s.Scanner(ctx, sc.ID)
	require.Equal(t, "http://10.0.0.7:80/eSCL", sc.URI)
	require.Equal(t, "10.0.0.7", sc.Host)
}

func TestAddPrinterToScannerDevice(t *testing.T) {
	s, r := newScanSvc(t)
	ctx := context.Background()
	sc, err := s.AddScanner(ctx, "Desk", scanURI)
	require.NoError(t, err)
	hear(s, heardPrinter, heardScanner)
	d, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Len(t, d, 1)
	require.Empty(t, d[0].AddedAs) // the printer half can still be added

	r.fail = func([]string) error { return errors.New("no") }
	_, err = s.Add(ctx, "Office", printURI)
	require.ErrorIs(t, err, ErrNeedsDriver)
	_, err = s.Scanner(ctx, sc.ID)
	require.NoError(t, err)

	r.fail = nil
	p, err := s.Add(ctx, "Office", printURI)
	require.NoError(t, err)
	require.Equal(t, sc.ID, p.ID)
	require.Equal(t, "Office", p.Name)
	require.Equal(t, 1, count(t, s, "devices"))
	sc, _ = s.Scanner(ctx, sc.ID)
	require.Equal(t, "Office", sc.Name)
}

func TestAddScannerOnPrinter(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", printURI)
	require.NoError(t, err)
	sc, err := s.AddScanner(ctx, "Other name", scanURI)
	require.NoError(t, err)
	require.Equal(t, p.ID, sc.ID)
	require.Equal(t, "Office", sc.Name)
	_, err = s.AddScanner(ctx, "Again", scanURI)
	require.ErrorIs(t, err, ErrDuplicate)
}

func TestRemoveMultifunction(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", printURI)
	require.NoError(t, err)
	require.NoError(t, s.LinkScanner(ctx, p.ID, scanURI))
	require.NoError(t, s.Remove(ctx, p.ID))
	require.Equal(t, 0, count(t, s, "scanners"))
	require.Equal(t, 0, count(t, s, "devices"))
}

func TestLinkScannerProbesOnlyASingleDevice(t *testing.T) {
	s, _ := newScanSvc(t)
	ctx := context.Background()
	n := 0
	s.Query = func(context.Context, string) (ipp.Capabilities, error) {
		n++
		return ipp.Capabilities{UUID: string(rune('a' + n))}, nil
	}
	a, err := s.Add(ctx, "A", "ipp://10.0.0.5/printers/a")
	require.NoError(t, err)
	require.NoError(t, s.LinkScanner(ctx, a.ID, ""))
	b, err := s.Add(ctx, "B", "ipp://10.0.0.5/printers/b") // a print server: whose scanner is it?
	require.NoError(t, err)
	require.NoError(t, s.LinkScanner(ctx, b.ID, ""))
	all, _ := s.Scanners(ctx)
	require.Len(t, all, 1)
	require.Equal(t, a.ID, all[0].ID)
}

func TestScannerRoutes(t *testing.T) {
	s, h, admin, user := newAPI(t)
	s.Scan = &fakeScan{uris: map[string]string{scanURI: "urn:uuid:ABC-1"}}

	// a printer's own scanner comes along when it is added
	w := call(h, admin, "POST", "/api/v1/printers", `{"name":"Office","uri":"`+printURI+`"}`)
	require.Equal(t, 201, w.Code)
	w = call(h, user, "GET", "/api/v1/scanners", "")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"name":"Office"`)
	// one without a scanner is added all the same
	s.Query = func(context.Context, string) (ipp.Capabilities, error) { return ipp.Capabilities{UUID: "two"}, nil }
	w = call(h, admin, "POST", "/api/v1/printers", `{"name":"Plain","uri":"ipp://10.0.0.6/ipp/print"}`)
	require.Equal(t, 201, w.Code)

	for _, c := range [][3]string{
		{"POST", "/api/v1/scanners/probe", `{"host":"10.0.0.8"}`},
		{"POST", "/api/v1/scanners", `{"name":"Desk","uri":"http://10.0.0.8/eSCL"}`},
		{"PATCH", "/api/v1/scanners/p_aaaaaaaa", `{"name":"B"}`},
		{"DELETE", "/api/v1/scanners/p_aaaaaaaa", ``},
	} {
		require.Equal(t, http.StatusForbidden, call(h, user, c[0], c[1], c[2]).Code, c)
	}
	require.Equal(t, 502, call(h, admin, "POST", "/api/v1/scanners/probe", `{"host":"10.0.0.8"}`).Code)
	require.Equal(t, 400, call(h, admin, "POST", "/api/v1/scanners/probe", `{}`).Code)
	s.Scan.(*fakeScan).uris["http://10.0.0.8/eSCL"] = "third"
	w = call(h, admin, "POST", "/api/v1/scanners/probe", `{"host":"10.0.0.8"}`)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"uri":"http://10.0.0.8/eSCL"`)
	require.Equal(t, 201, call(h, admin, "POST", "/api/v1/scanners", `{"name":"Desk","uri":"http://10.0.0.8/eSCL"}`).Code)

	all, _ := s.Scanners(context.Background())
	require.Len(t, all, 2)
	desk := all[0]
	require.Equal(t, "Desk", desk.Name)
	require.Equal(t, 200, call(h, user, "GET", "/api/v1/scanners/"+desk.ID+"/capabilities", "").Code)
	delete(s.Scan.(*fakeScan).uris, "http://10.0.0.8/eSCL")
	require.Equal(t, 502, call(h, user, "GET", "/api/v1/scanners/"+desk.ID+"/capabilities", "").Code)
	require.Equal(t, 404, call(h, user, "GET", "/api/v1/scanners/p_zzzzzzzz/capabilities", "").Code)
	require.Equal(t, 204, call(h, admin, "PATCH", "/api/v1/scanners/"+desk.ID, `{"name":"Hall"}`).Code)
	require.Equal(t, 204, call(h, admin, "DELETE", "/api/v1/scanners/"+desk.ID, "").Code)
}

func TestAddPrinterWithScanURI(t *testing.T) {
	s, h, admin, _ := newAPI(t)
	f := &fakeScan{uris: map[string]string{}}
	s.Scan = f
	w := call(h, admin, "POST", "/api/v1/printers", `{"name":"Office","uri":"`+printURI+`","scan_uri":"http://10.0.0.5:9095/eSCL"}`)
	require.Equal(t, 201, w.Code)
	all, _ := s.Scanners(context.Background())
	require.Len(t, all, 1)
	require.Equal(t, "http://10.0.0.5:9095/eSCL", all[0].URI)
	require.Empty(t, f.probed)
}

// Its scanner didn't answer, or didn't exist for the app yet, when the printer was added.
func TestAddingAgainLinksTheScanner(t *testing.T) {
	s, h, admin, _ := newAPI(t)
	s.Scan = &fakeScan{uris: map[string]string{}}
	body := `{"name":"Again","uri":"` + printURI + `"}`
	require.Equal(t, 201, call(h, admin, "POST", "/api/v1/printers", `{"name":"Office","uri":"`+printURI+`"}`).Code)
	require.Equal(t, 409, call(h, admin, "POST", "/api/v1/printers", body).Code) // still no scanner

	s.Scan.(*fakeScan).uris[scanURI] = "urn:uuid:ABC-1"
	w := call(h, admin, "POST", "/api/v1/printers", body)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"name":"Office"`)
	all, err := s.Scanners(context.Background())
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, scanURI, all[0].URI)
	require.Equal(t, 409, call(h, admin, "POST", "/api/v1/printers", body).Code) // nothing left to add
}

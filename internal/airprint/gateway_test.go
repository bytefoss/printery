package airprint

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	shared   = "p_ab12cd34"
	unshared = "p_zz99zz99"
)

type fakeJobs struct {
	recorded []string
	printers map[int]string
	err      error
}

func (f *fakeJobs) RecordNetwork(_ context.Context, printerID string, cupsID int, title string) error {
	f.recorded = append(f.recorded, printerID+" "+title)
	if f.printers == nil {
		f.printers = map[int]string{}
	}
	f.printers[cupsID] = printerID
	return f.err
}
func (f *fakeJobs) NetworkJobPrinter(_ context.Context, id int) (string, bool, error) {
	p, ok := f.printers[id]
	return p, ok, nil
}

type seen struct {
	path, host string
	header     http.Header
	body       []byte
}
type fakeCups struct {
	got    []seen
	status int
	err    error
}

func (f *fakeCups) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	f.got = append(f.got, seen{r.URL.Path, r.Host, r.Header, b})
	if f.err != nil {
		return nil, f.err
	}
	body := newMsg(0).op().group(2).int("job-id", 7).val(0x45, "job-uri", "ipp://localhost/jobs/7").end("")
	st := f.status
	if st == 0 {
		st = 200
	}
	return &http.Response{StatusCode: st, Header: http.Header{"Content-Type": {"application/ipp"}},
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
}

func newGateway() (*Gateway, *fakeCups, *fakeJobs) {
	c, j := &fakeCups{}, &fakeJobs{}
	return &Gateway{Shared: func(id string) bool { return id == shared }, Jobs: j, Backend: c,
		Allowed: func(a netip.Addr) bool { return LocalAddr(a, nil) }}, c, j
}

func send(g *Gateway, path string, body []byte, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.Host = "printery-ab12cd34.local:631"
	r.RemoteAddr = "192.168.1.20:5555"
	r.Header.Set("Content-Type", "application/ipp")
	for _, f := range edit {
		f(r)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w
}

func uri(id string) string { return "ipp://printery.local:631/printers/" + id }

func ippStatus(t *testing.T, w *httptest.ResponseRecorder) uint16 {
	t.Helper()
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "application/ipp", w.Header().Get("Content-Type"))
	b := w.Body.Bytes()
	require.Equal(t, uint32(42), binary.BigEndian.Uint32(b[4:]))
	return binary.BigEndian.Uint16(b[2:])
}

func TestGatewayForwardsPrintJob(t *testing.T) {
	g, c, j := newGateway()
	in := newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)).val(0x42, "job-name", "Holiday").end("%PDF" + strings.Repeat("x", 200000))
	w := send(g, "/printers/"+shared, in, func(r *http.Request) {
		r.Header.Set("Authorization", "Basic x")
		r.Header.Set("X-Forwarded-For", "1.2.3.4")
	})
	require.EqualValues(t, statusOK, ippStatus(t, w))
	require.Len(t, c.got, 1)
	require.Equal(t, "/printers/"+shared, c.got[0].path)
	require.Equal(t, "localhost", c.got[0].host)
	require.Equal(t, in, c.got[0].body)
	require.Empty(t, c.got[0].header.Get("Authorization"))
	require.Empty(t, c.got[0].header.Get("X-Forwarded-For"))
	require.Equal(t, []string{shared + " Holiday"}, j.recorded)
	require.Contains(t, w.Body.String(), "ipp://printery-ab12cd34.local:631/jobs/7")
	require.NotContains(t, w.Body.String(), "localhost")
}

func TestGatewayRecordsOnlyNewJobs(t *testing.T) {
	g, c, j := newGateway()
	for _, op := range []uint16{opGetPrinterAttrs, opValidateJob, opIdentifyPrinter} {
		require.EqualValues(t, statusOK, ippStatus(t, send(g, "/printers/"+shared, newMsg(op).op().val(0x45, "printer-uri", uri(shared)).end(""))))
	}
	require.Len(t, c.got, 3)
	require.Empty(t, j.recorded)
	send(g, "/printers/"+shared, newMsg(opCreateJob).op().val(0x45, "printer-uri", uri(shared)).end(""))
	require.Len(t, j.recorded, 1)
}

func TestGatewayRefusesOtherPaths(t *testing.T) {
	g, c, _ := newGateway()
	ok := newMsg(opGetPrinterAttrs).op().val(0x45, "printer-uri", uri(shared)).end("")
	for _, p := range []string{"/", "/admin", "/admin/", "/jobs", "/jobs/", "/jobs/x", "/printers/", "/printers/" + shared + "/", "/printers/" + shared + ".ppd", "/printers/" + unshared, "/ipp/print"} {
		require.Equal(t, 404, send(g, p, ok).Code, p)
	}
	require.Equal(t, 404, send(g, "/printers/"+shared, nil, func(r *http.Request) { r.Method = "GET" }).Code)
	require.Equal(t, 404, send(g, "/printers/"+shared, ok, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }).Code)
	require.Equal(t, 400, send(g, "/printers/"+shared, []byte("junk")).Code)
	require.Empty(t, c.got)
}

func TestGatewayRefusesBodyTarget(t *testing.T) {
	g, c, _ := newGateway()
	for name, uris := range map[string][]string{
		"unshared": {uri(unshared)}, "none": {}, "two": {uri(shared), uri(unshared)}, "same twice": {uri(shared), uri(shared)},
		"encoded": {"ipp://h/printers/p_ab12cd3%34"}, "query": {uri(shared) + "?x"}, "host tricks": {"ipp://h/printers/" + unshared + "#/printers/" + shared},
		"class": {"ipp://h/classes/" + shared}, "root": {"ipp://h/"},
	} {
		for _, op := range []uint16{opPrintJob, opCreateJob, opValidateJob, opGetPrinterAttrs, opIdentifyPrinter, opGetJobs} {
			m := newMsg(op).op()
			for _, u := range uris {
				m.val(0x45, "printer-uri", u)
			}
			require.EqualValues(t, statusNotFound, ippStatus(t, send(g, "/printers/"+shared, m.end(""))), name)
		}
	}
	require.Empty(t, c.got)
}

func TestGatewayRefusesAdminOps(t *testing.T) {
	g, c, _ := newGateway()
	for _, op := range []uint16{0x4003, 0x4002, 0x0010, 0x0003, 0x0012, 0x000E, 0x0007} {
		require.EqualValues(t, statusNotSupported, ippStatus(t, send(g, "/printers/"+shared, newMsg(op).op().val(0x45, "printer-uri", uri(shared)).end(""))))
	}
	require.Empty(t, c.got)
}

func TestGatewayRefusesForeignJob(t *testing.T) {
	g, c, j := newGateway()
	j.printers = map[int]string{8: unshared, 9: shared}
	for _, op := range []uint16{opCancelJob, opGetJobAttrs, opSendDocument, opCloseJob} {
		for name, m := range map[string]*msg{
			"unknown":         newMsg(op).op().val(0x45, "printer-uri", uri(shared)).int("job-id", 5),
			"other printer":   newMsg(op).op().val(0x45, "printer-uri", uri(shared)).int("job-id", 8),
			"no job":          newMsg(op).op().val(0x45, "printer-uri", uri(shared)),
			"two jobs":        newMsg(op).op().val(0x45, "job-uri", "ipp://h/jobs/5").int("job-id", 9),
			"odd job uri":     newMsg(op).op().val(0x45, "job-uri", "ipp://h/jobs/9/5"),
			"unshared target": newMsg(op).op().val(0x45, "printer-uri", uri(unshared)).int("job-id", 9),
		} {
			require.EqualValues(t, statusNotFound, ippStatus(t, send(g, "/printers/"+shared, m.end(""))), name)
		}
	}
	require.Empty(t, c.got)
	require.EqualValues(t, statusOK, ippStatus(t, send(g, "/printers/"+shared,
		newMsg(opCancelJob).op().val(0x45, "printer-uri", uri(shared)).int("job-id", 9).end(""))))
}

func TestGatewayJobURI(t *testing.T) {
	g, c, j := newGateway()
	j.printers = map[int]string{7: shared, 8: unshared}
	get := func(n string) []byte {
		return newMsg(opGetJobAttrs).op().val(0x45, "job-uri", "ipp://h:631/jobs/"+n).end("")
	}
	require.EqualValues(t, statusOK, ippStatus(t, send(g, "/jobs/7", get("7"))))
	require.Len(t, c.got, 1)
	require.EqualValues(t, statusNotFound, ippStatus(t, send(g, "/jobs/8", get("8"))))
	require.EqualValues(t, statusNotFound, ippStatus(t, send(g, "/jobs/7", get("8"))))
	require.EqualValues(t, statusNotFound, ippStatus(t, send(g, "/jobs/7", newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)).end(""))))
	require.Len(t, c.got, 1)
}

func TestGatewayHidesJobList(t *testing.T) {
	g, c, _ := newGateway()
	w := send(g, "/printers/"+shared, newMsg(opGetJobs).op().val(0x45, "printer-uri", uri(shared)).end(""))
	require.EqualValues(t, statusOK, ippStatus(t, w))
	require.NotContains(t, w.Body.String(), "job-")
	require.Empty(t, c.got)
}

func TestGatewayRefusesInternet(t *testing.T) {
	g, c, _ := newGateway()
	w := send(g, "/printers/"+shared, nil, func(r *http.Request) { r.RemoteAddr = "203.0.113.9:1" })
	require.Equal(t, 403, w.Code)
	require.Empty(t, c.got)
}

func TestGatewayRecordFailure(t *testing.T) {
	g, _, j := newGateway()
	j.err = errors.New("disk full")
	w := send(g, "/printers/"+shared, newMsg(opCreateJob).op().val(0x45, "printer-uri", uri(shared)).end(""))
	require.Equal(t, 502, w.Code)
}

func TestGatewayBackendDown(t *testing.T) {
	ok := newMsg(opGetPrinterAttrs).op().val(0x45, "printer-uri", uri(shared)).end("")
	g, c, _ := newGateway()
	c.err = errors.New("no socket")
	require.Equal(t, 502, send(g, "/printers/"+shared, ok).Code)
	c.err, c.status = nil, 401
	require.Equal(t, 502, send(g, "/printers/"+shared, ok).Code)
}

func TestLocalAddr(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("2001:db8:1:2::5/64")}
	for a, want := range map[string]bool{
		"192.168.1.2": true, "10.1.1.1": true, "127.0.0.1": true, "169.254.1.1": true, "::1": true, "fe80::1%eth0": true, "fd00::1": true,
		"::ffff:192.168.1.2": true, "2001:db8:1:2::99": true,
		"2001:db8:9::1": false, "203.0.113.9": false, "100.64.0.1": false, "::ffff:203.0.113.9": false,
	} {
		require.Equal(t, want, LocalAddr(netip.MustParseAddr(a), nets), a)
	}
	require.False(t, LocalAddr(netip.Addr{}, nets))
}

// cupsd searches every attribute group for its target and reads names as C strings, so a target
// the gateway didn't check must never get past it.
func TestGatewayRefusesHiddenTarget(t *testing.T) {
	g, c, j := newGateway()
	j.printers = map[int]string{9: shared}
	job := func(op uint16) *msg { return newMsg(op).op().val(0x45, "job-uri", "ipp://h/jobs/9") }
	print := func() *msg { return newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)) }
	for name, m := range map[string]*msg{
		"job in job group":           job(opCancelJob).group(2).val(0x45, "printer-uri", uri(unshared)).int("job-id", 42),
		"job uri in later group":     newMsg(opCancelJob).op().val(0x45, "printer-uri", uri(shared)).int("job-id", 9).group(2).val(0x45, "job-uri", "ipp://h/jobs/42"),
		"printer in job group":       print().group(2).val(0x45, "printer-uri", uri(unshared)),
		"second operation group":     print().group(1).val(0x45, "Printer-URI", uri(unshared)),
		"NUL in name":                newMsg(opPrintJob).op().val(0x45, "printer-uri\x00", uri(unshared)).val(0x45, "printer-uri", uri(shared)),
		"NUL in name, later group":   print().group(2).val(0x45, "printer-uri\x00x", uri(unshared)),
		"end tag inside collection":  print().group(2).val(0x34, "media-col", "").group(3).val(0x45, "printer-uri", uri(unshared)),
		"group inside collection":    print().group(2).val(0x34, "media-col", "").group(1).val(0x37, "", ""),
		"named value in collection":  print().group(2).val(0x34, "media-col", "").val(0x45, "printer-uri", uri(unshared)).val(0x37, "", ""),
		"member outside collection":  newMsg(opPrintJob).op().val(0x4a, "", "printer-uri").val(0x45, "", uri(unshared)).val(0x45, "printer-uri", uri(shared)),
		"member in job group":        print().group(2).val(0x4a, "", "printer-uri").val(0x45, "", uri(unshared)),
		"collection never opened":    print().group(2).val(0x37, "", ""),
		"collection start with data": print().group(2).val(0x34, "media-col", "x").val(0x37, "", ""),
	} {
		require.Equal(t, 400, send(g, "/printers/"+shared, m.end("")).Code, name)
	}
	require.Empty(t, c.got)
}

// What iOS sends: print settings, some of them nested, in the job group.
func TestGatewayForwardsJobSettings(t *testing.T) {
	g, c, _ := newGateway()
	m := newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)).group(2).int("copies", 2).
		val(0x34, "media-col", "").
		val(0x4a, "", "media-size").val(0x34, "", "").val(0x4a, "", "x-dimension").val(0x21, "", "\x00\x00\x52\x08").val(0x37, "", "").
		val(0x4a, "", "media-type").val(0x44, "", "stationery").val(0x37, "", "").
		val(0x44, "sides", "one-sided").end("%PDF")
	require.EqualValues(t, statusOK, ippStatus(t, send(g, "/printers/"+shared, m)))
	require.Len(t, c.got, 1)
}

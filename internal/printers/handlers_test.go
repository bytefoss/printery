package printers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/ipp"
)

// newAPI returns a handler plus admin and plain-user session cookies.
func newAPI(t *testing.T) (*Service, http.Handler, *http.Cookie, *http.Cookie) {
	t.Helper()
	s, _ := newSvc(t)
	st := &auth.Store{DB: s.DB}
	ctx := context.Background()
	admin, err := st.CreateFirstAdmin(ctx, "admin", "password-123")
	require.NoError(t, err)
	res, err := s.DB.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES('bob','x','user',1)`)
	require.NoError(t, err)
	bobID, _ := res.LastInsertId()
	cookie := func(id int64) *http.Cookie {
		tok, err := st.NewSession(ctx, id)
		require.NoError(t, err)
		return &http.Cookie{Name: "printery_session", Value: tok}
	}
	mw := &auth.Middleware{Store: st}
	mux := http.NewServeMux()
	(&Handlers{S: s}).Register(mux, mw)
	return s, mw.Gate(mw.Session(mux)), cookie(admin.ID), cookie(bobID)
}

func call(h http.Handler, c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Requested-With", "printery")
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPrinterMutationsAdminOnly(t *testing.T) {
	_, h, _, user := newAPI(t)
	for _, c := range [][3]string{
		{"POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`},
		{"POST", "/api/v1/printers/probe", `{"host":"h"}`},
		{"PATCH", "/api/v1/printers/p_aaaaaaaa", `{"name":"B"}`},
		{"DELETE", "/api/v1/printers/p_aaaaaaaa", ``},
		{"POST", "/api/v1/printers/p_aaaaaaaa/capabilities/refresh", ``},
	} {
		require.Equal(t, 403, call(h, user, c[0], c[1], c[2]).Code, c[0]+" "+c[1])
	}
	require.Equal(t, 200, call(h, user, "GET", "/api/v1/printers", "").Code)
	require.Equal(t, 401, call(h, nil, "GET", "/api/v1/printers", "").Code)
}

func TestPrinterAPIFlow(t *testing.T) {
	s, h, admin, user := newAPI(t)
	w := call(h, admin, "POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"capabilities_at"`)
	ps, _ := s.List(context.Background())
	id := ps[0].ID

	require.Equal(t, 409, call(h, admin, "POST", "/api/v1/printers", `{"name":"B","uri":"ipp://h2/ipp/print"}`).Code)
	require.Equal(t, 200, call(h, user, "GET", "/api/v1/printers/"+id, "").Code)
	require.Equal(t, 404, call(h, user, "GET", "/api/v1/printers/p_zzzzzzzz", "").Code)
	require.Equal(t, 400, call(h, admin, "PATCH", "/api/v1/printers/"+id, `{"name":""}`).Code)
	require.Equal(t, 204, call(h, admin, "PATCH", "/api/v1/printers/"+id, `{"name":"Z"}`).Code)
	require.Equal(t, 200, call(h, admin, "POST", "/api/v1/printers/"+id+"/capabilities/refresh", "").Code)
	w = call(h, admin, "POST", "/api/v1/printers/probe", `{"host":"10.0.0.1"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"uri":"ipps://10.0.0.1/ipp/print"`)
	require.Equal(t, 200, call(h, user, "GET", "/api/v1/discovery", "").Code)
	require.Equal(t, 204, call(h, admin, "DELETE", "/api/v1/printers/"+id, "").Code)
	require.Equal(t, 404, call(h, admin, "DELETE", "/api/v1/printers/"+id, "").Code)
}

func TestAddUnreachableIs502(t *testing.T) {
	s, h, admin, _ := newAPI(t)
	s.Query = func(context.Context, string) (ipp.Capabilities, error) {
		return ipp.Capabilities{}, fmt.Errorf("%w: no route", ipp.ErrUnreachable)
	}
	w := call(h, admin, "POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`)
	require.Equal(t, 502, w.Code)
	require.Contains(t, w.Body.String(), "unreachable")
	require.Equal(t, 502, call(h, admin, "POST", "/api/v1/printers/probe", `{"host":"h"}`).Code)
}

func TestBadInputIs400(t *testing.T) {
	_, h, admin, _ := newAPI(t)
	for _, b := range []string{`{"name":"A","uri":"http://h/x"}`, `{"name":"A","uri":"nonsense"}`, `{"name":"A","uri":"ipp:///x"}`} {
		w := call(h, admin, "POST", "/api/v1/printers", b)
		require.Equal(t, 400, w.Code, b)
		require.Contains(t, w.Body.String(), "ipp:// or ipps://")
	}
	require.Equal(t, 400, call(h, admin, "POST", "/api/v1/printers/probe", `{"host":"  "}`).Code)
	require.Equal(t, 400, call(h, admin, "POST", "/api/v1/printers/probe", `{"host":"http://h"}`).Code)
	require.Equal(t, 200, call(h, admin, "POST", "/api/v1/printers/probe", `{"host":" 10.0.0.1 "}`).Code)
}

func TestStatusOfflineIs200(t *testing.T) {
	s, h, admin, _ := newAPI(t)
	require.Equal(t, 201, call(h, admin, "POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`).Code)
	ps, _ := s.List(context.Background())
	id := ps[0].ID

	s.QueryStatus = func(context.Context, string) (ipp.Status, error) {
		return ipp.Status{}, fmt.Errorf("%w: dial", ipp.ErrUnreachable)
	}
	w := call(h, admin, "GET", "/api/v1/printers/"+id+"/status", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.JSONEq(t, `{"state":"offline","reasons":[],"markers":[]}`, w.Body.String())

	s.QueryStatus = func(context.Context, string) (ipp.Status, error) { return ipp.Status{}, fmt.Errorf("ipp: bad") }
	w = call(h, admin, "GET", "/api/v1/printers/"+id+"/status", "")
	require.Equal(t, 502, w.Code)
	require.Contains(t, w.Body.String(), "couldn't read the printer's status")

	require.Equal(t, 404, call(h, admin, "GET", "/api/v1/printers/p_zzzzzzzz/status", "").Code)
}

func TestStatusForUser(t *testing.T) {
	s, h, admin, user := newAPI(t)
	require.Equal(t, 201, call(h, admin, "POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`).Code)
	ps, _ := s.List(context.Background())
	s.QueryStatus = func(_ context.Context, uri string) (ipp.Status, error) {
		require.Equal(t, "ipp://h/ipp/print", uri)
		return ipp.Status{State: "idle", Reasons: []ipp.Reason{}, Markers: []ipp.Marker{{Name: "Black", Level: 40, Color: "#000000"}}}, nil
	}
	w := call(h, user, "GET", "/api/v1/printers/"+ps[0].ID+"/status", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.JSONEq(t, `{"state":"idle","reasons":[],"markers":[{"name":"Black","level":40,"color":"#000000"}]}`, w.Body.String())
}

func upload(h http.Handler, c *http.Cookie, path, field, content string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if field != "" {
		fw, _ := mw.CreateFormFile(field, "driver.ppd")
		fw.Write([]byte(content))
	}
	mw.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("X-Requested-With", "printery")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPPDAPI(t *testing.T) {
	s, h, admin, user := newAPI(t)
	require.Equal(t, 201, call(h, admin, "POST", "/api/v1/printers", `{"name":"A","uri":"ipp://h/ipp/print"}`).Code)
	ps, _ := s.List(context.Background())
	path := "/api/v1/printers/" + ps[0].ID + "/ppd"

	require.Equal(t, 403, upload(h, user, path, "ppd", goodPPD).Code)
	require.Equal(t, 403, call(h, user, "DELETE", path, "").Code)
	w := upload(h, admin, path, "", "")
	require.Equal(t, 400, w.Code)
	w = upload(h, admin, path, "ppd", "hello")
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "that file isn't a PPD printer driver")

	w = upload(h, admin, path, "ppd", goodPPD)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"driver":"ppd"`)
	require.NotContains(t, w.Body.String(), s.PPDCacheDir) // the server path stays private

	r := s.Cups.R.(*fakeRunner)
	r.fail = func([]string) error { return errors.New("lpadmin: exit status 1: bad PPD") }
	w = upload(h, admin, path, "ppd", goodPPD)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "CUPS rejected this driver")
	require.Contains(t, w.Body.String(), "bad PPD")
	r.fail = nil

	w = call(h, admin, "DELETE", path, "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"driver":"everywhere"`)
	require.Equal(t, 404, call(h, admin, "DELETE", "/api/v1/printers/p_zzzzzzzz/ppd", "").Code)
}

func TestAddWithPPDAPI(t *testing.T) {
	_, h, admin, _ := newAPI(t)
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("name", "Old")
	mw.WriteField("uri", "ipp://old/ipp/print")
	fw, _ := mw.CreateFormFile("ppd", "old.ppd")
	fw.Write([]byte(goodPPD))
	mw.Close()
	r := httptest.NewRequest("POST", "/api/v1/printers", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("X-Requested-With", "printery")
	r.AddCookie(admin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"driver":"ppd"`)
}

func TestAirPrintAPI(t *testing.T) {
	s, h, admin, user := newAPI(t)
	p, err := s.Add(context.Background(), "A", "ipp://h/ipp/print")
	require.NoError(t, err)
	path := "/api/v1/printers/" + p.ID + "/airprint"
	require.Equal(t, 401, call(h, nil, "PUT", path, `{"enabled":true}`).Code)
	require.Equal(t, 403, call(h, user, "PUT", path, `{"enabled":true}`).Code)
	require.Equal(t, 400, call(h, admin, "PUT", path, "").Code)
	require.Equal(t, 400, call(h, admin, "PUT", path, `{}`).Code)
	require.Equal(t, 404, call(h, admin, "PUT", "/api/v1/printers/p_zzzzzzzz/airprint", `{"enabled":true}`).Code)
	w := call(h, admin, "PUT", path, `{"enabled":true}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"airprint":true`)
	require.Contains(t, call(h, admin, "PUT", path, `{"enabled":false}`).Body.String(), `"airprint":false`)
	s.Sharing = &fakeSharing{err: fmt.Errorf("port 631 is taken: %w", ErrSharePort)}
	w = call(h, admin, "PUT", path, `{"enabled":true}`)
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "port 631 is taken")
}

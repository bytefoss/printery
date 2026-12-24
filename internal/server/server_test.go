package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/db"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestHealthz(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	var herr error
	h := New(Deps{Auth: &auth.Store{DB: d}, Healthy: func() error { return herr }})
	// Healthz is never gated by setup (no user exists here).
	w := get(h, "/healthz")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "ok", w.Body.String())
	herr = errors.New("cupsd down")
	w = get(h, "/healthz")
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), "cupsd down")
}

func TestWebFallback(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	web := fstest.MapFS{"index.html": {Data: []byte("INDEX")}, "assets/app.js": {Data: []byte("APP")}, "a.js": {Data: []byte("JS")}}
	h := New(Deps{Auth: &auth.Store{DB: d}, Web: web})
	require.Equal(t, "JS", get(h, "/a.js").Body.String())
	require.Equal(t, "INDEX", get(h, "/printers/1").Body.String())
	require.Equal(t, "APP", get(h, "/assets/app.js").Body.String())
	require.Equal(t, 404, get(h, "/assets/gone.js").Code)
	require.Equal(t, 404, get(h, "/assets/").Code)
	require.Equal(t, 404, get(h, "/favicon.ico").Code)
	require.Equal(t, 404, get(New(Deps{Auth: &auth.Store{DB: d}}), "/").Code)
}

func TestSecurityHeaders(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	h := New(Deps{Auth: &auth.Store{DB: d}, Web: fstest.MapFS{"index.html": {Data: []byte("<html>")}}})
	for _, path := range []string{"/healthz", "/api/v1/me", "/"} {
		hd := get(h, path).Header()
		require.Equal(t, "DENY", hd.Get("X-Frame-Options"), path)
		require.Equal(t, "frame-ancestors 'none'", hd.Get("Content-Security-Policy"), path)
		require.Equal(t, "nosniff", hd.Get("X-Content-Type-Options"), path)
		require.Equal(t, "same-origin", hd.Get("Referrer-Policy"), path)
	}
}

// guarded builds the server with two test-only routes that report how the user was authenticated.
func guarded(t *testing.T, d Deps) (*auth.Store, http.Handler) {
	t.Helper()
	if d.Auth == nil {
		sq, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
		require.NoError(t, err)
		t.Cleanup(func() { sq.Close() })
		d.Auth = &auth.Store{DB: sq}
	}
	via := func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, int(auth.ViaFrom(r.Context()))) }
	d.Mount = func(mux *http.ServeMux, mw *auth.Middleware) {
		mux.Handle("GET /api/v1/t/user", mw.RequireUser(http.HandlerFunc(via)))
		mux.Handle("GET /api/v1/t/admin", mw.RequireAdmin(http.HandlerFunc(via)))
	}
	return d.Auth, New(d)
}

func call(h http.Handler, method, path, ip string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader("{}"))
	r.RemoteAddr = ip + ":1234"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func trusted(t *testing.T, cidrs string) *clientip.Policy {
	p, err := clientip.ParsePrefixes(cidrs)
	require.NoError(t, err)
	return &clientip.Policy{Networks: p}
}

// adminCookie creates the first admin through the API and returns its session cookie.
func adminCookie(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/v1/setup", strings.NewReader(`{"username":"admin","password":"password1"}`))
	r.Header.Set("X-Requested-With", "printery")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, 201, w.Code, w.Body.String())
	return w.Result().Cookies()[0]
}

func viaBody(v auth.Via) string { return fmt.Sprint(int(v)) }

func TestBypassActsAsGuest(t *testing.T) {
	s, h := guarded(t, Deps{Policy: trusted(t, "192.168.1.0/24"), BypassUser: auth.GuestUsername})
	_, err := s.EnsureGuest(context.Background())
	require.NoError(t, err)
	adminCookie(t, h)
	w := call(h, "GET", "/api/v1/t/user", "192.168.1.20", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, viaBody(auth.ViaBypass), w.Body.String())
	require.Equal(t, 401, call(h, "GET", "/api/v1/t/admin", "192.168.1.20", nil).Code)
	require.Equal(t, 403, call(h, "POST", "/api/v1/auth/logout", "192.168.1.20", nil).Code)
	require.Equal(t, 401, call(h, "GET", "/api/v1/t/user", "203.0.113.9", nil).Code)
}

func TestBypassNeverForTunnelHeaders(t *testing.T) {
	s, h := guarded(t, Deps{Policy: trusted(t, "127.0.0.0/8"), BypassUser: auth.GuestUsername})
	_, err := s.EnsureGuest(context.Background())
	require.NoError(t, err)
	adminCookie(t, h)
	require.Equal(t, 200, call(h, "GET", "/api/v1/t/user", "127.0.0.1", nil).Code)
	require.Equal(t, 401, call(h, "GET", "/api/v1/t/user", "127.0.0.1", map[string]string{"Cf-Ray": "x"}).Code)
}

func TestBypassUserMustBeUserRole(t *testing.T) {
	_, h := guarded(t, Deps{Policy: trusted(t, "192.168.1.0/24"), BypassUser: "admin"})
	adminCookie(t, h)
	require.Equal(t, 401, call(h, "GET", "/api/v1/t/user", "192.168.1.20", nil).Code)
}

func TestBearerAuth(t *testing.T) {
	s, h := guarded(t, Deps{})
	c := adminCookie(t, h)
	admin, err := s.UserByName(context.Background(), "admin")
	require.NoError(t, err)
	_, tok, err := s.NewAPIToken(context.Background(), admin.ID, "ha")
	require.NoError(t, err)
	bearer := map[string]string{"Authorization": "Bearer " + tok}

	w := call(h, "GET", "/api/v1/t/user", "10.0.0.9", bearer)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, viaBody(auth.ViaToken), w.Body.String())
	require.Empty(t, w.Header().Values("Set-Cookie"))
	require.Equal(t, 200, call(h, "GET", "/api/v1/t/admin", "10.0.0.9", bearer).Code)
	require.Equal(t, 200, call(h, "GET", "/api/v1/t/user", "10.0.0.9", map[string]string{"Authorization": "bearer " + tok}).Code)

	require.NotEqual(t, 403, call(h, "POST", "/api/v1/auth/logout", "10.0.0.9", bearer).Code, "tokens skip the CSRF header")

	w = call(h, "GET", "/api/v1/t/user", "10.0.0.9", map[string]string{"Authorization": "Bearer printery_bad"}, c)
	require.Equal(t, 401, w.Code, "a bad token never falls back to the cookie")
	require.Contains(t, w.Body.String(), "invalid API token")
}

func TestCookieBeatsBypass(t *testing.T) {
	s, h := guarded(t, Deps{Policy: trusted(t, "192.168.1.0/24"), BypassUser: auth.GuestUsername})
	_, err := s.EnsureGuest(context.Background())
	require.NoError(t, err)
	c := adminCookie(t, h)
	w := call(h, "GET", "/api/v1/t/user", "192.168.1.20", nil, c)
	require.Equal(t, viaBody(auth.ViaCookie), w.Body.String())
	require.Equal(t, 200, call(h, "GET", "/api/v1/t/admin", "192.168.1.20", nil, c).Code)
}

// The pdf.js worker is a module (.mjs); with nosniff a browser refuses it unless it's served as JavaScript.
func TestModuleWorkerServedAsJavaScript(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	h := New(Deps{Auth: &auth.Store{DB: d}, Web: fstest.MapFS{"index.html": {Data: []byte("I")}, "assets/w.mjs": {Data: []byte("W")}}})
	w := get(h, "/assets/w.mjs")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
}

func TestPWAFiles(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	h := New(Deps{Auth: &auth.Store{DB: d}, Web: fstest.MapFS{"index.html": {Data: []byte("I")},
		"manifest.webmanifest": {Data: []byte("{}")}, "sw.js": {Data: []byte("S")}, "assets/app.js": {Data: []byte("A")}}})
	require.Equal(t, "application/manifest+json", get(h, "/manifest.webmanifest").Header().Get("Content-Type"))
	w := get(h, "/sw.js")
	require.Contains(t, w.Header().Get("Content-Type"), "javascript")
	require.Equal(t, "no-cache", w.Header().Get("Cache-Control"))
	require.NotContains(t, get(h, "/assets/app.js").Header().Get("Cache-Control"), "no-cache")
}

// Reached only when the browser has no service worker; the worker normally keeps the file.
func TestShareTargetWithoutWorker(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	h := New(Deps{Auth: &auth.Store{DB: d}, Web: fstest.MapFS{"index.html": {Data: []byte("I")}}})
	body := strings.NewReader("a file")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/share-target", body))
	require.Equal(t, http.StatusSeeOther, w.Code)
	require.Equal(t, "/#/print?share=failed", w.Header().Get("Location"))
	require.Equal(t, 6, body.Len(), "body must not be read")
}

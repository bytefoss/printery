package auth

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/httpapi"

	"github.com/stretchr/testify/require"
)

func newMux(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	s, _ := newStore(t)
	mw := &Middleware{Store: s}
	h := &Handlers{Store: s, Limiter: NewLimiter()}
	api := http.NewServeMux()
	h.Register(api, mw)
	// /me lives in the users package; this probe answers "who is signed in?" for these tests.
	api.Handle("GET /api/v1/t/me", mw.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := UserFrom(r.Context())
		httpapi.WriteJSON(w, 200, map[string]string{"username": u.Username})
	})))
	return s, mw.Gate(mw.Session(api))
}

func do(h http.Handler, method, path, body, ip string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if ip != "" {
		r.RemoteAddr = ip + ":1234"
	}
	if method != "GET" && method != "HEAD" {
		r.Header.Set("X-Requested-With", "printery") // tests of the CSRF rule build their own request
	}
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

var xrw = map[string]string{"X-Requested-With": "printery"}

func setup(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := do(h, "POST", "/api/v1/setup", `{"username":"admin","password":"password1"}`, "", nil)
	require.Equal(t, 201, w.Code, w.Body.String())
	return w.Result().Cookies()[0]
}

func TestSetupFlow(t *testing.T) {
	_, h := newMux(t)
	w := do(h, "GET", "/api/v1/setup/status", "", "", nil)
	require.JSONEq(t, `{"needed":true}`, w.Body.String())
	c := setup(t, h)
	require.Equal(t, "printery_session", c.Name)
	w = do(h, "GET", "/api/v1/setup/status", "", "", nil)
	require.JSONEq(t, `{"needed":false}`, w.Body.String())
	w = do(h, "POST", "/api/v1/setup", `{"username":"b","password":"password1"}`, "", nil)
	require.Equal(t, 404, w.Code)
	w = do(h, "GET", "/api/v1/t/me", "", "", nil, c)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"username":"admin"`)
}

func TestSetupValidation(t *testing.T) {
	_, h := newMux(t)
	w := do(h, "POST", "/api/v1/setup", `{"username":"admin","password":"short"}`, "", nil)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "8 characters")
	w = do(h, "POST", "/api/v1/setup", `{"username":"a b","password":"password1"}`, "", nil)
	require.Equal(t, 400, w.Code)
	w = do(h, "POST", "/api/v1/setup", `{"username":"admin","password":"password1","x":1}`, "", nil)
	require.Equal(t, 400, w.Code)
}

func TestSetupRequiredGate(t *testing.T) {
	_, h := newMux(t)
	w := do(h, "GET", "/api/v1/t/me", "", "", nil)
	require.Equal(t, 409, w.Code)
	require.JSONEq(t, `{"error":"setup required"}`, w.Body.String())
	w = do(h, "POST", "/api/v1/auth/login", `{"username":"a","password":"b"}`, "", nil)
	require.Equal(t, 409, w.Code)
}

func TestMeRequiresSession(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	require.Equal(t, 401, do(h, "GET", "/api/v1/t/me", "", "", nil).Code)
	bad := &http.Cookie{Name: "printery_session", Value: "nope"}
	require.Equal(t, 401, do(h, "GET", "/api/v1/t/me", "", "", nil, bad).Code)
}

func TestLoginAndCookieFlags(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	w := do(h, "POST", "/api/v1/auth/login", `{"username":"ADMIN","password":"password1"}`, "", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	sc := w.Header().Get("Set-Cookie")
	for _, want := range []string{"printery_session=", "HttpOnly", "SameSite=Lax", "Path=/"} {
		require.Contains(t, sc, want)
	}
	require.NotContains(t, sc, "Secure")
	// Over TLS the cookie is Secure.
	r := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"password1"}`))
	r.TLS = &tlsState
	r.Header.Set("X-Requested-With", "printery")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, r)
	require.Contains(t, w2.Header().Get("Set-Cookie"), "Secure")
}

func TestLoginWrongPassword(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	for _, u := range []string{"admin", "nobody"} {
		w := do(h, "POST", "/api/v1/auth/login", `{"username":"`+u+`","password":"wrongwrong"}`, "", nil)
		require.Equal(t, 401, w.Code)
		require.JSONEq(t, `{"error":"wrong username or password"}`, w.Body.String())
	}
}

func TestLoginLockedReturns429(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	bad := `{"username":"admin","password":"wrongwrong"}`
	for i := 0; i < 6; i++ {
		require.Equal(t, 401, do(h, "POST", "/api/v1/auth/login", bad, "", nil).Code, "attempt %d", i+1)
	}
	w := do(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"password1"}`, "", nil)
	require.Equal(t, 429, w.Code)
	n, err := strconv.Atoi(w.Header().Get("Retry-After"))
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, 1)
}

func TestLoginLockPerIPAndPerUser(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	for i := 0; i < 6; i++ {
		do(h, "POST", "/api/v1/auth/login", `{"username":"a","password":"wrongwrong"}`, "10.0.0.1", nil)
	}
	require.Equal(t, 429, do(h, "POST", "/api/v1/auth/login", `{"username":"a","password":"x"}`, "10.0.0.2", nil).Code)
	require.Equal(t, 429, do(h, "POST", "/api/v1/auth/login", `{"username":"b","password":"x"}`, "10.0.0.1", nil).Code)
	require.Equal(t, 401, do(h, "POST", "/api/v1/auth/login", `{"username":"b","password":"x"}`, "10.0.0.3", nil).Code)
}

// Behind a trusted proxy the lockout follows the forwarded client, not the proxy's address.
func TestLoginLockBehindTrustedProxy(t *testing.T) {
	s, _ := newStore(t)
	p, err := clientip.ParsePrefixes("127.0.0.1")
	require.NoError(t, err)
	pol := &clientip.Policy{Proxies: p}
	mw := &Middleware{Store: s, Policy: pol}
	api := http.NewServeMux()
	(&Handlers{Store: s, Limiter: NewLimiter(), Policy: pol}).Register(api, mw)
	h := mw.Gate(mw.Session(api))
	setup(t, h)
	from := func(ip string) map[string]string { return map[string]string{"X-Forwarded-For": ip} }
	for i := 0; i < 6; i++ {
		do(h, "POST", "/api/v1/auth/login", `{"username":"a`+strconv.Itoa(i)+`","password":"wrongwrong"}`, "127.0.0.1", from("203.0.113.1"))
	}
	require.Equal(t, 429, do(h, "POST", "/api/v1/auth/login", `{"username":"z","password":"x"}`, "127.0.0.1", from("203.0.113.1")).Code)
	require.Equal(t, 401, do(h, "POST", "/api/v1/auth/login", `{"username":"z","password":"x"}`, "127.0.0.1", from("203.0.113.2")).Code)
}

func TestCSRFHeaderRequired(t *testing.T) {
	_, h := newMux(t)
	c := setup(t, h)
	require.Equal(t, 403, do(h, "POST", "/api/v1/auth/logout", "", "", map[string]string{"X-Requested-With": ""}, c).Code)
	require.Equal(t, 204, do(h, "POST", "/api/v1/auth/logout", "", "", xrw, c).Code)
	require.Equal(t, 401, do(h, "GET", "/api/v1/t/me", "", "", nil, c).Code, "session deleted")
}

var tlsState = tls.ConnectionState{}

func TestConcurrentLoginsAtThresholdAdmitOne(t *testing.T) {
	_, h := newMux(t)
	setup(t, h)
	bad := `{"username":"admin","password":"wrongwrong"}`
	for i := 0; i < 5; i++ {
		require.Equal(t, 401, do(h, "POST", "/api/v1/auth/login", bad, "", nil).Code)
	}
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		go func() { codes <- do(h, "POST", "/api/v1/auth/login", bad, "", nil).Code }()
	}
	got401 := 0
	for i := 0; i < 8; i++ {
		if <-codes == 401 {
			got401++
		}
	}
	require.Equal(t, 1, got401, "only one guess may run at the threshold")
}

func TestSetupAndLoginRequireCSRFHeader(t *testing.T) {
	_, h := newMux(t)
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "text/plain")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := post("/api/v1/setup", `{"username":"admin","password":"correct horse battery"}`)
	require.Equal(t, 403, w.Code)
	require.True(t, needed(t, h), "no admin may be created")

	setup(t, h)
	w = post("/api/v1/auth/login", `{"username":"admin","password":"correct horse battery"}`)
	require.Equal(t, 403, w.Code)
	require.Empty(t, w.Header().Get("Set-Cookie"))
}

func needed(t *testing.T, h http.Handler) bool {
	t.Helper()
	return strings.Contains(do(h, "GET", "/api/v1/setup/status", "", "", nil).Body.String(), `"needed":true`)
}

// A response can arrive after a new login: it must not put the older session's cookie back.
func TestFreshSessionSendsNoCookie(t *testing.T) {
	_, h := newMux(t)
	c := setup(t, h)
	w := do(h, "GET", "/api/v1/t/me", "", "", nil, c)
	require.Equal(t, 200, w.Code)
	require.Empty(t, w.Header().Values("Set-Cookie"))
}

func TestExtendedSessionRenewsCookie(t *testing.T) {
	s, h := newMux(t)
	c := setup(t, h)
	later := s.now().Add(16 * 24 * time.Hour) // under half of the 30 days left
	s.Now = func() time.Time { return later }
	w := do(h, "GET", "/api/v1/t/me", "", "", nil, c)
	require.Equal(t, 200, w.Code)
	got := w.Result().Cookies()
	require.Len(t, got, 1)
	require.Equal(t, c.Value, got[0].Value)
	require.Equal(t, 30*24*60*60, got[0].MaxAge)
}

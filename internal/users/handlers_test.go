package users

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/server"
)

type api struct {
	*env
	h http.Handler
}

func newAPI(t *testing.T, pol *clientip.Policy, bypass string) *api {
	e := newEnv(t)
	h := server.New(server.Deps{Auth: e.auth, Policy: pol, BypassUser: bypass,
		Mount: func(mux *http.ServeMux, mw *auth.Middleware) { (&Handlers{S: e.svc}).Register(mux, mw) }})
	return &api{env: e, h: h}
}

func (a *api) do(method, path, body string, c *http.Cookie, ip ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Requested-With", "printery")
	if len(ip) > 0 {
		r.RemoteAddr = ip[0] + ":1"
	}
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func (a *api) login(t *testing.T, name string) *http.Cookie {
	t.Helper()
	w := a.do("POST", "/api/v1/auth/login", `{"username":"`+name+`","password":"password1"}`, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	return w.Result().Cookies()[0]
}

func TestMe(t *testing.T) {
	a := newAPI(t, nil, "")
	require.Equal(t, 401, a.do("GET", "/api/v1/me", "", nil).Code)
	w := a.do("GET", "/api/v1/me", "", a.login(t, "admin"))
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"user":{"id":1,"username":"admin","role":"admin","isGuest":false},"bypassed":false,"quota":{"limit":null,"used":0},"features":{"office":false}}`, w.Body.String())
}

func TestUserCannotSeeUsers(t *testing.T) {
	a := newAPI(t, nil, "")
	a.user(t, "bob", "user")
	require.Equal(t, 403, a.do("GET", "/api/v1/users", "", a.login(t, "bob")).Code)
}

func TestCreateUserAPI(t *testing.T) {
	a := newAPI(t, nil, "")
	c := a.login(t, "admin")
	w := a.do("POST", "/api/v1/users", `{"username":"bob","password":"password1","role":"user","monthly_page_quota":10}`, c)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"monthly_page_quota":10`)
	w = a.do("POST", "/api/v1/users", `{"username":"BOB","password":"password1","role":"user","monthly_page_quota":null}`, c)
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "username already taken")
	require.Equal(t, 400, a.do("POST", "/api/v1/users", `{"username":"x y","password":"password1","role":"user"}`, c).Code)
	w = a.do("GET", "/api/v1/users", "", c)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"username":"bob"`)
}

func TestPatchQuotaNullVsAbsent(t *testing.T) {
	a := newAPI(t, nil, "")
	c := a.login(t, "admin")
	bob := a.user(t, "bob", "user")
	path := "/api/v1/users/" + strconv.FormatInt(bob.ID, 10)
	quota := func(body string) any {
		w := a.do("PATCH", path, body, c)
		require.Equal(t, 200, w.Code, w.Body.String())
		var row map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &row))
		return row["monthly_page_quota"]
	}
	require.Equal(t, float64(5), quota(`{"monthly_page_quota":5}`))
	require.Equal(t, float64(5), quota(`{}`))
	require.Nil(t, quota(`{"monthly_page_quota":null}`))
	require.Equal(t, 400, a.do("PATCH", path, `{"monthly_page_quota":-1}`, c).Code)
	require.Equal(t, 404, a.do("PATCH", "/api/v1/users/999", `{}`, c).Code)
	w := a.do("PATCH", "/api/v1/users/1", `{"role":"user"}`, c)
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "at least one admin must remain")
}

func TestAdminResetSignsUserOut(t *testing.T) {
	a := newAPI(t, nil, "")
	c := a.login(t, "admin")
	bob := a.user(t, "bob", "user")
	bc := a.login(t, "bob")
	_, tok, err := a.env.auth.NewAPIToken(context.Background(), bob.ID, "minted with a stolen cookie")
	require.NoError(t, err)
	w := a.do("PATCH", "/api/v1/users/"+strconv.FormatInt(bob.ID, 10), `{"password":"password2"}`, c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 401, a.do("GET", "/api/v1/me", "", bc).Code)
	_, err = a.env.auth.UserForAPIToken(context.Background(), tok)
	require.Error(t, err, "an admin reset must revoke the user's API tokens too")
	require.Equal(t, 200, a.do("POST", "/api/v1/auth/login", `{"username":"bob","password":"password2"}`, nil).Code)
}

func TestDeleteUserAPI(t *testing.T) {
	a := newAPI(t, nil, "")
	c := a.login(t, "admin")
	bob := a.user(t, "bob", "user")
	require.Equal(t, 204, a.do("DELETE", "/api/v1/users/"+strconv.FormatInt(bob.ID, 10), "", c).Code)
	require.Equal(t, 404, a.do("DELETE", "/api/v1/users/"+strconv.FormatInt(bob.ID, 10), "", c).Code)
	require.Equal(t, 409, a.do("DELETE", "/api/v1/users/1", "", c).Code)
}

func TestChangeOwnPassword(t *testing.T) {
	a := newAPI(t, nil, "")
	a.user(t, "bob", "user")
	c1, c2 := a.login(t, "bob"), a.login(t, "bob")
	w := a.do("POST", "/api/v1/me/password", `{"current_password":"wrong-one","new_password":"password2"}`, c1)
	require.Equal(t, 403, w.Code)
	require.Contains(t, w.Body.String(), "current password is wrong")
	require.Equal(t, 400, a.do("POST", "/api/v1/me/password", `{"current_password":"password1","new_password":"short"}`, c1).Code)
	require.Equal(t, 204, a.do("POST", "/api/v1/me/password", `{"current_password":"password1","new_password":"password2"}`, c1).Code)
	require.Equal(t, 401, a.do("POST", "/api/v1/auth/login", `{"username":"bob","password":"password1"}`, nil).Code)
	require.Equal(t, 200, a.do("POST", "/api/v1/auth/login", `{"username":"bob","password":"password2"}`, nil).Code)
	require.Equal(t, 200, a.do("GET", "/api/v1/me", "", c1).Code, "current session kept")
	require.Equal(t, 401, a.do("GET", "/api/v1/me", "", c2).Code, "other sessions signed out")
}

func TestTokensAPI(t *testing.T) {
	a := newAPI(t, nil, "")
	a.user(t, "bob", "user")
	c, admin := a.login(t, "bob"), a.login(t, "admin")
	w := a.do("POST", "/api/v1/tokens", `{"name":"HA"}`, c)
	require.Equal(t, 201, w.Code, w.Body.String())
	var created struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.True(t, strings.HasPrefix(created.Token, "printery_"))
	require.Equal(t, 400, a.do("POST", "/api/v1/tokens", `{"name":""}`, c).Code)
	w = a.do("GET", "/api/v1/tokens", "", c)
	require.Contains(t, w.Body.String(), `"name":"HA"`)
	require.NotContains(t, w.Body.String(), created.Token)
	require.JSONEq(t, `[]`, a.do("GET", "/api/v1/tokens", "", admin).Body.String())
	path := "/api/v1/tokens/" + strconv.FormatInt(created.ID, 10)
	require.Equal(t, 404, a.do("DELETE", path, "", admin).Code)
	require.Equal(t, 204, a.do("DELETE", path, "", c).Code)
}

func TestBypassedCannotManageAccount(t *testing.T) {
	p, err := clientip.ParsePrefixes("192.168.1.0/24")
	require.NoError(t, err)
	a := newAPI(t, &clientip.Policy{Networks: p}, auth.GuestUsername)
	_, err = a.auth.EnsureGuest(context.Background())
	require.NoError(t, err)
	lan := "192.168.1.20"
	require.Equal(t, 401, a.do("GET", "/api/v1/tokens", "", nil, lan).Code)
	require.Equal(t, 401, a.do("POST", "/api/v1/me/password", `{"current_password":"x","new_password":"password2"}`, nil, lan).Code)
	w := a.do("GET", "/api/v1/me", "", nil, lan)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"bypassed":true`)
	require.Contains(t, w.Body.String(), `"isGuest":true`)
}

func TestMeReportsQuota(t *testing.T) {
	a := newAPI(t, nil, "")
	a.svc.Quota = func(_ context.Context, u auth.User) (*int, int, error) {
		if u.IsAdmin() {
			return nil, 7, nil
		}
		l := 10
		return &l, 2, nil
	}
	a.user(t, "bob", "user")
	require.Contains(t, a.do("GET", "/api/v1/me", "", a.login(t, "bob")).Body.String(), `"quota":{"limit":10,"used":2}`)
	require.Contains(t, a.do("GET", "/api/v1/me", "", a.login(t, "admin")).Body.String(), `"quota":{"limit":null,"used":7}`)
}

func TestMeReportsOfficeFeature(t *testing.T) {
	a := newAPI(t, nil, "")
	c := a.login(t, "admin")
	require.Contains(t, a.do("GET", "/api/v1/me", "", c).Body.String(), `"features":{"office":false}`)
	a.svc.Office = true
	require.Contains(t, a.do("GET", "/api/v1/me", "", c).Body.String(), `"features":{"office":true}`)
}

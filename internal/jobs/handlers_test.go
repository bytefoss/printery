package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
)

func serve(t *testing.T, e *env, u auth.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	st := &auth.Store{DB: e.svc.DB}
	mw := &auth.Middleware{Store: st}
	mux := http.NewServeMux()
	(&Handlers{S: e.svc}).Register(mux, mw)
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Requested-With", "printery")
	if u.ID != 0 {
		tok, err := st.NewSession(context.Background(), u.ID)
		require.NoError(t, err)
		r.AddCookie(&http.Cookie{Name: "printery_session", Value: tok})
	}
	w := httptest.NewRecorder()
	mw.Session(mux).ServeHTTP(w, r)
	return w
}

func TestHandlersFlow(t *testing.T) {
	e := newEnv(t)
	e.addFile(t, "f1", e.alice, 3)
	e.addFile(t, "f2", e.bob, 3)

	require.Equal(t, 401, serve(t, e, auth.User{}, "GET", "/api/v1/jobs", "").Code)

	w := serve(t, e, e.alice, "POST", "/api/v1/jobs", fmt.Sprintf(`{"printer_id":%q,"file_ids":["f1"],"options":{"copies":2}}`, e.pid))
	require.Equal(t, 201, w.Code, w.Body.String())
	var js []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &js))
	require.Len(t, js, 1)
	for _, k := range []string{"id", "user_id", "username", "printer_id", "printer_name", "file_id", "file_name", "file_available", "options", "state", "reason", "created_at", "updated_at"} {
		require.Contains(t, js[0], k)
	}
	id := int64(js[0]["id"].(float64))

	// someone else's file / job is 404, never 403
	require.Equal(t, 404, serve(t, e, e.alice, "POST", "/api/v1/jobs", fmt.Sprintf(`{"printer_id":%q,"file_ids":["f2"]}`, e.pid)).Code)
	require.Equal(t, 404, serve(t, e, e.bob, "POST", fmt.Sprintf("/api/v1/jobs/%d/cancel", id), "").Code)
	require.Equal(t, 404, serve(t, e, e.bob, "POST", fmt.Sprintf("/api/v1/jobs/%d/reprint", id), "").Code)
	require.Equal(t, 404, serve(t, e, e.alice, "POST", "/api/v1/jobs/x/cancel", "").Code)
	require.Equal(t, 400, serve(t, e, e.alice, "POST", "/api/v1/jobs", `{"printer_id":"`+e.pid+`","file_ids":[]}`).Code)
	require.Equal(t, 404, serve(t, e, e.alice, "POST", "/api/v1/jobs", `{"printer_id":"p_zzzzzzzz","file_ids":["f1"]}`).Code)

	require.Equal(t, 201, serve(t, e, e.alice, "POST", fmt.Sprintf("/api/v1/jobs/%d/reprint", id), "").Code)
	require.Equal(t, 204, serve(t, e, e.alice, "POST", fmt.Sprintf("/api/v1/jobs/%d/cancel", id), "").Code)
	require.Equal(t, 409, serve(t, e, e.alice, "POST", fmt.Sprintf("/api/v1/jobs/%d/cancel", id), "").Code)

	w = serve(t, e, e.alice, "GET", "/api/v1/jobs?scope=all", "")
	require.Equal(t, 200, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &js))
	require.Len(t, js, 2)
	require.Equal(t, 400, serve(t, e, e.alice, "GET", "/api/v1/jobs?before=zz", "").Code)
	// missing CSRF header on a cookie request is rejected by the session middleware
	st := &auth.Store{DB: e.svc.DB}
	tok, _ := st.NewSession(context.Background(), e.alice.ID)
	mux := http.NewServeMux()
	mw := &auth.Middleware{Store: st}
	(&Handlers{S: e.svc}).Register(mux, mw)
	r := httptest.NewRequest("POST", fmt.Sprintf("/api/v1/jobs/%d/cancel", id), nil)
	r.AddCookie(&http.Cookie{Name: "printery_session", Value: tok})
	rec := httptest.NewRecorder()
	mw.Session(mux).ServeHTTP(rec, r)
	require.Equal(t, 403, rec.Code)
}

func TestQuotaErrorIs403(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, fmt.Errorf("%w: this would print 3 pages but you have 0 left this month", ErrQuota))
	require.Equal(t, 403, w.Code)
	require.Contains(t, w.Body.String(), "0 left this month")
}

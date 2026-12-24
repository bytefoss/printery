package scans

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/printers"
)

const feederJSON = `{"source":"feeder","color":"color","resolution":100,"size":"a4"}`

type caller func(method, path, body string) *httptest.ResponseRecorder

func newAPI(t *testing.T) (e *env, ann, bob, admin caller) {
	e = newEnv(t)
	st := &auth.Store{DB: e.DB}
	mw := &auth.Middleware{Store: st}
	mux := http.NewServeMux()
	(&Handlers{S: e.Service}).Register(mux, mw)
	h := mw.Gate(mw.Session(mux))
	as := func(id int64) caller {
		tok, err := st.NewSession(context.Background(), id)
		require.NoError(t, err)
		return func(method, path, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "/api/v1/scans"+path, strings.NewReader(body))
			r.Header.Set("X-Requested-With", "printery")
			r.AddCookie(&http.Cookie{Name: "printery_session", Value: tok})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
	}
	res, err := e.DB.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES('root','x','admin',1)`)
	require.NoError(t, err)
	root, _ := res.LastInsertId()
	return e, as(e.ann.ID), as(e.bob.ID), as(root)
}

func sessionID(t *testing.T, w *httptest.ResponseRecorder) string {
	var x Session
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &x))
	return "/" + x.ID
}

func TestScanRoutes(t *testing.T) {
	e, ann, bob, _ := newAPI(t)
	e.fake.Pages = sheets(2)
	require.Equal(t, 404, ann("POST", "", `{"scanner_id":"nope"}`).Code)
	require.Equal(t, 400, ann("POST", "", `{`).Code)
	w := ann("POST", "", `{"scanner_id":"p_1"}`)
	require.Equal(t, 201, w.Code)
	require.Contains(t, w.Body.String(), `"pages":[]`)
	id := sessionID(t, w)
	require.Equal(t, 200, ann("POST", "", `{"scanner_id":"p_1"}`).Code)
	w = bob("POST", "", `{"scanner_id":"p_1"}`)
	require.Equal(t, 409, w.Code)
	require.JSONEq(t, `{"error":"Scanner busy (in use by ann)"}`, w.Body.String())

	require.Equal(t, 400, ann("POST", id+"/pages", strings.Replace(feederJSON, "100", "9", 1)).Code)
	require.Equal(t, 400, ann("POST", id+"/finish", `{"format":"pdf"}`).Code)
	block := make(chan struct{})
	e.fake.Lock()
	e.fake.Block = block
	e.fake.Unlock()
	w = ann("POST", id+"/pages", feederJSON)
	require.Equal(t, 202, w.Code)
	require.Contains(t, w.Body.String(), `"state":"scanning"`)
	require.Equal(t, 409, ann("POST", id+"/pages", feederJSON).Code)
	require.Equal(t, 409, ann("POST", id+"/finish", `{"format":"pdf"}`).Code)
	close(block)
	e.idle(t, e.ann, id[1:])
	require.Equal(t, 200, ann("GET", id, "").Code)

	w = ann("GET", id+"/pages/1", "")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "image/jpeg", w.Header().Get("Content-Type"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, e.fake.Pages[0], w.Body.Bytes())
	require.Equal(t, 404, ann("GET", id+"/pages/7", "").Code)
	require.Equal(t, 404, ann("GET", id+"/pages/x", "").Code)
	require.Equal(t, 204, ann("DELETE", id+"/pages/1", "").Code)
	require.Equal(t, 404, ann("GET", id+"/pages/1", "").Code)

	require.Equal(t, 409, ann("GET", id+"/result", "").Code)
	require.Equal(t, 400, ann("POST", id+"/finish", `{"format":"tiff"}`).Code)

	converting <- struct{}{} // another save is running
	w = ann("POST", id+"/finish", `{"format":"pdf"}`)
	require.Equal(t, 202, w.Code)
	require.Contains(t, w.Body.String(), `"state":"saving"`)
	require.Equal(t, 409, ann("DELETE", id+"/pages/2", "").Code)
	<-converting
	e.idle(t, e.ann, id[1:])
	require.Equal(t, 200, ann("GET", id+"/result", "").Code)
	require.Equal(t, 409, ann("POST", id+"/pages", feederJSON).Code)
	require.Equal(t, 204, ann("DELETE", id, "").Code)
	require.Equal(t, 404, ann("GET", id, "").Code)
	require.Contains(t, ann("GET", "", "").Body.String(), `"scanner_name":"Office"`)

	id = sessionID(t, ann("POST", "", `{"scanner_id":"p_1"}`))
	e.fake.Close()
	require.Equal(t, 502, ann("POST", id+"/pages", feederJSON).Code)
}

func TestOtherUsersSession404(t *testing.T) {
	e, ann, bob, admin := newAPI(t)
	e.fake.Pages = sheets(1)
	id := sessionID(t, ann("POST", "", `{"scanner_id":"p_1"}`))
	e.scan(t, e.ann, id[1:])
	for _, c := range [][3]string{
		{"GET", "", ""}, {"POST", "/pages", feederJSON}, {"GET", "/pages/1", ""}, {"DELETE", "/pages/1", ""},
		{"POST", "/finish", `{"format":"pdf"}`}, {"GET", "/result", ""}, {"DELETE", "", ""},
	} {
		require.Equal(t, 404, bob(c[0], id+c[1], c[2]).Code, c)
		require.Equal(t, 404, admin(c[0], id+c[1], c[2]).Code, c)
	}
	require.Len(t, e.idle(t, e.ann, id[1:]).Pages, 1)
}

func TestResultHeaders(t *testing.T) {
	e, ann, _, _ := newAPI(t)
	e.fake.Pages = sheets(1)
	e.Scanners.(fakeScanners)["p_1"] = printers.Scanner{ID: "p_1", Name: "Büro", URI: e.fake.URL}
	id := sessionID(t, ann("POST", "", `{"scanner_id":"p_1"}`))
	e.scan(t, e.ann, id[1:])
	e.finish(t, e.ann, id[1:])
	w := ann("GET", id+"/result", "")
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	kind, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	require.NoError(t, err)
	require.Equal(t, "attachment", kind)
	require.Equal(t, "scan-Büro-2026-12-22-0930.pdf", params["filename"])
}

func TestResultDeletedAfterGrace(t *testing.T) {
	e, ann, _, _ := newAPI(t)
	e.fake.Pages = sheets(1)
	id := sessionID(t, ann("POST", "", `{"scanner_id":"p_1"}`))
	e.scan(t, e.ann, id[1:])
	e.finish(t, e.ann, id[1:])
	require.Equal(t, 200, ann("HEAD", id+"/result", "").Code) // looking isn't downloading
	e.forward(61 * time.Second)
	e.sweep()
	first := ann("GET", id+"/result", "")
	require.Equal(t, 200, first.Code)
	e.forward(30 * time.Second)
	e.sweep()
	require.Equal(t, first.Body.Bytes(), ann("GET", id+"/result", "").Body.Bytes())
	e.forward(31 * time.Second) // counted from the first download
	e.sweep()
	require.Equal(t, 404, ann("GET", id+"/result", "").Code)
	require.NoDirExists(t, filepath.Join(e.Dir, id[1:]))

	id = sessionID(t, ann("POST", "", `{"scanner_id":"p_1"}`))
	e.scan(t, e.ann, id[1:])
	e.finish(t, e.ann, id[1:])
	e.forward(10*time.Minute + time.Second)
	e.sweep()
	require.Equal(t, 404, ann("GET", id+"/result", "").Code)
}

func TestScopeAllNeedsAdmin(t *testing.T) {
	_, ann, _, admin := newAPI(t)
	require.Equal(t, 403, ann("GET", "?scope=all", "").Code)
	require.Equal(t, 200, ann("GET", "?scope=mine", "").Code)
	w := admin("GET", "?scope=all", "")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `[]`, w.Body.String())
}

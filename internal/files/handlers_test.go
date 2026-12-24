package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
)

type upload struct {
	name string
	data []byte
}

func newAPI(t *testing.T) (*Store, http.Handler, *http.Cookie, *http.Cookie) {
	t.Helper()
	s := newBareStore(t)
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

func post(h http.Handler, c *http.Cookie, ups ...upload) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("note", "ignored")
	for _, u := range ups {
		fw, _ := mw.CreateFormFile("file", u.name)
		fw.Write(u.data)
	}
	mw.Close()
	r := httptest.NewRequest("POST", "/api/v1/files", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("X-Requested-With", "printery")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func get(h http.Handler, c *http.Cookie, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestUploadHandlerStatusCodes(t *testing.T) {
	s, h, admin, bob := newAPI(t)
	s.MaxBytes = 4096
	ok := func(name string) upload { return upload{name, fixture(t, name)} }

	w := post(h, bob, ok("one.pdf"), ok("tiny.png"))
	require.Equal(t, 201, w.Code, w.Body.String())
	var out []struct {
		ID, Name, Kind string
		Pages          int
		Size           int64
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out, 2)
	require.Equal(t, "pdf", out[0].Kind)
	require.Equal(t, "tiny.png", out[1].Name)

	for _, tc := range []struct {
		up   upload
		code int
	}{
		{upload{"big.txt", bytes.Repeat([]byte("a"), 5000)}, 413},
		{upload{"fake.pdf", fixture(t, "zip-as.pdf")}, 415},
		{upload{"empty.pdf", nil}, 415},
		{ok("encrypted.pdf"), 422},
		{upload{"cut.pdf", fixture(t, "truncated.pdf")}, 422},
	} {
		w := post(h, bob, tc.up)
		require.Equal(t, tc.code, w.Code, tc.up.name)
		require.Contains(t, w.Body.String(), tc.up.name)
	}

	// owner gets content; stranger gets 404; admin gets it too
	path := "/api/v1/files/" + out[0].ID + "/content"
	w = get(h, bob, path)
	require.Equal(t, 200, w.Code)
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "inline", w.Header().Get("Content-Disposition"))
	require.Equal(t, 200, get(h, admin, path).Code)
	// a different non-admin user
	res, _ := s.DB.Exec(`INSERT INTO users(username,password_hash,role,created_at) VALUES('eve','x','user',1)`)
	eveID, _ := res.LastInsertId()
	tok, _ := (&auth.Store{DB: s.DB}).NewSession(context.Background(), eveID)
	require.Equal(t, 404, get(h, &http.Cookie{Name: "printery_session", Value: tok}, path).Code)
	require.Equal(t, 404, get(h, bob, "/api/v1/files/nope/content").Code)
	require.Equal(t, 401, get(h, nil, path).Code)
}

func TestUploadIsAllOrNothing(t *testing.T) {
	s, h, _, bob := newAPI(t)
	w := post(h, bob, upload{"a.pdf", fixture(t, "one.pdf")}, upload{"b.pdf", fixture(t, "encrypted.pdf")})
	require.Equal(t, 422, w.Code)
	requireEmptyDir(t, s)
	var n int
	require.NoError(t, s.DB.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n))
	require.Zero(t, n)
}

func TestUploadFileCountLimit(t *testing.T) {
	s, h, _, bob := newAPI(t)
	var ups []upload
	for i := 0; i < 11; i++ {
		ups = append(ups, upload{fmt.Sprintf("%d.png", i), fixture(t, "tiny.png")})
	}
	require.Equal(t, 400, post(h, bob, ups...).Code)
	requireEmptyDir(t, s)
	require.Equal(t, 400, post(h, bob).Code, "no files")
}

func TestUploadPanicRollsBackEarlierFiles(t *testing.T) {
	s, h, _, bob := newAPI(t)
	s.Count = func(_ context.Context, p string) (int, error) {
		b, _ := os.ReadFile(p)
		if bytes.Contains(b, []byte("/Count 3")) {
			panic("boom")
		}
		return 1, nil
	}
	w := post(h, bob, upload{"a.pdf", fixture(t, "one.pdf")}, upload{"b.pdf", fixture(t, "three.pdf")})
	require.Equal(t, 422, w.Code, w.Body.String())
	requireEmptyDir(t, s)
	var n int
	require.NoError(t, s.DB.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n))
	require.Zero(t, n)
}

func TestUploadServerFailureIs500(t *testing.T) {
	s, h, _, bob := newAPI(t)
	s.ToPDF = func(context.Context, string, string) error { return errors.New("cupsfilter: not found") }
	w := post(h, bob, upload{"a.txt", fixture(t, "hello.txt")})
	require.Equal(t, 500, w.Code)
	require.Contains(t, w.Body.String(), "internal error")
	requireEmptyDir(t, s)
}

package jobs

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/ipp"
)

func TestCleanDefaults(t *testing.T) {
	noDuplex := ipp.Capabilities{Sides: []string{"one-sided"}, MaxCopies: 9}
	got := CleanDefaults(json.RawMessage(`{"sides":"two-sided-long-edge","copies":3}`), noDuplex)
	require.Equal(t, Options{Copies: 3}, got)
	require.Equal(t, Options{}, CleanDefaults(json.RawMessage(`{bad`), noDuplex))
	require.Equal(t, Options{}, CleanDefaults(nil, noDuplex))
	require.Equal(t, Options{}, CleanDefaults(json.RawMessage(`{"page_ranges":"1-2"}`), noDuplex))
}

func TestSetDefaultsAPI(t *testing.T) {
	e := newEnv(t)
	path := "/api/v1/printers/" + e.pid + "/defaults"

	w := serve(t, e, e.admin, "PUT", path, `{"sides":"two-sided-long-edge","copies":2}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	var p struct{ Defaults map[string]any }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
	require.Equal(t, "two-sided-long-edge", p.Defaults["sides"])
	got, err := e.svc.Printers.Get(t.Context(), e.pid)
	require.NoError(t, err)
	require.Equal(t, Options{Sides: "two-sided-long-edge", Copies: 2}, CleanDefaults(got.Defaults, testCaps))

	require.Equal(t, 403, serve(t, e, e.alice, "PUT", path, `{"copies":2}`).Code)
	w = serve(t, e, e.admin, "PUT", path, `{"page_ranges":"1-2"}`)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "page ranges can't be a default")
	w = serve(t, e, e.admin, "PUT", path, `{"color_mode":"monochrome"}`)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "color_mode")
	require.Equal(t, 404, serve(t, e, e.admin, "PUT", "/api/v1/printers/p_zzzzzzzz/defaults", `{}`).Code)

	w = serve(t, e, e.admin, "PUT", path, `null`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"defaults":null`)

	// no cached capabilities and the printer is off: 502, nothing saved
	_, err = e.svc.DB.Exec(`UPDATE printers SET capabilities_json = NULL`)
	require.NoError(t, err)
	e.queryErr = fmt.Errorf("%w: dial", ipp.ErrUnreachable)
	require.Equal(t, 502, serve(t, e, e.admin, "PUT", path, `{"copies":2}`).Code)
}

func testPageEnv(t *testing.T) *env {
	e := newEnv(t)
	e.svc.Files.Dir, e.svc.Files.MaxBytes = t.TempDir(), 1<<20
	return e
}

func TestTestPageAPI(t *testing.T) {
	e := testPageEnv(t)
	path := "/api/v1/printers/" + e.pid + "/test-page"
	require.Equal(t, 403, serve(t, e, e.alice, "POST", path, "").Code)
	w := serve(t, e, e.admin, "POST", path, "")
	require.Equal(t, 201, w.Code, w.Body.String())
	var js []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &js))
	require.Len(t, js, 1)
	require.Equal(t, "Test page.pdf", js[0]["file_name"])
	require.Equal(t, e.pid, e.run.calls[0][2]) // lp -d <queue>
	require.Equal(t, 404, serve(t, e, e.admin, "POST", "/api/v1/printers/p_zzzzzzzz/test-page", "").Code)
}

func TestTestPageDropsStaleDefaults(t *testing.T) {
	e := testPageEnv(t)
	require.NoError(t, e.svc.Printers.SetDefaults(t.Context(), e.pid, []byte(`{"sides":"two-sided-short-edge","copies":2}`)))
	js, err := e.svc.TestPage(t.Context(), e.admin, e.pid)
	require.NoError(t, err)
	require.Len(t, js, 1)
	call := e.run.calls[0]
	require.Contains(t, call, "-n")
	require.NotContains(t, call, "sides=two-sided-short-edge")
}

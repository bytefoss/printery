package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var routeRE = regexp.MustCompile(`"(GET|POST|PUT|PATCH|DELETE) (/api/v1/[^"]+)"`)

// routes collects every API route pattern registered in non-test Go source.
func routes(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, m := range routeRE.FindAllStringSubmatch(string(b), -1) {
				out[m[1]+" "+m[2]] = true
			}
			return nil
		})
		require.NoError(t, err)
	}
	return out
}

func TestOpenAPICoversRoutes(t *testing.T) {
	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(openapiJSON, &doc))
	require.Equal(t, "3.1.0", doc.OpenAPI)
	documented := map[string]bool{}
	for path, ops := range doc.Paths {
		for method := range ops {
			if method == "parameters" {
				continue
			}
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}
	registered := routes(t)
	require.Contains(t, registered, "GET /api/v1/openapi.json")
	for r := range registered {
		require.True(t, documented[r], "route %s is missing from openapi.json", r)
	}
	for r := range documented {
		require.True(t, registered[r], "openapi.json documents %s, which no handler registers", r)
	}
}

func TestOpenAPIServed(t *testing.T) {
	_, h := guarded(t, Deps{})
	adminCookie(t, h)
	w := get(h, "/api/v1/openapi.json")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	require.True(t, json.Valid(w.Body.Bytes()))
}

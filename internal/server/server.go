// Package server builds the HTTP handler tree.
package server

import (
	_ "embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/httpapi"
)

//go:embed openapi.json
var openapiJSON []byte

type Deps struct {
	Auth   *auth.Store
	Policy *clientip.Policy
	// BypassUser is the account trusted-network requests act as (see auth.Middleware).
	BypassUser string
	Healthy    func() error
	Mount      func(mux *http.ServeMux, mw *auth.Middleware) // registers further /api/v1 routes
	Web        fs.FS                                         // nil = no SPA routes
}

func New(d Deps) http.Handler {
	mw := &auth.Middleware{Store: d.Auth, Policy: d.Policy, BypassUser: d.BypassUser}
	api := http.NewServeMux()
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpapi.WriteError(w, http.StatusNotFound, "not found")
	})
	api.HandleFunc("GET /api/v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(openapiJSON)
	})
	(&auth.Handlers{Store: d.Auth, Limiter: auth.NewLimiter(), Policy: d.Policy}).Register(api, mw)
	if d.Mount != nil {
		d.Mount(api, mw)
	}

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if d.Healthy != nil {
			if err := d.Healthy(); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
		}
		w.Write([]byte("ok"))
	})
	root.Handle("/api/", mw.Gate(mw.Session(api)))
	if d.Web != nil {
		root.Handle("/", spa(d.Web))
		// The service worker answers this one; a browser without it lands here, and the file is lost.
		root.HandleFunc("POST /share-target", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/#/print?share=failed", http.StatusSeeOther)
		})
	}
	return secure(root)
}

// secure forbids framing (clickjacking) and MIME sniffing. No script-src CSP on purpose: it could break the SPA.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// The OS table can map .mjs to text/plain (Windows does); with nosniff that breaks the pdf.js worker.
func init() {
	_ = mime.AddExtensionType(".mjs", "text/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// spa serves static files, falling back to index.html for client-side routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; p != "/" {
			assets := p == "/assets" || strings.HasPrefix(p, "/assets/")
			f, err := web.Open(p[1:])
			isDir := false
			if err == nil {
				if st, e := f.Stat(); e == nil {
					isDir = st.IsDir()
				}
				f.Close()
			}
			switch {
			case assets && (err != nil || isDir), err != nil && path.Ext(p) != "":
				http.NotFound(w, r) // missing files and asset dirs are not client routes
				return
			case err != nil:
				r.URL.Path = "/"
			case p == "/sw.js":
				w.Header().Set("Cache-Control", "no-cache") // a stale worker would keep serving the old app
			}
		}
		files.ServeHTTP(w, r)
	})
}

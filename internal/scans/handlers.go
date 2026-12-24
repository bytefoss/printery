package scans

import (
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/httpapi"
	"github.com/bytefoss/printery/internal/printers"
)

type Handlers struct{ S *Service }

func (h *Handlers) Register(mux *http.ServeMux, mw *auth.Middleware) {
	user := func(f func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return mw.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, _ := auth.UserFrom(r.Context())
			f(w, r, u)
		}))
	}
	mux.Handle("GET /api/v1/scans", user(h.log))
	mux.Handle("POST /api/v1/scans", user(h.start))
	mux.Handle("GET /api/v1/scans/{id}", user(h.get))
	mux.Handle("DELETE /api/v1/scans/{id}", user(h.cancel))
	mux.Handle("POST /api/v1/scans/{id}/pages", user(h.scan))
	mux.Handle("GET /api/v1/scans/{id}/pages/{page}", user(h.page))
	mux.Handle("DELETE /api/v1/scans/{id}/pages/{page}", user(h.removePage))
	mux.Handle("POST /api/v1/scans/{id}/finish", user(h.finish))
	mux.Handle("GET /api/v1/scans/{id}/result", user(h.result))
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, printers.ErrNotFound):
		httpapi.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInUse), errors.Is(err, ErrWorking), errors.Is(err, ErrFinished):
		httpapi.WriteError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrNoPages), errors.Is(err, ErrFormat), errors.Is(err, escl.ErrUnsupported):
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errLimit):
		httpapi.WriteError(w, http.StatusBadRequest, message(err))
	case errors.Is(err, escl.ErrBusy):
		httpapi.WriteError(w, http.StatusConflict, message(err))
	case errors.Is(err, escl.ErrUnreachable):
		slog.Warn("scanner unreachable", "err", err)
		httpapi.WriteError(w, http.StatusBadGateway, message(err))
	default:
		slog.Error("scans", "err", err)
		httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func (h *Handlers) log(w http.ResponseWriter, r *http.Request, u auth.User) {
	all := r.URL.Query().Get("scope") == "all"
	if all && !u.IsAdmin() {
		httpapi.WriteError(w, http.StatusForbidden, "admin only")
		return
	}
	out, err := h.S.Log(r.Context(), u.ID, all)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
}

func (h *Handlers) start(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in struct {
		ScannerID string `json:"scanner_id"`
	}
	if err := httpapi.DecodeJSON(r, &in); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "scanner_id is required")
		return
	}
	x, created, err := h.S.Start(r.Context(), u, auth.ViaFrom(r.Context()) == auth.ViaBypass, in.ScannerID)
	if err != nil {
		fail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpapi.WriteJSON(w, status, x)
}

// reply answers with the session as it is now.
func (h *Handlers) reply(w http.ResponseWriter, r *http.Request, u auth.User, status int) {
	x, err := h.S.Get(u, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, status, x)
}

func (h *Handlers) get(w http.ResponseWriter, r *http.Request, u auth.User) {
	h.reply(w, r, u, http.StatusOK)
}

func (h *Handlers) cancel(w http.ResponseWriter, r *http.Request, u auth.User) {
	if err := h.S.Cancel(u, r.PathValue("id")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) scan(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in escl.Settings
	if err := httpapi.DecodeJSON(r, &in); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "source, color, resolution and size are required")
		return
	}
	if err := h.S.Scan(r.Context(), u, r.PathValue("id"), in); err != nil {
		fail(w, err)
		return
	}
	h.reply(w, r, u, http.StatusAccepted)
}

func (h *Handlers) page(w http.ResponseWriter, r *http.Request, u auth.User) {
	n, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		fail(w, ErrNotFound)
		return
	}
	p, err := h.S.PageFile(u, r.PathValue("id"), n)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	serveFile(w, r, p)
}

// serveFile sends a file that must not outlive its session in any cache.
func serveFile(w http.ResponseWriter, r *http.Request, p string) (size int64) {
	f, err := os.Open(p)
	if err != nil {
		w.Header().Del("Content-Disposition")
		fail(w, ErrNotFound)
		return 0
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
	return size
}

func (h *Handlers) removePage(w http.ResponseWriter, r *http.Request, u auth.User) {
	n, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		fail(w, ErrNotFound)
		return
	}
	if err := h.S.RemovePage(u, r.PathValue("id"), n); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) finish(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in struct{ Format string }
	if err := httpapi.DecodeJSON(r, &in); err != nil {
		fail(w, ErrFormat)
		return
	}
	if err := h.S.Finish(u, r.PathValue("id"), in.Format); err != nil {
		fail(w, err)
		return
	}
	h.reply(w, r, u, http.StatusAccepted)
}

func (h *Handlers) result(w http.ResponseWriter, r *http.Request, u auth.User) {
	p, name, err := h.S.Result(u, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", map[string]string{
		".pdf": "application/pdf", ".jpg": "image/jpeg", ".png": "image/png", ".zip": "application/zip",
	}[path.Ext(name)])
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c := &counting{ResponseWriter: w}
	// Only a whole file counts: a cut-off or partial request must not start the clock.
	if size := serveFile(c, r, p); size > 0 && c.n >= size {
		h.S.Downloaded(r.PathValue("id"))
	}
}

// counting counts the body bytes that were sent.
type counting struct {
	http.ResponseWriter
	n int64
}

func (c *counting) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

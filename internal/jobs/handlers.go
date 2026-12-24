package jobs

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/files"
	"github.com/bytefoss/printery/internal/httpapi"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/printers"
)

type Handlers struct{ S *Service }

func (h *Handlers) Register(mux *http.ServeMux, mw *auth.Middleware) {
	user := func(f http.HandlerFunc) http.Handler { return mw.RequireUser(f) }
	mux.Handle("POST /api/v1/jobs", user(h.submit))
	mux.Handle("GET /api/v1/jobs", user(h.list))
	mux.Handle("GET /api/v1/jobs/events", user(h.S.Hub.events))
	mux.Handle("POST /api/v1/jobs/{id}/cancel", user(h.cancel))
	mux.Handle("POST /api/v1/jobs/{id}/reprint", user(h.reprint))
	mux.Handle("PUT /api/v1/printers/{id}/defaults", mw.RequireAdmin(http.HandlerFunc(h.setDefaults)))
	mux.Handle("POST /api/v1/printers/{id}/test-page", mw.RequireAdmin(http.HandlerFunc(h.testPage)))
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnsupportedOption), errors.Is(err, ErrBadRange), errors.Is(err, ErrNoFiles):
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound), errors.Is(err, printers.ErrNotFound), errors.Is(err, files.ErrNotFound):
		httpapi.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrQuota):
		httpapi.WriteError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrNotCancellable):
		httpapi.WriteError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrFileGone), errors.Is(err, ErrPrinterGone):
		httpapi.WriteError(w, http.StatusGone, err.Error())
	case errors.Is(err, ErrUnreachable), errors.Is(err, ipp.ErrUnreachable):
		httpapi.WriteError(w, http.StatusBadGateway, ErrUnreachable.Error())
	default:
		slog.Error("jobs", "err", err)
		httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func (h *Handlers) submit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		PrinterID string   `json:"printer_id"`
		FileIDs   []string `json:"file_ids"`
		Options   Options  `json:"options"`
	}
	if err := httpapi.DecodeJSON(r, &req); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	js, err := h.S.Submit(r.Context(), u, req.PrinterID, req.FileIDs, req.Options)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, js)
}

func (h *Handlers) list(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var before int64
	if s := r.URL.Query().Get("before"); s != "" {
		var err error
		if before, err = strconv.ParseInt(s, 10, 64); err != nil || before < 0 {
			httpapi.WriteError(w, http.StatusBadRequest, "before must be a job id")
			return
		}
	}
	js, err := h.S.List(r.Context(), u, r.URL.Query().Get("scope") == "all", defaultLimit, before)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, js)
}

func jobID(r *http.Request) (int64, error) { return strconv.ParseInt(r.PathValue("id"), 10, 64) }

func (h *Handlers) cancel(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := jobID(r)
	if err == nil {
		err = h.S.Cancel(r.Context(), u, id)
	} else {
		err = ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) reprint(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := jobID(r)
	if err != nil {
		fail(w, ErrNotFound)
		return
	}
	js, err := h.S.Reprint(r.Context(), u, id)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, js)
}

func (h *Handlers) testPage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	js, err := h.S.TestPage(r.Context(), u, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, js)
}

// setDefaults validates an admin's default options against the printer before storing them.
func (h *Handlers) setDefaults(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in *Options
	if err := httpapi.DecodeJSON(r, &in); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	p, err := h.S.Printers.Get(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	var raw []byte
	if in != nil {
		if in.PageRanges != "" {
			httpapi.WriteError(w, http.StatusBadRequest, "page ranges can't be a default")
			return
		}
		caps, err := h.S.capabilities(r.Context(), p)
		if err != nil {
			fail(w, err)
			return
		}
		if err := Validate(*in, caps, 1); err != nil {
			fail(w, err)
			return
		}
		if raw, err = json.Marshal(in); err != nil {
			fail(w, err)
			return
		}
	}
	if err := h.S.Printers.SetDefaults(r.Context(), id, raw); err != nil {
		fail(w, err)
		return
	}
	if p, err = h.S.Printers.Get(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, p)
}

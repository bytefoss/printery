package printers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/httpapi"
	"github.com/bytefoss/printery/internal/ipp"
)

type Handlers struct{ S *Service }

func (h *Handlers) Register(mux *http.ServeMux, mw *auth.Middleware) {
	user := func(f http.HandlerFunc) http.Handler { return mw.RequireUser(f) }
	admin := func(f http.HandlerFunc) http.Handler { return mw.RequireAdmin(f) }
	mux.Handle("GET /api/v1/printers", user(h.list))
	mux.Handle("GET /api/v1/printers/{id}", user(h.get))
	mux.Handle("GET /api/v1/printers/{id}/status", user(h.status))
	mux.Handle("GET /api/v1/discovery", user(h.discover))
	mux.Handle("POST /api/v1/printers/probe", admin(h.probe))
	mux.Handle("POST /api/v1/printers", admin(h.add))
	mux.Handle("PATCH /api/v1/printers/{id}", admin(h.rename))
	mux.Handle("DELETE /api/v1/printers/{id}", admin(h.remove))
	mux.Handle("POST /api/v1/printers/{id}/capabilities/refresh", admin(h.refresh))
	mux.Handle("POST /api/v1/printers/{id}/ppd", admin(h.setPPD))
	mux.Handle("DELETE /api/v1/printers/{id}/ppd", admin(h.clearPPD))
	mux.Handle("PUT /api/v1/printers/{id}/airprint", admin(h.setAirPrint))
	mux.Handle("GET /api/v1/scanners", user(h.scanners))
	mux.Handle("GET /api/v1/scanners/{id}/capabilities", user(h.scannerCapabilities))
	mux.Handle("POST /api/v1/scanners/probe", admin(h.probeScanner))
	mux.Handle("POST /api/v1/scanners", admin(h.addScanner))
	mux.Handle("PATCH /api/v1/scanners/{id}", admin(h.rename))
	mux.Handle("DELETE /api/v1/scanners/{id}", admin(h.remove))
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ipp.ErrUnreachable), errors.Is(err, escl.ErrUnreachable):
		slog.Warn("printers", "err", err) // the UI shows a generic message; keep the real cause in the logs
		httpapi.WriteError(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, ErrDuplicate), errors.Is(err, escl.ErrBusy), errors.Is(err, ErrSharePort):
		httpapi.WriteError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrNotFound):
		httpapi.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrBadName), errors.Is(err, ErrBadURI), errors.Is(err, escl.ErrBadURI), errors.Is(err, ErrBadPPD), errors.Is(err, ErrPPDRejected), errors.Is(err, ErrNeedsDriver):
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error("printers", "err", err)
		httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func (h *Handlers) list(w http.ResponseWriter, r *http.Request) {
	ps, err := h.S.List(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, ps)
}

func (h *Handlers) get(w http.ResponseWriter, r *http.Request) {
	p, err := h.S.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, p)
}

func (h *Handlers) setPPD(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPPD+1<<20)
	f, _, err := r.FormFile("ppd")
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "upload the driver as multipart field ppd")
		return
	}
	defer f.Close()
	h.afterChange(w, r, h.S.SetPPD(r.Context(), r.PathValue("id"), f))
}

func (h *Handlers) clearPPD(w http.ResponseWriter, r *http.Request) {
	h.afterChange(w, r, h.S.ClearPPD(r.Context(), r.PathValue("id")))
}

func (h *Handlers) setAirPrint(w http.ResponseWriter, r *http.Request) {
	var in struct{ Enabled *bool }
	if err := httpapi.DecodeJSON(r, &in); err != nil || in.Enabled == nil {
		httpapi.WriteError(w, http.StatusBadRequest, "enabled must be true or false")
		return
	}
	h.afterChange(w, r, h.S.SetAirPrint(r.Context(), r.PathValue("id"), *in.Enabled))
}

// afterChange answers with the changed printer.
func (h *Handlers) afterChange(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	h.get(w, r)
}

// status never fails for an unreachable printer: "offline" is a state the page shows.
func (h *Handlers) status(w http.ResponseWriter, r *http.Request) {
	st, err := h.S.Status(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, ipp.ErrUnreachable):
		st = ipp.Status{State: "offline", Reasons: []ipp.Reason{}, Markers: []ipp.Marker{}}
	case errors.Is(err, ErrNotFound):
		fail(w, err)
		return
	case err != nil:
		slog.Warn("printer status", "err", err)
		httpapi.WriteError(w, http.StatusBadGateway, "couldn't read the printer's status")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, st)
}

func (h *Handlers) discover(w http.ResponseWriter, r *http.Request) {
	d, err := h.S.Discover(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, d)
}

func (h *Handlers) probe(w http.ResponseWriter, r *http.Request) {
	var in struct{ Host string }
	if err := httpapi.DecodeJSON(r, &in); err != nil || strings.TrimSpace(in.Host) == "" {
		httpapi.WriteError(w, http.StatusBadRequest, "host is required")
		return
	}
	in.Host = strings.TrimSpace(in.Host)
	if strings.Contains(in.Host, "://") && ValidateURI(in.Host) != nil {
		fail(w, ErrBadURI)
		return
	}
	uri, caps, err := ipp.ProbeHost(r.Context(), in.Host, h.S.Query)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"uri": uri, "capabilities": caps})
}

func (h *Handlers) add(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name, URI string
		ScanURI   string `json:"scan_uri"`
	}
	var ppd io.Reader
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") { // with a vendor PPD
		r.Body = http.MaxBytesReader(w, r.Body, maxPPD+1<<20)
		f, _, err := r.FormFile("ppd")
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "upload the driver as multipart field ppd")
			return
		}
		defer f.Close()
		in.Name, in.URI, in.ScanURI, ppd = r.FormValue("name"), r.FormValue("uri"), r.FormValue("scan_uri"), f
	} else if err := httpapi.DecodeJSON(r, &in); err != nil {
		in.URI = ""
	}
	if in.URI == "" {
		httpapi.WriteError(w, http.StatusBadRequest, "name and uri are required")
		return
	}
	p, err := h.S.AddWithPPD(r.Context(), in.Name, in.URI, ppd)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if errors.Is(err, ErrDuplicate) && p.ID != "" && ppd == nil {
		// Adding it again gives it the scanner that didn't answer, or wasn't looked for, the first time.
		if _, serr := h.S.Scanner(ctx, p.ID); errors.Is(serr, ErrNotFound) {
			h.S.LinkScanner(ctx, p.ID, in.ScanURI) // checked by the lookup below
			if _, serr = h.S.Scanner(ctx, p.ID); serr == nil {
				httpapi.WriteJSON(w, http.StatusOK, p)
				return
			}
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	// Many printers scan too. One that doesn't is still added.
	if err := h.S.LinkScanner(ctx, p.ID, in.ScanURI); err != nil {
		slog.Info("no scanner on the new printer", "id", p.ID, "err", err)
	}
	httpapi.WriteJSON(w, http.StatusCreated, p)
}

func (h *Handlers) scanners(w http.ResponseWriter, r *http.Request) {
	out, err := h.S.Scanners(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
}

// scannerCapabilities asks the scanner itself: scanning needs it on anyway, so nothing is cached.
func (h *Handlers) scannerCapabilities(w http.ResponseWriter, r *http.Request) {
	sc, err := h.S.Scanner(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	caps, err := h.S.Scan.Capabilities(r.Context(), sc.URI)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, caps)
}

func (h *Handlers) probeScanner(w http.ResponseWriter, r *http.Request) {
	var in struct{ Host string }
	if err := httpapi.DecodeJSON(r, &in); err != nil || strings.TrimSpace(in.Host) == "" {
		httpapi.WriteError(w, http.StatusBadRequest, "host is required")
		return
	}
	uri, caps, err := h.S.Scan.Probe(r.Context(), in.Host)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"uri": uri, "capabilities": caps})
}

func (h *Handlers) addScanner(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, URI string }
	if err := httpapi.DecodeJSON(r, &in); err != nil || in.URI == "" {
		httpapi.WriteError(w, http.StatusBadRequest, "name and uri are required")
		return
	}
	sc, err := h.S.AddScanner(r.Context(), in.Name, in.URI)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, sc)
}

func (h *Handlers) rename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := httpapi.DecodeJSON(r, &in); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := h.S.Rename(r.Context(), r.PathValue("id"), in.Name); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.S.Remove(r.Context(), r.PathValue("id")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) refresh(w http.ResponseWriter, r *http.Request) {
	caps, err := h.S.RefreshCapabilities(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, caps)
}

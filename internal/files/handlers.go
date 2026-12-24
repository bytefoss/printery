package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/httpapi"
)

const maxFilesPerRequest = 10

type Handlers struct{ S *Store }

func (h *Handlers) Register(mux *http.ServeMux, mw *auth.Middleware) {
	mux.Handle("POST /api/v1/files", mw.RequireUser(http.HandlerFunc(h.upload)))
	mux.Handle("GET /api/v1/files/{id}/content", mw.RequireUser(http.HandlerFunc(h.content)))
}

type item struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  Kind   `json:"kind"`
	Pages int    `json:"pages"`
	Size  int64  `json:"size"`
}

func (h *Handlers) upload(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, h.S.MaxBytes*maxFilesPerRequest+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "expected a multipart/form-data upload")
		return
	}
	// The request context may be cancelled mid-failure; roll back regardless.
	var saved []item
	rollback := func() {
		for _, it := range saved {
			if err := h.S.Remove(context.WithoutCancel(r.Context()), it.ID); err != nil {
				slog.Error("files rollback", "id", it.ID, "err", err)
			}
		}
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			rollback()
			h.fail(w, "upload", err, true)
			return
		}
		if p.FormName() != "file" || p.FileName() == "" {
			continue
		}
		if len(saved) == maxFilesPerRequest {
			rollback()
			httpapi.WriteError(w, http.StatusBadRequest, fmt.Sprintf("at most %d files per upload", maxFilesPerRequest))
			return
		}
		pr := &errReader{r: p}
		f, err := h.S.Save(r.Context(), u.ID, p.FileName(), pr)
		if err != nil {
			rollback()
			h.fail(w, cleanName(p.FileName()), err, pr.err != nil && errors.Is(err, pr.err))
			return
		}
		saved = append(saved, item{f.ID, f.OriginalName, f.Kind, f.Pages, f.Size})
	}
	if len(saved) == 0 {
		httpapi.WriteError(w, http.StatusBadRequest, "no files in upload")
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, saved)
}

// errReader remembers a failure of the request body, to tell it from a server-side failure.
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF {
		e.err = err
	}
	return n, err
}

// fail maps err to a status; clientBody means the request body itself was bad.
func (h *Handlers) fail(w http.ResponseWriter, name string, err error, clientBody bool) {
	var mbe *http.MaxBytesError
	switch {
	case errors.Is(err, ErrTooLarge) || errors.As(err, &mbe):
		httpapi.WriteError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s: file is too large (limit %d MB per file)", name, h.S.MaxBytes>>20))
	case errors.Is(err, ErrConvert):
		slog.Warn("office conversion", "file", name, "err", err)
		httpapi.WriteError(w, http.StatusUnprocessableEntity, fmt.Sprintf("couldn't convert %s to PDF", name))
	case errors.Is(err, ErrEmpty), errors.Is(err, ErrUnsupported), errors.Is(err, ErrNeedsFull):
		httpapi.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("%s: %s", name, err))
	case errors.Is(err, ErrEncrypted), errors.Is(err, ErrCorrupt), errors.Is(err, ErrTooSlow):
		httpapi.WriteError(w, http.StatusUnprocessableEntity, fmt.Sprintf("%s: %s", name, err))
	case clientBody:
		httpapi.WriteError(w, http.StatusBadRequest, fmt.Sprintf("%s: upload was malformed or interrupted", name))
	default:
		slog.Error("files upload", "file", name, "err", err)
		httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func (h *Handlers) content(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := h.S.Get(r.Context(), r.PathValue("id"))
	if err != nil || (f.UserID != u.ID && !u.IsAdmin()) {
		httpapi.WriteError(w, http.StatusNotFound, "file not found")
		return
	}
	fh, err := os.Open(f.PrintPath)
	if err != nil {
		httpapi.WriteError(w, http.StatusNotFound, "file not found")
		return
	}
	defer fh.Close()
	ct := map[Kind]string{KindJPEG: "image/jpeg", KindPNG: "image/png"}[f.Kind]
	if ct == "" {
		ct = "application/pdf" // PDFs and text (converted to PDF)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	http.ServeContent(w, r, "", time.Time{}, fh)
}

package users

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/httpapi"
)

type Handlers struct{ S *Service }

func (h *Handlers) Register(mux *http.ServeMux, mw *auth.Middleware) {
	login := func(f http.HandlerFunc) http.Handler { return mw.RequireLogin(f) }
	admin := func(f http.HandlerFunc) http.Handler { return mw.RequireAdmin(f) }
	mux.Handle("GET /api/v1/me", mw.RequireUser(http.HandlerFunc(h.me)))
	mux.Handle("POST /api/v1/me/password", login(h.password))
	mux.Handle("GET /api/v1/tokens", login(h.listTokens))
	mux.Handle("POST /api/v1/tokens", login(h.createToken))
	mux.Handle("DELETE /api/v1/tokens/{id}", login(h.deleteToken))
	mux.Handle("GET /api/v1/users", admin(h.list))
	mux.Handle("POST /api/v1/users", admin(h.create))
	mux.Handle("PATCH /api/v1/users/{id}", admin(h.update))
	mux.Handle("DELETE /api/v1/users/{id}", admin(h.delete))
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidUsername), errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrBadRole),
		errors.Is(err, auth.ErrBadQuota), errors.Is(err, auth.ErrTokenName), errors.Is(err, auth.ErrGuestNoPassword),
		errors.Is(err, ErrGuestAdmin):
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrNoUser), errors.Is(err, auth.ErrNoToken):
		httpapi.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, auth.ErrUsernameTaken), errors.Is(err, ErrLastAdmin), errors.Is(err, ErrGuestDelete):
		httpapi.WriteError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("users", "err", err)
		httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}

func (h *Handlers) me(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var limit *int
	used := 0
	if h.S.Quota != nil {
		var err error
		if limit, used, err = h.S.Quota(r.Context(), u); err != nil {
			fail(w, err)
			return
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"user":     auth.UserJSON(u),
		"bypassed": auth.ViaFrom(r.Context()) == auth.ViaBypass,
		"quota":    map[string]any{"limit": limit, "used": used},
		"features": map[string]any{"office": h.S.Office},
	})
}

func (h *Handlers) password(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := httpapi.DecodeJSON(r, &req); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// shortcut: no backoff on wrong current passwords; it needs a signed-in session already.
	if _, err := h.S.Auth.Authenticate(r.Context(), u.Username, req.Current); errors.Is(err, auth.ErrBadCredentials) {
		httpapi.WriteError(w, http.StatusForbidden, "current password is wrong")
		return
	} else if err != nil {
		fail(w, err)
		return
	}
	if err := h.S.Auth.SetPassword(r.Context(), u.ID, req.New); err != nil {
		fail(w, err)
		return
	}
	if err := h.S.Auth.DeleteOtherSessions(r.Context(), u.ID, auth.SessionToken(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) listTokens(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	ts, err := h.S.Auth.ListAPITokens(r.Context(), u.ID)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, ts)
}

func (h *Handlers) createToken(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Name string `json:"name"`
	}
	if err := httpapi.DecodeJSON(r, &req); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	t, plain, err := h.S.Auth.NewAPIToken(r.Context(), u.ID, req.Name)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, struct {
		auth.APIToken
		Token string `json:"token"`
	}{t, plain})
}

func (h *Handlers) deleteToken(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, ok := pathID(r)
	if !ok {
		fail(w, auth.ErrNoToken)
		return
	}
	if err := h.S.Auth.DeleteAPIToken(r.Context(), u.ID, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) list(w http.ResponseWriter, r *http.Request) {
	rows, err := h.S.List(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, rows)
}

func (h *Handlers) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
		Quota    *int   `json:"monthly_page_quota"`
	}
	if err := httpapi.DecodeJSON(r, &req); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := h.S.Auth.CreateUser(r.Context(), req.Username, req.Password, req.Role, req.Quota)
	if err != nil {
		fail(w, err)
		return
	}
	row, err := h.S.Get(r.Context(), u.ID)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, row)
}

func (h *Handlers) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, auth.ErrNoUser)
		return
	}
	var p Patch
	if err := httpapi.DecodeJSON(r, &p); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	row, err := h.S.Update(r.Context(), id, p)
	if err != nil {
		fail(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, row)
}

func (h *Handlers) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, auth.ErrNoUser)
		return
	}
	if err := h.S.Delete(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

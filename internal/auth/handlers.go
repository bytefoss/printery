package auth

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/httpapi"
)

type Handlers struct {
	Store   *Store
	Limiter *Limiter
	Policy  *clientip.Policy
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// UserJSON is how a user appears in API responses.
func UserJSON(u User) map[string]any {
	return map[string]any{"id": u.ID, "username": u.Username, "role": u.Role, "isGuest": u.IsGuest}
}

func (h *Handlers) Register(mux *http.ServeMux, mw *Middleware) {
	mux.HandleFunc("GET /api/v1/setup/status", h.setupStatus)
	mux.HandleFunc("POST /api/v1/setup", h.setup)
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/logout", h.logout)
}

func internalError(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
}

func (h *Handlers) startSession(w http.ResponseWriter, r *http.Request, u User, status int) {
	token, err := h.Store.NewSession(r.Context(), u.ID)
	if err != nil {
		internalError(w, "new session", err)
		return
	}
	setCookie(w, r, h.Policy, token, int(h.Store.ttl().Seconds()))
	httpapi.WriteJSON(w, status, map[string]any{"user": UserJSON(u)})
}

func (h *Handlers) setupStatus(w http.ResponseWriter, r *http.Request) {
	needed, err := h.Store.SetupNeeded(r.Context())
	if err != nil {
		internalError(w, "setup status", err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]bool{"needed": needed})
}

func (h *Handlers) setup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := httpapi.DecodeJSON(r, &c); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := h.Store.CreateFirstAdmin(r.Context(), c.Username, c.Password)
	switch {
	case errors.Is(err, ErrSetupDone):
		httpapi.WriteError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrInvalidUsername), errors.Is(err, ErrWeakPassword):
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		internalError(w, "create admin", err)
	default:
		h.startSession(w, r, u, http.StatusCreated)
	}
}

func (h *Handlers) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := httpapi.DecodeJSON(r, &c); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	now := h.Store.now()
	name := strings.ToLower(c.Username)
	if len(name) > 64 { // bound the limiter key; no valid username is longer
		name = name[:64]
	}
	keys := []string{"ip:" + h.Policy.ClientIP(r).String(), "user:" + name}
	var wait time.Duration
	var held []string
	for _, k := range keys {
		if wait = h.Limiter.Begin(k, now); wait > 0 {
			break
		}
		held = append(held, k)
	}
	if wait > 0 {
		for _, k := range held {
			h.Limiter.Release(k)
		}
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
		return
	}
	u, err := h.Store.Authenticate(r.Context(), c.Username, c.Password)
	if errors.Is(err, ErrBadCredentials) {
		for _, k := range keys {
			h.Limiter.Fail(k, now)
		}
		httpapi.WriteError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if err != nil {
		for _, k := range keys {
			h.Limiter.Release(k)
		}
		internalError(w, "authenticate", err)
		return
	}
	for _, k := range keys {
		h.Limiter.Reset(k)
	}
	h.startSession(w, r, u, http.StatusOK)
}

func (h *Handlers) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := h.Store.DeleteSession(r.Context(), c.Value); err != nil {
			internalError(w, "delete session", err)
			return
		}
	}
	setCookie(w, r, h.Policy, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

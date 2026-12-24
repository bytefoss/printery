package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/httpapi"
)

const cookieName = "printery_session"

type ctxKey struct{}
type viaKey struct{}

// Via says how a request's user was authenticated.
type Via int

const (
	ViaCookie Via = iota + 1
	ViaToken
	ViaBypass // trusted network, no login
)

// Middleware loads the session user and guards routes. Use it by pointer.
type Middleware struct {
	Store  *Store
	Policy *clientip.Policy
	// BypassUser is the username trusted-network requests act as; empty = no bypass.
	BypassUser string
	setupDone  atomic.Bool
	warnOnce   sync.Once
}

func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}

// ViaFrom is how the request's user was authenticated; 0 when there is none.
func ViaFrom(ctx context.Context) Via {
	v, _ := ctx.Value(viaKey{}).(Via)
	return v
}

func withUser(r *http.Request, u User, v Via) *http.Request {
	ctx := context.WithValue(context.WithValue(r.Context(), ctxKey{}, u), viaKey{}, v)
	return r.WithContext(ctx)
}

// bypassUser resolves the trusted-network account; it must be a user-role account.
func (m *Middleware) bypassUser(r *http.Request) (User, bool) {
	if m.BypassUser == "" || !m.Policy.Bypass(r) {
		return User{}, false
	}
	u, err := m.Store.UserByName(r.Context(), m.BypassUser)
	if err != nil || u.Role != "user" {
		m.warnOnce.Do(func() {
			slog.Warn("trusted-network user is missing or not a user-role account", "user", m.BypassUser, "err", err)
		})
		return User{}, false
	}
	return u, true
}

func setCookie(w http.ResponseWriter, r *http.Request, p *clientip.Policy, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.HTTPS(r),
	})
}

// Gate answers 409 for every route except setup/* until the first admin exists.
func (m *Middleware) Gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.setupDone.Load() && r.URL.Path != "/api/v1/setup" && r.URL.Path != "/api/v1/setup/status" {
			needed, err := m.Store.SetupNeeded(r.Context())
			if err != nil {
				slog.Error("setup check", "err", err)
				httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if needed {
				httpapi.WriteError(w, http.StatusConflict, "setup required")
				return
			}
			m.setupDone.Store(true)
		}
		next.ServeHTTP(w, r)
	})
}

// Session puts the cookie's user in the context. Every state-changing request needs the
// X-Requested-With header (setup and login included): a cross-site form cannot set it.
func (m *Middleware) Session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A bearer token is the whole story: no cookie, no CSRF header (a cross-site form can't set it).
		if scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
			u, err := m.Store.UserForAPIToken(r.Context(), strings.TrimSpace(tok))
			switch {
			case errors.Is(err, ErrNoSession):
				httpapi.WriteError(w, http.StatusUnauthorized, "invalid API token")
			case err != nil:
				slog.Error("token lookup", "err", err)
				httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
			default:
				next.ServeHTTP(w, withUser(r, u, ViaToken))
			}
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Requested-With") != "printery" {
				httpapi.WriteError(w, http.StatusForbidden, "missing X-Requested-With header")
				return
			}
		}
		if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
			u, extended, err := m.Store.UserForToken(r.Context(), c.Value)
			switch {
			case err == nil:
				// Keep the browser cookie in step with the sliding server-side expiry. Only on an
				// extension: a late response would otherwise undo a logout or a newer login.
				if extended {
					setCookie(w, r, m.Policy, c.Value, int(m.Store.ttl().Seconds()))
				}
				r = withUser(r, u, ViaCookie)
			case !errors.Is(err, ErrNoSession):
				slog.Error("session lookup", "err", err)
				httpapi.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
		}
		if _, ok := UserFrom(r.Context()); !ok {
			if u, ok := m.bypassUser(r); ok {
				r = withUser(r, u, ViaBypass)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Middleware) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFrom(r.Context()); !ok {
			httpapi.WriteError(w, http.StatusUnauthorized, "login required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireLogin is RequireUser without the trusted-network bypass: a real login or token.
func (m *Middleware) RequireLogin(next http.Handler) http.Handler {
	return m.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ViaFrom(r.Context()) == ViaBypass {
			httpapi.WriteError(w, http.StatusUnauthorized, "log in to do this")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (m *Middleware) RequireAdmin(next http.Handler) http.Handler {
	return m.RequireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := UserFrom(r.Context()); !u.IsAdmin() {
			httpapi.WriteError(w, http.StatusForbidden, "admin only")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// SessionToken is the request's session cookie value, or "" (token and bypass requests have none).
func SessionToken(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

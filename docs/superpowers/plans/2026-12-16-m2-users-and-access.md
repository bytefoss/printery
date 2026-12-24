# OnlinePrinter Milestone 2 ("Users and access") Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The admin can add people, give them roles and monthly page quotas. Everyone can change their password and create API tokens. Trusted home networks can print without logging in, and a request that came through a tunnel never counts as one of them. The app works correctly behind a reverse proxy, and it can serve HTTPS itself.

**Architecture:** A new `internal/clientip` package holds a `Policy`. The policy decides the real client IP (trusted proxies, `X-Forwarded-For`), whether a request is HTTPS, and whether it may skip login. `auth.Middleware` resolves the user in this order: bearer token, then session cookie, then the trusted-network bypass. It records which of the three applied. A new `internal/users` package owns the account HTTP API (`/me`, `/me/password`, `/tokens`, `/users`). `/me` moves there from `auth`, because it now reports quota, and quota is computed from the `jobs` table. Quota is enforced inside `jobs.Service.Submit`, before the first `lp`. A hand-written OpenAPI document is embedded and served. A test keeps it in step with the registered routes.

**Tech Stack:** Go ≥ 1.24 stdlib (`net/netip`, `crypto/tls`, `time/tzdata`), the existing `modernc.org/sqlite` and argon2. Svelte 5 + Vitest. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-14-onlineprinter-design.md` (sections 6.3, 6.5 quota, 6.10, 6.11 TLS, 7). The roadmap row comes from `docs/superpowers/plans/2026-12-14-m1-print-from-phone.md`.

## Global Constraints

- New env vars (spec section 7):
  - `TRUSTED_NETWORKS`: CIDR list, comma-separated, empty by default.
  - `TRUSTED_NETWORKS_USER`: empty means the built-in guest.
  - `TRUSTED_PROXIES`: CIDR list, empty by default.
  - `TLS_CERT_FILE` / `TLS_KEY_FILE`: set both or neither.
  - A bare IP in a CIDR list counts as a single-host prefix (`/32`, or `/128` for IPv6).
- Client IP:
  - When the socket peer is not a trusted proxy, the client IP is the socket address.
  - When it is a trusted proxy, read `X-Forwarded-For` right to left and take the first hop that is not a trusted proxy.
  - Several `X-Forwarded-For` headers are joined in order.
- "A request is never bypassed if it carries `Cf-Connecting-Ip`, `Cf-Ray`, or `Tailscale-User-Login`, whatever its source address." (spec 6.3)
- "A bypass never grants admin." (spec 6.3)
  - A bypassed request acts as the guest, or as `TRUSTED_NETWORKS_USER`, and must have the `user` role.
  - If `TRUSTED_NETWORKS_USER` names an admin, the app refuses to start.
  - Admin routes always need a real login: cookie or token.
- Cookie `Secure` is set when the request arrived over TLS, or came from a trusted proxy that sent `X-Forwarded-Proto: https`.
- API tokens:
  - Format: `op_` + 32 random bytes, base64url.
  - Only the SHA-256 hex is stored. The token is shown once, at creation.
  - Sent as `Authorization: Bearer <token>`.
  - Token requests are exempt from the `X-Requested-With` check and never use or set a cookie.
- Quota (spec 6.5):
  - "pages = (pages in the selected range ÷ pages per sheet, rounded up) × copies, with duplex counted as sheets, not sides."
  - The job is refused before reaching CUPS.
  - The quota resets on the 1st of the month, in container `TZ`.
  - Admins have no quota.
  - `NULL` means unlimited. `0` means the user can't print.
- Roles (spec 6.3):
  - `user`: print, see and cancel their own jobs, see printers, manage their own tokens and password.
  - `admin`: all of that, plus managing users and quotas.
- Carried over from M1:
  - API errors are `{"error": "<human message>"}`.
  - Cookie-authenticated non-GET requests need `X-Requested-With: onlineprinter`.
  - Usernames are 1–64 chars of `[A-Za-z0-9._-]`, unique regardless of case.
  - Passwords are at least 8 characters, hashed with argon2id.
  - `CGO_ENABLED=0`, no new Go modules, no new npm packages.
- Go tests on this Windows machine: `GOARCH=amd64 go test ./...`. Tests open no real network sockets except `httptest` on 127.0.0.1.
- Web checks: `cd web && npm test && npx svelte-check`. Bundle size (`npm run build`): JS ≤ 100 kB raw (raised from the UI refresh's 90 kB, because of two new pages), CSS ≤ 15 kB raw.
- Commits use Conventional Commits.

## Review Focus

1. **Tunnel from a trusted host.** cloudflared runs on the same machine, and `TRUSTED_NETWORKS=127.0.0.0/8`. A request from 127.0.0.1 that carries `Cf-Connecting-Ip` must get 401, not the guest. Test owner: Task 2 (`TestBypassNeverForTunnelHeaders`).
2. **Spoofed or broken `X-Forwarded-For`.**
   - Sent by an untrusted peer: ignored.
   - Sent by a trusted proxy with an unparsable hop: the client IP is invalid, which matches no network, so there is no bypass. It never falls back to the proxy's own address.
   - Test owner: Task 1 (`TestClientIP` cases).
3. **Deleting a user who has files and job history.**
   - The delete succeeds. Today `jobs.file_id` has no `ON DELETE`, so the files cascade would fail.
   - Their jobs stay in history under their username, and their upload files are removed from disk.
   - Test owner: Task 4 (`TestDeleteUserKeepsHistoryRemovesFiles`).
4. **The last admin demotes or deletes themself.** Refused with 409, including when two requests race. Test owner: Task 4 (`TestLastAdminProtected`).
5. **Quota boundaries.**
   - Quota 10 with 8 used: a 2-page job passes and a 3-page job is refused, with no `lp` call.
   - A multi-file batch is summed.
   - Jobs from last month don't count.
   - A job whose `lp` failed charges 0.
   - Test owner: Task 5 (`TestQuota*`).

---

## File Structure

```
internal/clientip/clientip.go        Policy{Proxies, Networks}, ParsePrefixes, ClientIP, HTTPS, Bypass
internal/config/config.go            + TrustedNetworks, TrustedNetworksUser, TrustedProxies, TLSCertFile, TLSKeyFile
internal/db/migrations/0002_tokens.sql
internal/auth/store.go               + EnsureGuest, UserByName, CreateUser, SetPassword, DeleteOtherSessions, SetupNeeded/CreateFirstAdmin ignore guest
internal/auth/tokens.go              NewAPIToken, ListAPITokens, DeleteAPIToken, UserForAPIToken
internal/auth/middleware.go          bearer → cookie → bypass; Via(ctx); RequireLogin; Secure via Policy
internal/auth/handlers.go            login uses Policy.ClientIP; /me removed (moves to users)
internal/httpapi/httpapi.go          ClientIP removed
internal/users/service.go            List, Update, Delete (tx + file cleanup)
internal/users/handlers.go           /me, /me/password, /tokens, /users
internal/jobs/quota.go               Charge, MonthStart, PagesThisMonth, Quota
internal/jobs/service.go             Submit enforces quota, records pages_charged
internal/server/openapi.json         hand-written OpenAPI 3.1 document (embedded)
internal/server/server.go            serves /api/v1/openapi.json; Deps gains Policy, BypassUser
cmd/onlineprinter/main.go            wiring, guest setup, TLS, tzdata, healthcheck over TLS
web/src/lib/router.ts                + 'users', 'account'
web/src/lib/me.ts                    Me type + loadMe()
web/src/pages/Account.svelte         password, tokens, quota
web/src/pages/Users.svelte           admin user management
web/src/App.svelte                   Users tab (admin), account link, guest/bypass shell
web/src/pages/Print.svelte           quota line
web/src/components/Icon.svelte       + users, user, key, log-in, copy
README.md                            env vars, trusted networks, API tokens, HTTPS
```

---

### Task 1: Client IP policy and config

**Files:**
- Create: `internal/clientip/clientip.go`, `internal/clientip/clientip_test.go`
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `internal/httpapi/httpapi.go` (delete `ClientIP`), `internal/auth/handlers.go` (login limiter key), `internal/auth/middleware.go` (`setCookie` Secure)

**Interfaces:**
- Produces:
  - `clientip.ParsePrefixes(s string) ([]netip.Prefix, error)`: comma-separated, spaces trimmed, empty string → nil. A bare IP becomes a single-host prefix. The error names the bad entry.
  - `type clientip.Policy struct { Proxies, Networks []netip.Prefix }`
  - `(p *clientip.Policy) ClientIP(r *http.Request) netip.Addr`: an unmapped address. Returns the zero `netip.Addr{}` when an `X-Forwarded-For` hop can't be parsed.
  - `(p *clientip.Policy) HTTPS(r *http.Request) bool`
  - `(p *clientip.Policy) Bypass(r *http.Request) bool`: true only if `len(Networks) > 0`, none of the three tunnel headers is present, and `ClientIP` is valid and inside `Networks`.
  - A nil `*Policy` behaves like the empty policy: socket IP, `r.TLS != nil`, no bypass.
  - `config.Config` gains `TrustedNetworks, TrustedProxies []netip.Prefix`, `TrustedNetworksUser string`, `TLSCertFile, TLSKeyFile string`.
  - `auth.Handlers` gains `Policy *clientip.Policy`. `auth.Middleware` gains `Policy *clientip.Policy`.

- [ ] **Step 1: Write the failing tests**

```go
func TestClientIP(t *testing.T) {
	p := &Policy{Proxies: must("10.0.0.5, 127.0.0.1")}
	cases := []struct{ name, remote string; xff []string; want string }{
		{"untrusted peer ignores XFF", "203.0.113.9:5000", []string{"1.2.3.4"}, "203.0.113.9"},
		{"trusted proxy, one hop", "10.0.0.5:5000", []string{"1.2.3.4"}, "1.2.3.4"},
		{"rightmost untrusted wins", "10.0.0.5:5000", []string{"6.6.6.6, 1.2.3.4, 127.0.0.1"}, "1.2.3.4"},
		{"multiple headers joined", "10.0.0.5:5000", []string{"6.6.6.6", "1.2.3.4"}, "1.2.3.4"},
		{"no XFF from proxy = proxy", "10.0.0.5:5000", nil, "10.0.0.5"},
		{"all hops trusted = leftmost", "10.0.0.5:5000", []string{"127.0.0.1"}, "127.0.0.1"},
		{"garbage hop = invalid", "10.0.0.5:5000", []string{"1.2.3.4, nonsense"}, "invalid IP"},
		{"ipv4-mapped unmapped", "[::ffff:203.0.113.9]:1", nil, "203.0.113.9"},
	}
	// for each: r := httptest.NewRequest("GET", "/", nil); r.RemoteAddr = c.remote; add each xff as its own header;
	// got := p.ClientIP(r).String(); compare to c.want
}

func TestHTTPS(t *testing.T) {
	// r.TLS != nil → true; XFP https from untrusted peer → false; XFP https from 10.0.0.5 (trusted) → true; nil Policy + plain → false
}

func TestBypassNeverForTunnelHeaders(t *testing.T) {
	p := &Policy{Networks: must("127.0.0.0/8, 192.168.1.0/24")}
	// from 192.168.1.20 with no headers → true
	// from 127.0.0.1 with each of Cf-Connecting-Ip, Cf-Ray, Tailscale-User-Login → false
	// from 203.0.113.9 → false; empty Networks from 192.168.1.20 → false
	// from proxy-forwarded garbage hop (Proxies set, Networks include proxy) → false
}

func TestParsePrefixes(t *testing.T) {
	// "" → nil, nil; "192.168.1.0/24, 10.0.0.7" → [192.168.1.0/24, 10.0.0.7/32]; "::1" → ::1/128
	// "10.0.0.0/33" → error containing "10.0.0.0/33"; "lan" → error containing "lan"
}
```

In `config_test.go`, add `TestTrustAndTLSVars`:
- The three CIDR vars parse.
- A bad CIDR in a variable gives an error that names the variable (`TRUSTED_PROXIES: …`).
- Setting only `TLS_CERT_FILE` gives the error `TLS_CERT_FILE and TLS_KEY_FILE must be set together`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOARCH=amd64 go test ./internal/clientip/ ./internal/config/`
Expected: FAIL. The clientip package does not compile (`undefined: Policy`), and config reports unknown fields.

- [ ] **Step 3: Implement `internal/clientip` and the config fields**

- `HTTPS` reads only the last `X-Forwarded-Proto` value, and only from a trusted proxy.
- Delete `httpapi.ClientIP`. Login keys become `"ip:" + h.Policy.ClientIP(r).String()`.
- `setCookie` takes the middleware's policy: `Secure: policy.HTTPS(r)`.
  - It becomes a method or takes `*clientip.Policy`.
  - `startSession` and `logout` in handlers use the same `Policy`.
- `server.Deps` gains `Policy *clientip.Policy`. `server.New` passes it to both the middleware and the handlers.
- `main` builds `&clientip.Policy{Proxies: cfg.TrustedProxies, Networks: cfg.TrustedNetworks}`.

- [ ] **Step 4: Run all Go tests**

Run: `GOARCH=amd64 go test ./...`
Expected: all ok. The existing login and cookie tests still pass, because a nil policy behaves as before.

- [ ] **Step 5: Commit**

```bash
git add internal/clientip internal/config internal/httpapi internal/auth internal/server cmd/onlineprinter
git commit -m "feat(auth): trusted proxies decide client IP and HTTPS"
```

---

### Task 2: Trusted-network bypass and the guest account

**Files:**
- Modify: `internal/auth/store.go`, `internal/auth/middleware.go`, `internal/auth/store_test.go`, `internal/server/server.go`, `internal/server/server_test.go`, `cmd/onlineprinter/main.go`

**Interfaces:**
- Consumes: `clientip.Policy.Bypass` from Task 1.
- Produces:
  - `const auth.GuestUsername = "guest"`
  - `(s *Store) EnsureGuest(ctx) (User, error)`
    - Returns the existing `is_guest = 1` row, or inserts `guest` with role `user`, `is_guest = 1` and `password_hash = "!"`.
    - If a non-guest user already has that name, it returns `ErrGuestNameTaken` with the message `a user named "guest" already exists; set TRUSTED_NETWORKS_USER to a user-role account`.
  - `(s *Store) UserByName(ctx, name string) (User, error)`: returns `ErrNoUser` when the name is missing.
  - `SetupNeeded` and `CreateFirstAdmin` count only `is_guest = 0` rows.
  - `type auth.Via int`, with constants `ViaCookie`, `ViaToken` and `ViaBypass`. `func auth.ViaFrom(ctx) Via` returns 0 when there is no user.
  - `Middleware.BypassUser string`: a username. Empty means no bypass.
  - `(m *Middleware) RequireLogin(next) http.Handler`: a user is present and `Via != ViaBypass`. Otherwise 401 `log in to do this`.
  - `RequireAdmin` also rejects `ViaBypass`.
  - `server.Deps` gains `BypassUser string`.

- [ ] **Step 1: Write the failing tests**

- `TestGuestDoesNotCountForSetup` (store):
  - `EnsureGuest` runs on an empty DB.
  - `SetupNeeded` is still true.
  - `CreateFirstAdmin` still succeeds.
  - A second `EnsureGuest` returns the same ID.
- `TestGuestCannotLogIn` (store): `Authenticate(ctx, "guest", "anything-long")` returns `ErrBadCredentials`.
- `TestEnsureGuestNameTaken` (store): after `CreateFirstAdmin(ctx, "Guest", …)`, `EnsureGuest` returns `ErrGuestNameTaken`. This checks that the name match ignores case.
- HTTP tests go in `internal/server/server_test.go`. A helper `guarded(t, deps)` builds `server.New` with a `Mount` that registers two test-only routes: `GET /api/v1/t/user` (RequireUser, which writes `ViaFrom`) and `GET /api/v1/t/admin` (RequireAdmin). Test files are skipped by the OpenAPI check in Task 6.
- `TestBypassActsAsGuest` (with `Policy{Networks: 192.168.1.0/24}`, `BypassUser: "guest"`, `EnsureGuest` and setup done):
  - `/t/user` from `192.168.1.20` with no cookie returns 200 with `ViaBypass`.
  - `/t/admin` from the same address returns 401.
  - `POST /api/v1/auth/logout` from that address without `X-Requested-With` returns 403.
- `TestBypassNeverForTunnelHeaders` (server): the same setup, `/t/user` from `127.0.0.1` with `Networks` covering it and header `Cf-Ray: x`, returns 401.
- `TestBypassUserMustBeUserRole` (server): `BypassUser` is set to the admin's name, so a request from a trusted IP returns 401 and the middleware logs a warning.
- `TestCookieBeatsBypass` (server): a logged-in admin's cookie from a trusted IP gets `ViaCookie` on `/t/user`, and `/t/admin` returns 200.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/auth/ ./internal/server/`
Expected: FAIL with `undefined: EnsureGuest`, `undefined: ViaBypass`, and similar.

- [ ] **Step 3: Implement**

- In `Session`, once no cookie user was found: if `m.Policy.Bypass(r) && m.BypassUser != ""`, look the account up with `UserByName` on every request.
  - Use it only if `Role == "user"`.
  - Otherwise log `slog.Warn("trusted-network user is missing or not a user-role account", "user", …)` at most once (`sync.Once`), and continue without a user.
- The CSRF check stays in front of cookie and bypass auth. Task 3 adds the bearer branch ahead of it.
- In `main`, when `len(cfg.TrustedNetworks) > 0`:
  - If `TrustedNetworksUser == ""`, call `EnsureGuest` and pass `BypassUser = GuestUsername`.
  - Otherwise use `UserByName`:
    - An account that exists but has role `admin` is fatal: `TRUSTED_NETWORKS_USER: "<name>" is an admin; a bypass never grants admin`.
    - A missing account only logs a warning, because setup may not have run yet.
    - Pass `BypassUser = cfg.TrustedNetworksUser` in both cases.
- `EnsureGuest` runs only after migrations. The setup gate already hides everything until the first admin exists.

- [ ] **Step 4: Run all Go tests**

Run: `GOARCH=amd64 go test ./...`
Expected: all ok.

- [ ] **Step 5: Commit** `feat(auth): trusted networks print as a guest without logging in`

---

### Task 3: API tokens

**Files:**
- Create: `internal/db/migrations/0002_tokens.sql`, `internal/auth/tokens.go`, `internal/auth/tokens_test.go`
- Modify: `internal/auth/middleware.go`, `internal/server/server_test.go`

**Interfaces:**
- Consumes: `Via` from Task 2.
- Produces:
  - Schema:
    ```sql
    CREATE TABLE api_tokens (
      id INTEGER PRIMARY KEY,
      user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      name TEXT NOT NULL,
      token_hash TEXT NOT NULL UNIQUE,
      created_at INTEGER NOT NULL,
      last_used_at INTEGER
    );
    ```
  - `type auth.APIToken struct { ID int64 \`json:"id"\`; Name string \`json:"name"\`; CreatedAt time.Time \`json:"created_at"\`; LastUsedAt *time.Time \`json:"last_used_at"\` }`
  - `(s *Store) NewAPIToken(ctx, userID int64, name string) (APIToken, string, error)`
    - The name is trimmed and must be 1–64 characters. Otherwise it returns `ErrTokenName` (`token name must be 1-64 characters`).
    - The second return value is the plain token.
  - `(s *Store) ListAPITokens(ctx, userID int64) ([]APIToken, error)`: newest first, and never nil.
  - `(s *Store) DeleteAPIToken(ctx, userID, id int64) error`: returns `ErrNoToken` when the token is missing or belongs to someone else.
  - `(s *Store) UserForAPIToken(ctx, token string) (User, error)`: returns `ErrNoSession` for a token that is unknown or doesn't start with `op_`. It sets `last_used_at = now`.

- [ ] **Step 1: Write the failing tests**

- `TestAPITokenLifecycle` (store):
  - The token returned by create starts with `op_`, is 46 characters long, and resolves to the user.
  - `api_tokens.token_hash` doesn't contain the plain token.
  - After `DeleteAPIToken` it returns `ErrNoSession`.
  - Deleting another user's token returns `ErrNoToken`.
  - `last_used_at` is set after the token is used.
- `TestBearerAuth` (server, using the `guarded` helper from Task 2):
  - `/t/user` with `Authorization: Bearer <valid>` returns 200 with `ViaToken`, and no `Set-Cookie` header.
  - `POST /api/v1/auth/logout` with a bearer token and no `X-Requested-With` is not 403. This shows tokens are exempt from the CSRF check.
  - `Bearer op_bad` returns 401 `invalid API token`, even when the request also carries a valid session cookie. A bad token never falls back to the cookie.
  - An admin's token gets 200 on `/t/admin`.
- `TestTokenCascadeOnUserDelete`: `DELETE FROM users WHERE id=?` removes the user's `api_tokens` rows.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/auth/ ./internal/db/`
Expected: FAIL with `undefined: NewAPIToken`.

- [ ] **Step 3: Implement**

- At the top of `Session`, check for an `Authorization` header whose scheme is `Bearer` (case-insensitive).
  - If present, resolve it with `UserForAPIToken`. An invalid token gets 401.
  - A valid token sets the user with `ViaToken` and skips both the CSRF check and the cookie.
- Make the token with the same random/base64url/SHA-256 helpers as sessions (`hashToken`), plus the `op_` prefix.

- [ ] **Step 4: Run all Go tests**: `GOARCH=amd64 go test ./...` → all ok.

- [ ] **Step 5: Commit** `feat(auth): personal API tokens`

---

### Task 4: Users package: accounts, passwords, tokens and user management API

**Files:**
- Create: `internal/users/service.go`, `internal/users/handlers.go`, `internal/users/service_test.go`, `internal/users/handlers_test.go`
- Modify: `internal/auth/store.go` (CreateUser, SetPassword, DeleteOtherSessions), `internal/auth/handlers.go` (drop `/me`), `internal/auth/handlers_test.go` (move the `/me` tests), `cmd/onlineprinter/main.go` (mount)

**Interfaces:**
- Consumes: `RequireLogin`, `RequireAdmin`, `ViaFrom` (Task 2); the token store (Task 3); `jobs.Quota` (Task 5).
  - Task 4 lands before Task 5, so `/me` reports `quota` as `{"limit": null, "used": 0}` through a function field `users.Service.Quota func(ctx, auth.User) (limit *int, used int, err error)`.
  - That field is nil until Task 5 wires it.
- Produces, in `auth.Store`:
  - `CreateUser(ctx, username, pw, role string, quota *int) (User, error)`:
    - Applies the existing validation.
    - Rejects a role other than `admin`/`user` with `ErrBadRole`.
    - Returns `ErrUsernameTaken` on a uniqueness conflict.
    - Rejects a quota below 0 or above 1,000,000 with `ErrBadQuota`.
  - `SetPassword(ctx, userID int64, pw string) error`: weak passwords get `ErrWeakPassword`; the guest gets `ErrGuestNoPassword`.
  - `DeleteOtherSessions(ctx, userID int64, keepToken string) error`: an empty `keepToken` deletes all of the user's sessions.
- Produces, in `users`:
  - `type users.Service struct { DB *sql.DB; Auth *auth.Store; Now func() time.Time }`
  - `type users.Row struct { ID int64 \`json:"id"\`; Username string \`json:"username"\`; Role string \`json:"role"\`; IsGuest bool \`json:"isGuest"\`; Quota *int \`json:"monthly_page_quota"\`; PagesThisMonth int \`json:"pages_this_month"\`; CreatedAt time.Time \`json:"created_at"\` }`
  - `(s *Service) List(ctx) ([]Row, error)`, ordered by username. `PagesThisMonth` uses the same month rule as Task 5. Until Task 5 it reads `SUM(pages_charged)` since the month start, computed locally. Task 5 then replaces that with `jobs.PagesThisMonth`.
  - `(s *Service) Update(ctx, id int64, p Patch) (Row, error)`, with `type Patch struct { Role *string; Quota OptionalInt; Password *string }`.
    - `OptionalInt` has `Set bool` and `Value *int`, and implements `UnmarshalJSON`. JSON `null` clears the quota. A missing key leaves it unchanged.
    - A password reset by an admin deletes all of that user's sessions.
  - `(s *Service) Delete(ctx, id int64) error`
  - Errors:
    - `ErrLastAdmin`: `at least one admin must remain`
    - `ErrGuestAdmin`: `the guest account can't be an admin`
    - `ErrGuestDelete`: `the guest account can't be deleted`
    - `ErrNoUser`
- HTTP API (JSON):

| Route | Guard | Body → Response |
|---|---|---|
| `GET /api/v1/me` | RequireUser | → `{"user": {id, username, role, isGuest}, "bypassed": bool, "quota": {"limit": int\|null, "used": int}}` |
| `POST /api/v1/me/password` | RequireLogin | `{"current_password","new_password"}` → 204. Wrong current password: 403 `current password is wrong`. Weak: 400. Other sessions are deleted, the current one is kept. |
| `GET /api/v1/tokens` | RequireLogin | → `[APIToken]` |
| `POST /api/v1/tokens` | RequireLogin | `{"name"}` → 201 `APIToken` + `"token"` |
| `DELETE /api/v1/tokens/{id}` | RequireLogin | → 204. Someone else's token: 404. |
| `GET /api/v1/users` | RequireAdmin | → `[Row]` |
| `POST /api/v1/users` | RequireAdmin | `{"username","password","role","monthly_page_quota"}` → 201 `Row`. Taken: 409 `username already taken`. Invalid: 400. |
| `PATCH /api/v1/users/{id}` | RequireAdmin | Patch → 200 `Row`. Last admin: 409. Guest rules: 400. Missing user: 404. |
| `DELETE /api/v1/users/{id}` | RequireAdmin | → 204. Last admin and guest: 409. Missing user: 404. |

- [ ] **Step 1: Write the failing tests**

- `TestLastAdminProtected` (service):
  - With a single admin, `Update(role=user)` and `Delete` both return `ErrLastAdmin`.
  - With two admins, run 10 goroutines that demote both. Afterwards exactly one admin remains.
  - The guarded statement is `UPDATE users SET role='user' WHERE id=? AND (SELECT COUNT(*) FROM users WHERE role='admin' AND id<>?) > 0`. Delete has the same shape.
- `TestDeleteUserKeepsHistoryRemovesFiles` (service):
  - Seed: a user, a `files` row with real temp files at `path` and `print_path`, and a `jobs` row that references the file with `owner_label = username`.
  - `Delete` succeeds.
  - The job row still exists with `user_id IS NULL`, `file_id IS NULL` and `owner_label` set to the username.
  - Both temp files are gone, and the user's sessions and tokens are gone.
  - Order inside one transaction:
    1. Collect the file paths.
    2. `UPDATE jobs SET file_id=NULL WHERE file_id IN (SELECT id FROM files WHERE user_id=?)`.
    3. Delete the user (cascade).
    4. Commit.
    5. `os.Remove` each path, logging failures.
- `TestGuestRules` (service): the guest's role can't be set to admin; the guest can't be deleted; `SetPassword` on the guest returns `ErrGuestNoPassword`.
- `TestPatchQuotaNullVsAbsent` (handlers):
  - `{"monthly_page_quota": 5}` sets the quota to 5.
  - `{}` leaves it at 5.
  - `{"monthly_page_quota": null}` clears it.
  - `-1` returns 400.
- `TestChangeOwnPassword` (handlers):
  - A wrong current password gets 403.
  - Success gets 204. The old password then fails login, the new one works, and a second session of the same user gets 401 while the current session still gets 200.
- `TestBypassedCannotManageAccount`: from a trusted network, `/tokens` and `/me/password` return 401, while `/me` returns 200 with `"bypassed": true` and `"isGuest": true`.
- `TestUserCannotSeeUsers`: a `user`-role cookie gets 403 on `GET /api/v1/users`.
- Move the existing `/me` tests from `auth` here, keeping the same assertions.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/users/ ./internal/auth/`
Expected: FAIL, because the `users` package is missing.

- [ ] **Step 3: Implement `internal/users` and the store methods; mount in `main` with `(&users.Handlers{S: usersSvc}).Register(mux, mw)`**

- [ ] **Step 4: Run all Go tests**: `GOARCH=amd64 go test ./...` → all ok.

- [ ] **Step 5: Commit** `feat(users): user management, password change and token API`

---

### Task 5: Monthly page quota

**Files:**
- Create: `internal/jobs/quota.go`, `internal/jobs/quota_test.go`
- Modify: `internal/jobs/service.go`, `internal/jobs/handlers.go`, `internal/jobs/service_test.go`, `internal/users/service.go` (use `jobs.PagesThisMonth`), `cmd/onlineprinter/main.go` (wire `users.Service.Quota = jobSvc.Quota`, add `import _ "time/tzdata"`)

**Interfaces:**
- Consumes: the `users.monthly_page_quota` column (already in 0001). `ParseRanges(s string, pages int) (int, error)`.
- Produces:
  - `func jobs.Charge(o Options, pages int) (int, error)`
    - `n := ParseRanges(o.PageRanges, pages)`, with `n` raised to at least 1.
    - `up := max(o.NumberUp, 1)`. `sides := ceil(n/up)`.
    - `sheets := ceil(sides/2)` if `strings.HasPrefix(o.Sides, "two-sided")`, else `sides`.
    - Returns `sheets × max(o.Copies, 1)`.
  - `func jobs.MonthStart(t time.Time) time.Time`: midnight on the 1st of `t`'s month, in `t.Location()`.
  - `func jobs.PagesThisMonth(ctx, db *sql.DB, userID int64, now time.Time) (int, error)`: `SUM(pages_charged)` where `user_id = ?` and `created_at >= MonthStart(now.In(time.Local)).Unix()`.
  - `func (s *Service) Quota(ctx, u auth.User) (limit *int, used int, err error)`: `limit` is nil for admins and for a NULL column.
  - `ErrQuota`: wrapped as `fmt.Errorf("%w: this would print %d pages but you have %d left this month", ErrQuota, need, left)`, mapped to **403** in `fail`.

- [ ] **Step 1: Write the failing tests**

```go
func TestCharge(t *testing.T) {
	cases := []struct{ o Options; pages, want int }{
		{Options{}, 3, 3},
		{Options{Copies: 2}, 3, 6},
		{Options{PageRanges: "1-5", NumberUp: 2}, 10, 3},               // ceil(5/2)
		{Options{Sides: "two-sided-long-edge"}, 5, 3},                  // 5 sides → 3 sheets
		{Options{Sides: "two-sided-short-edge", NumberUp: 4, Copies: 2}, 9, 4}, // 9→3 sides→2 sheets ×2
		{Options{}, 1, 1},                                              // image
	}
}

func TestMonthStart(t *testing.T) {
	loc := time.FixedZone("X", 5*3600+1800)
	// 2026-03-01 00:10 local → 2026-03-01 00:00 local (not Feb); 2026-12-31 23:59 → 2026-12-01
}
```

- `TestQuotaBoundary`:
  - A user with quota 10 and 8 pages already charged this month.
  - A 2-page submit succeeds, and its job row has `pages_charged = 2`.
  - The next 1-page submit returns `ErrQuota` (the message contains `0 left`), and the fake runner records no extra `lp`.
- `TestQuotaBatchSummed`: quota 5, with two 3-page files in one submit. The submit returns `ErrQuota`, with no `lp` calls and no rows created.
- `TestQuotaIgnoresLastMonth`: a job dated in the previous month with `pages_charged = 100` doesn't block a submit this month.
- `TestQuotaFailedLpChargesZero`: when the runner fails `lp`, the row is `failed` with `pages_charged = 0`.
- `TestAdminNoQuota`: an admin with a quota value set in the DB (0) still prints.
- `TestQuotaZeroBlocks`: quota 0 refuses even a 1-page job.
- `TestMeReportsQuota` (users handlers): limit 10, used 2 → `{"limit":10,"used":2}`. Admin → `{"limit":null,…}`.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/jobs/ ./internal/users/`
Expected: FAIL with `undefined: Charge`.

- [ ] **Step 3: Implement**

- In `Submit`, after the per-file validation and before `context.WithoutCancel`, sum `Charge` across the files. For a non-admin with a limit, compare it with `limit - PagesThisMonth`.
- Hold `s.quotaMu` (a `sync.Mutex` in `Service`) from the quota check until the last row is inserted, but only for users who have a limit. This stops two concurrent submits from both passing.
- Store each file's charge in `pages_charged`, or 0 when `lp` failed.
- `Reprint` goes through `Submit`, so it is charged too.

- [ ] **Step 4: Run all Go tests**: `GOARCH=amd64 go test ./...` → all ok.

- [ ] **Step 5: Commit** `feat(jobs): monthly page quota per user`

---

### Task 6: OpenAPI document, HTTPS serving, README

**Files:**
- Create: `internal/server/openapi.json`, `internal/server/openapi_test.go`
- Modify: `internal/server/server.go`, `cmd/onlineprinter/main.go`, `README.md`

**Interfaces:**
- Consumes: every route registered in Tasks 1–5 and in M1.
- Produces:
  - `GET /api/v1/openapi.json`, served with `Content-Type: application/json`. It goes through the Gate but needs no login.
  - The document is OpenAPI `3.1.0`, `info.title` `OnlinePrinter`. It has two security schemes, `cookieAuth` (`op_session`) and `bearerAuth` (`op_…` tokens), and one `Error` schema.
  - Paths use the `{id}` form exactly as the Go patterns write them.

- [ ] **Step 1: Write the failing test**

```go
// TestOpenAPICoversRoutes walks ../../internal and ../../cmd for *.go (skipping _test.go), collects every
// string literal matching `^"(GET|POST|PUT|PATCH|DELETE) (/api/v1/[^"]+)"`, and asserts each
// (method, path) is in openapi.json's paths, and every documented operation is in that set.
// Also: GET /api/v1/openapi.json → 200, JSON parses, doc["openapi"] == "3.1.0".
```

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/server/ -run OpenAPI`
Expected: FAIL, because `openapi.json` is missing.

- [ ] **Step 3: Write `openapi.json`, embed it with `//go:embed`, and register the route in `server.New`**

- [ ] **Step 4: HTTPS**

- In `run`, when `cfg.TLSCertFile != ""`, call `srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)` and log `"tls", true`.
- `healthcheck(port int, tls bool)` uses `https://127.0.0.1:<port>/healthz` with `InsecureSkipVerify: true`.
  - Add the comment: `// loopback to our own server; the cert names the public host, not 127.0.0.1`.
- Add `TestHealthcheckTLS` in `cmd/onlineprinter/main_test.go`. It starts `httptest.NewTLSServer` on 127.0.0.1 and calls a helper `healthcheckURL(url string, tls bool) int`. Factor that out of `healthcheck` so the test can drive it, and assert that it returns 0.

- [ ] **Step 5: README**

- Add the five new env vars to the Configuration table, using the wording of spec section 7.
- New section "Trusted networks", covering:
  - What the bypass does: the guest prints, never as admin.
  - That a tunnel is never trusted.
  - An example: `TRUSTED_NETWORKS=192.168.1.0/24`.
  - That reverse proxies need `TRUSTED_PROXIES`. Without it, everyone behind the proxy shares one login lockout.
- New section "API tokens": create one under Account, then `curl -H "Authorization: Bearer op_…" http://host:8080/api/v1/jobs`. Point to `/api/v1/openapi.json`.
- New section "HTTPS on your LAN": `TLS_CERT_FILE`/`TLS_KEY_FILE` mounted read-only, and no self-signed certs are generated.
- Remove from "Limits in this release" any line that M2 now covers.

- [ ] **Step 6: Run all Go tests**: `GOARCH=amd64 go test ./...` → all ok.

- [ ] **Step 7: Commit** `feat: openapi document, https serving and m2 docs`

---

### Task 7: Web: account page, guest shell

**Files:**
- Create: `web/src/lib/me.ts`, `web/src/pages/Account.svelte`, `web/src/pages/Account.test.ts`
- Modify: `web/src/lib/router.ts`, `web/src/lib/router.test.ts`, `web/src/App.svelte`, `web/src/App.test.ts`, `web/src/components/Icon.svelte`, `web/src/app.css`

**Interfaces:**
- Consumes: `/me`, `/me/password`, `/tokens` (Task 4).
- Produces:
  - `type Me = { user: { id: number; username: string; role: 'admin' | 'user'; isGuest: boolean }; bypassed: boolean; quota: { limit: number | null; used: number } }`
  - `loadMe(): Promise<Me>`
  - `RouteName` gains `'users' | 'account'`.
  - Icon names `users`, `user`, `key`, `log-in`, `copy`: Lucide paths, ISC licence, like the existing icons.
  - Display name: `displayName(u) = u.isGuest ? 'Guest (trusted network)' : u.username`, exported from `me.ts`.

- [ ] **Step 1: Write the failing tests**

- `Account.test.ts`:
  - `'change password posts current and new'`:
    - Fill both fields and submit.
    - fetch gets `POST /api/v1/me/password` with `{current_password, new_password}`.
    - "Password changed" shows.
    - On 403 the message `current password is wrong` shows.
  - `'new token is shown once with a copy button'`:
    - A POST to `/tokens` returns `{id:1,name:'HA',token:'op_abc',…}`.
    - `op_abc` is visible, and so is a button with the accessible name `Copy token`.
    - After `Done`, the token text is gone and the list shows `HA`.
  - `'revoke asks for confirmation before DELETE'`: no DELETE happens until the dialog's `Revoke` is clicked.
  - `'quota line shows when limited'`: `{limit:50, used:12}` shows `12 of 50 pages used this month`. A null limit shows no line.
- `App.test.ts`:
  - `'bypassed guest sees Log in, not Log out, and no account link'`: `/me` returns `bypassed:true, isGuest:true`. The text `Guest (trusted network)` shows, a `Log in` button shows, and there is no `Log out` and no link to `#/account`.
  - `'admin sees a Users tab, user does not'`: check the `nav[aria-label=Main]` link texts.
  - `'username links to account'`: the side-user name is an `<a href="#/account">`.
- `router.test.ts`: `parse('#/account').name === 'account'`, `parse('#/users').name === 'users'`.

- [ ] **Step 2: Run to verify failure**

Run: `cd web && npx vitest run src/pages/Account.test.ts src/App.test.ts src/lib/router.test.ts`
Expected: FAIL. `Account.svelte` is missing, and the guest assertions fail.

- [ ] **Step 3: Implement**

- `App` boots with `loadMe()` and keeps `me` in state.
- When `me.bypassed` and `$route.name === 'login'`, render `<Login {signedIn} />` inside the shell's `main`, so the guest can log in for real. `signedIn` reloads `/me`.
- Tabs: Print, Jobs, Printers, plus `Users` (icon `users`) only when `me.user.role === 'admin' && !me.bypassed`.
- On phones the top-bar username becomes a link to `#/account`. The bypassed guest sees plain text instead.
- The account page has three sections, using the existing card, field and dialog styles from `app.css`:
  - "Password": current, new, Save.
  - "API tokens": a list with name, created date and last-used date, a Revoke button, and an add form with a name field and a "Create token" button.
  - "Quota": shown only when limited.
- Copy uses `navigator.clipboard.writeText` and shows "Copied". If that fails, the token stays selectable.

- [ ] **Step 4: Run web checks**

Run: `cd web && npm test && npx svelte-check`
Expected: all tests pass, 0 errors.

- [ ] **Step 5: Commit** `feat(web): account page with password and API tokens; guest shell`

---

### Task 8: Web: users page and quota on Print

**Files:**
- Create: `web/src/pages/Users.svelte`, `web/src/pages/Users.test.ts`
- Modify: `web/src/App.svelte` (route), `web/src/pages/Print.svelte`, `web/src/pages/Print.test.ts`, `web/src/app.css`

**Interfaces:**
- Consumes: `/users` (Task 4), `Me.quota` (Task 7), `displayName`.
- Produces: no new interfaces.

- [ ] **Step 1: Write the failing tests**

- `Users.test.ts`:
  - `'lists users with role, quota and usage'`: rows such as `alice · User · 3 of 20 pages this month` and `rahul · Admin · No limit`. The guest row reads `Guest (trusted network)`.
  - `'add user posts username, password, role and quota'`: an empty quota field sends `monthly_page_quota: null`.
  - `'409 shows username already taken'`.
  - `'edit sends only changed fields'`:
    - Changing only the quota sends `PATCH {monthly_page_quota: 10}`.
    - Clearing the quota sends `{monthly_page_quota: null}`.
    - A filled "New password" field adds `password`.
  - `'delete asks for confirmation, 409 shows server message'`: the confirm text names the user. A 409 shows `at least one admin must remain`.
  - `'guest row has no delete and no admin role option'`.
- `Print.test.ts`:
  - `'shows pages left when the user has a quota'`: `/me` quota `{limit:20, used:5}` shows `15 pages left this month`. Unlimited shows nothing.
  - `'quota 403 shows the server message'`: a submit that answers 403 shows its `error` text in the existing error area.

- [ ] **Step 2: Run to verify failure**

Run: `cd web && npx vitest run src/pages/Users.test.ts src/pages/Print.test.ts`
Expected: FAIL, because `Users.svelte` is missing.

- [ ] **Step 3: Implement**

- Users page:
  - The same card list as Printers: name, role badge, usage line, Edit and Delete in `.card-actions`.
  - An "Add user" button in the page head.
  - Native `<dialog>` forms, built like `AddPrinterDialog`.
  - The quota is a number input (min 0, empty means no limit).
  - The role is a select (User/Admin), hidden for the guest.
- Print page: calls `loadMe()` on mount and shows the line under the Print button.

- [ ] **Step 4: Run web checks and bundle size**

Run: `cd web && npm test && npx svelte-check && npm run build`
Expected: all pass, 0 errors, JS ≤ 100 kB and CSS ≤ 15 kB in the build output.

- [ ] **Step 5: Commit** `feat(web): manage users and show quota on print`

---

## Final checks (after Task 8)

- `GOARCH=amd64 go test ./...` → all ok. `cd web && npm test && npx svelte-check && npm run build` → green, within budget.
- Manual run against the mock API, or with the real binary on the Pi. Check that:
  - The admin adds a user and that user logs in.
  - A token works with `curl`.
  - `TRUSTED_NETWORKS` set to the LAN lets a phone print as the guest without logging in, and the same phone over a tunnel is asked to log in.
- Out of scope, so do not build: the `settings` resource (AirPrint, M4), per-printer defaults (M3), SSO, and notifications.

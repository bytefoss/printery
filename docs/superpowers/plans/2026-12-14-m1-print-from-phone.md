# OnlinePrinter Milestone 1 ("Print from your phone") Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One container that, after `docker compose up`, lets an admin create the account, find or
add a network printer, give it a name, upload a PDF/image/text file from a phone, print it with the
printer's supported options, and watch the job in a live queue.

**Architecture:** A single Go binary (`net/http`, SQLite) embeds a Svelte SPA and supervises a
private `cupsd` that listens only on a Unix socket. Printer mutations and printing go through the
CUPS CLI (`lpadmin`, `lp`, `cancel`); printer capabilities come from IPP `Get-Printer-Attributes`
sent straight to the printer; job state comes from IPP `Get-Jobs` against the local cupsd. Discovery
browses mDNS from Go. The app DB is the source of truth, and CUPS queues are rebuilt from it at
every start.

**Tech Stack:** Go ≥ 1.24 (stdlib router), `modernc.org/sqlite`, `golang.org/x/crypto/argon2`,
`github.com/phin1x/go-ipp`, `github.com/brutella/dnssd`, `github.com/pdfcpu/pdfcpu`; Svelte 5 +
Vite + Vitest (`pdfjs-dist` arrives in M3); Debian bookworm-slim with `cups`, `cups-client`,
`cups-filters`, `cups-ipp-utils`, `tini`.

**Spec:** `docs/superpowers/specs/2026-12-14-onlineprinter-design.md`

## Roadmap (one plan per milestone; only M1 is detailed here)

| Milestone | Delivers (spec sections) |
|---|---|
| **M1 Print from your phone** (this plan) | Container + cupsd, first-run setup, login, rate limiting, discovery, manual add, rename/remove, capabilities, upload PDF/JPEG/PNG/text, print options, live queue, cancel, history, reprint, retention, `/healthz`, mobile UI. (2, 3, 5, 6.1 minus PPD, 6.2 capabilities, 6.3 login/sessions/CSRF, 6.4 minus office, 6.5 minus quota/test page, 6.6, 6.7, 7 partial, 8 slim image) |
| M2 Users and access | User management, roles in UI, quotas, trusted networks/proxies + guest, API tokens, OpenAPI, `TLS_CERT_FILE`/`TLS_KEY_FILE`. (6.3 rest, 6.5 quota, 6.10, 6.11 TLS) |
| M3 Printer polish | Preview with pdf.js, status/ink/errors, per-printer defaults, test page, vendor PPD upload, office conversion + `full` image. (6.1 PPD, 6.2 status, 6.4 office, 6.5 test page) |
| M4 Phone and sharing | PWA, share target, camera capture, AirPrint re-share + tracking foreign jobs, `CUPS_PORT`. (6.6 foreign jobs, 6.9, 6.11) |
| M5 Scanning | Devices with scanner part, eSCL client, scan sessions, PDF/image/ZIP download, lock, scan log. (6.12, 6.13) |
| M6 Release | Multi-arch CI for `latest`/`full`, GHCR + Docker Hub tags, README + Cloudflare/Tailscale guides, Playwright e2e. (8, 9) |

## Global Constraints

- All state under `DATA_DIR` (default `/data`): `onlineprinter.db`, `uploads/`. Nothing else is persisted.
- Env defaults in M1: `PORT=8080`, `DATA_DIR=/data`, `MAX_UPLOAD_MB=50` (per file), `FILE_RETENTION=24h` (`0` = delete when the job ends), `SESSION_DAYS=30`, `TZ=UTC`, `LOG_LEVEL=info`, `CUPS_SERVER=/run/cups/cups.sock`.
- `CGO_ENABLED=0`; every Go dependency must be pure Go.
- Container runs with `network_mode: host`; cupsd listens **only** on `/run/cups/cups.sock`, with `WebInterface No` and `Browsing No`.
- Passwords: argon2id, PHC string, m=19456 KiB, t=2, p=1, 16-byte salt, 32-byte key. Minimum length 8.
- Usernames: 1–64 chars of `[A-Za-z0-9._-]`, case-insensitive unique.
- Session: 32 random bytes, base64url, in cookie `op_session` (`HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` when `r.TLS != nil`); only the SHA-256 hash is stored. Sliding 30-day expiry, refreshed when less than half remains.
- CSRF: cookie-authenticated non-GET/HEAD requests must carry `X-Requested-With: onlineprinter`, else 403.
- Login backoff, tracked per client IP and per username: the first 5 failures are free; each further failure doubles a lockout starting at 1 s, capped at 15 min; success resets. Locked requests get 429 with `Retry-After`.
- Accepted upload kinds in M1: PDF, JPEG, PNG, UTF-8 text, detected from content (magic bytes), never from the extension.
- API: JSON under `/api/v1`. Errors are `{"error": "<human message>"}` with the right status code.
- Roles: printer add/rename/remove and "all jobs" are admin-only from M1 on, even though M1 only has the admin.
- Commits: Conventional Commits (`feat(scope): …`).
- Real-hardware mDNS can't be tested on Docker Desktop (Windows/Mac). Manual end-to-end runs on a Linux host or Pi.

## Review Focus

1. **Printer unreachable** when adding, refreshing capabilities, or after a job is submitted. Expect a clear 502 message on add/refresh, and a job that ends `failed` with CUPS's reason, not one stuck in `printing`. Test owner: Task 7, Task 12.
2. **Bad page ranges** (`"5-2"`, `"0"`, `"1-999"` on a 3-page file, `"a"`, `""` meaning all). Expect 400 with a message naming the bad part, never a CUPS error. Test owner: Task 11.
3. **Lying or broken files**: a `.pdf` that's actually a ZIP, an empty file, an encrypted PDF, a corrupt PDF. Expect 415/422 at upload, with nothing left on disk. Test owner: Task 10.
4. **Oversized upload**: a 51 MB file with the default limit. Expect 413, streaming stopped at the limit, and no partial file left. Test owner: Task 10.
5. **Two setup requests at once**: exactly one succeeds, and the other gets 404. Test owner: Task 3.

---

## File Structure

```
go.mod                              module onlineprinter
cmd/onlineprinter/main.go           wiring: config → db → cups supervisor → services → http
internal/config/config.go           Config, Load(getenv)
internal/db/db.go                   Open(path) + embedded migrations runner
internal/db/migrations/0001_init.sql
internal/auth/password.go           HashPassword, VerifyPassword
internal/auth/store.go              users + sessions persistence, CreateFirstAdmin
internal/auth/ratelimit.go          Limiter
internal/auth/middleware.go         session middleware, RequireUser, RequireAdmin, CSRF, UserFrom
internal/auth/handlers.go           /setup, /auth/*, /me
internal/httpapi/httpapi.go         WriteJSON, WriteError, DecodeJSON, ClientIP
internal/server/server.go           builds the mux, /healthz, SPA fallback
internal/cups/cli.go                Runner, Client (AddQueue, RemoveQueue, Print, Cancel)
internal/cups/jobs.go               JobLister via IPP Get-Jobs on the socket
internal/cups/supervisor.go         starts/restarts cupsd, Healthy()
internal/ipp/printer.go             Query(uri) → Capabilities
internal/ipp/probe.go               ProbeHost(host) → uri
internal/discovery/discovery.go     Browser interface, dnssd impl, Merge
internal/printers/store.go          devices+printers rows
internal/printers/service.go        Add, Rename, Remove, List, Reconcile, Capabilities
internal/printers/handlers.go
internal/files/sniff.go             Sniff
internal/files/files.go             Store: Save (limit), PageCount, ToPDF(text)
internal/files/handlers.go
internal/files/janitor.go
internal/jobs/options.go            Options, Validate, LpArgs, ParseRanges
internal/jobs/service.go            Submit, Cancel, Reprint, List
internal/jobs/poller.go             CUPS state → job state, notifies Hub
internal/jobs/sse.go                Hub + /jobs/events
internal/jobs/handlers.go
web/                                Svelte 5 + Vite app; web/embed.go embeds web/dist
docker/Dockerfile                   targets: web, build, test, runtime
docker/cupsd.conf
docker-compose.yml                  example for users
docker-compose.test.yml             integration test runner
```

---

### Task 1: Scaffold and config

**Files:**
- Create: `go.mod`, `cmd/onlineprinter/main.go`, `internal/config/config.go`, `.gitignore`, `.editorconfig`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces: `type Config struct { Port int; DataDir string; MaxUploadBytes int64; FileRetention time.Duration; SessionTTL time.Duration; CupsServer string; LogLevel slog.Level }` and `func Load(getenv func(string) string) (Config, error)`.

- [ ] **Step 1:** `git init`, then commit the existing `docs/` as `docs: add design spec and M1 plan`.
- [ ] **Step 2: Write failing tests**

```go
func TestLoadDefaults(t *testing.T) {
    c, err := Load(func(string) string { return "" })
    require.NoError(t, err)
    assert.Equal(t, 8080, c.Port)
    assert.Equal(t, "/data", c.DataDir)
    assert.Equal(t, int64(50<<20), c.MaxUploadBytes)
    assert.Equal(t, 24*time.Hour, c.FileRetention)
    assert.Equal(t, 30*24*time.Hour, c.SessionTTL)
    assert.Equal(t, "/run/cups/cups.sock", c.CupsServer)
}
func TestLoadRetentionZero(t *testing.T)  // FILE_RETENTION=0 → 0, no error
func TestLoadRejectsBad(t *testing.T)     // PORT=abc, MAX_UPLOAD_MB=-1, FILE_RETENTION=soon → error naming the variable
```
Use `github.com/stretchr/testify` for assertions in all Go tests (test-only dependency).

- [ ] **Step 3:** Run `go test ./internal/config/...`. Expect FAIL (undefined `Load`).
- [ ] **Step 4:** Implement `Load`. `main.go` loads config, sets up `slog` JSON logging at `LogLevel`, and exits non-zero with the error on bad config.
- [ ] **Step 5:** Run `go test ./internal/config/...`. Expect PASS.
- [ ] **Step 6:** Commit `feat(config): load settings from environment`.

### Task 2: Database and migrations

**Files:**
- Create: `internal/db/db.go`, `internal/db/migrations/0001_init.sql`
- Test: `internal/db/db_test.go`

**Interfaces:**
- Produces: `func Open(path string) (*sql.DB, error)`. It opens with `_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`, applies the embedded `migrations/*.sql` in name order inside transactions, and records them in `schema_migrations(name TEXT PRIMARY KEY)`.

Schema `0001_init.sql` (exact columns, which later tasks rely on):
```sql
CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL, role TEXT NOT NULL CHECK (role IN ('admin','user')),
  is_guest INTEGER NOT NULL DEFAULT 0, monthly_page_quota INTEGER, created_at INTEGER NOT NULL);
CREATE TABLE sessions (token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE devices (id TEXT PRIMARY KEY, name TEXT NOT NULL, uuid TEXT UNIQUE, host TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE printers (device_id TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE, uri TEXT NOT NULL,
  capabilities_json TEXT, capabilities_at INTEGER, defaults_json TEXT, ppd_path TEXT, airprint_shared INTEGER NOT NULL DEFAULT 0);
CREATE TABLE files (id TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  original_name TEXT NOT NULL, kind TEXT NOT NULL, size INTEGER NOT NULL, pages INTEGER NOT NULL,
  path TEXT NOT NULL, print_path TEXT NOT NULL, created_at INTEGER NOT NULL, deleted_at INTEGER);
CREATE TABLE jobs (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL, owner_label TEXT,
  device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE, file_id TEXT REFERENCES files(id),
  cups_job_id INTEGER, options_json TEXT NOT NULL, pages_charged INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL CHECK (state IN ('queued','printing','done','failed','cancelled')), state_reason TEXT,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX jobs_cups ON jobs(cups_job_id);
CREATE INDEX jobs_user ON jobs(user_id, created_at);
```
Times are Unix seconds. `print_path` is the file handed to `lp` (equal to `path` except for text, which becomes PDF).

- [ ] **Step 1: Failing tests:** `TestOpenAppliesMigrationsOnce` (open twice on the same temp file; `schema_migrations` has 1 row; `users` exists) and `TestForeignKeysOn` (deleting a user deletes their sessions).
- [ ] **Step 2:** Run `go test ./internal/db/...`. Expect FAIL.
- [ ] **Step 3:** Implement `Open` with `embed.FS`.
- [ ] **Step 4:** Run `go test ./internal/db/...`. Expect PASS.
- [ ] **Step 5:** Commit `feat(db): sqlite with embedded migrations`.

### Task 3: Passwords, users, first-run setup, sessions

**Files:**
- Create: `internal/auth/password.go`, `internal/auth/store.go`
- Test: `internal/auth/password_test.go`, `internal/auth/store_test.go`

**Interfaces:**
- Consumes: `db.Open`.
- Produces:
  - `func HashPassword(pw string) (string, error)`; `func VerifyPassword(phc, pw string) (bool, error)`
  - `type User struct { ID int64; Username string; Role string; IsGuest bool }`; `func (u User) IsAdmin() bool`
  - `type Store struct{ DB *sql.DB; Now func() time.Time; SessionTTL time.Duration }`
  - `var ErrSetupDone, ErrInvalidUsername, ErrWeakPassword, ErrBadCredentials, ErrNoSession error`
  - `(s *Store) SetupNeeded(ctx) (bool, error)`
  - `(s *Store) CreateFirstAdmin(ctx, username, pw string) (User, error)`. A single `INSERT … SELECT … WHERE NOT EXISTS (SELECT 1 FROM users)`; 0 rows affected → `ErrSetupDone`.
  - `(s *Store) Authenticate(ctx, username, pw string) (User, error)`. Runs a dummy verify when the user is missing, so timing doesn't reveal which usernames exist.
  - `(s *Store) NewSession(ctx, userID int64) (token string, err error)`; `(s *Store) UserForToken(ctx, token string) (User, error)` (slides expiry per Global Constraints); `(s *Store) DeleteSession(ctx, token string) error`

- [ ] **Step 1: Failing tests**

```go
func TestHashVerify(t *testing.T)               // round trip true; wrong pw false; hash starts "$argon2id$v=19$m=19456,t=2,p=1$"
func TestCreateFirstAdminOnce(t *testing.T)     // first → role "admin"; second → ErrSetupDone
func TestCreateFirstAdminConcurrent(t *testing.T) {
    // 10 goroutines call CreateFirstAdmin with different names
    // exactly 1 nil error, 9 ErrSetupDone; SELECT COUNT(*) FROM users == 1
}
func TestUsernameAndPasswordRules(t *testing.T) // "a b" → ErrInvalidUsername; 65 chars → ErrInvalidUsername; "short" → ErrWeakPassword
func TestSessionLifecycle(t *testing.T)         // NewSession → UserForToken ok; after Now advances 31 days → ErrNoSession; DeleteSession → ErrNoSession
func TestSessionSlides(t *testing.T)            // at day 16 UserForToken extends expires_at to day 46
func TestTokenNotStoredPlain(t *testing.T)      // sessions.token_hash != token
```
- [ ] **Step 2:** Run `go test ./internal/auth/...`. Expect FAIL.
- [ ] **Step 3:** Implement. Use `crypto/subtle.ConstantTimeCompare` in `VerifyPassword`.
- [ ] **Step 4:** Run `go test ./internal/auth/... -race`. Expect PASS.
- [ ] **Step 5:** Commit `feat(auth): users, first-run admin, sessions`.

### Task 4: HTTP basics, rate limiting, auth middleware and endpoints, health

**Files:**
- Create: `internal/httpapi/httpapi.go`, `internal/auth/ratelimit.go`, `internal/auth/middleware.go`, `internal/auth/handlers.go`, `internal/server/server.go`
- Modify: `cmd/onlineprinter/main.go`
- Test: `internal/auth/ratelimit_test.go`, `internal/auth/handlers_test.go`, `internal/server/server_test.go`

**Interfaces:**
- Consumes: `auth.Store`.
- Produces:
  - `httpapi.WriteJSON(w, status int, v any)`, `httpapi.WriteError(w, status int, msg string)`, `httpapi.DecodeJSON(r, dst any) error` (1 MiB cap, unknown fields rejected), `httpapi.ClientIP(r) netip.Addr` (M1: from `RemoteAddr`; M2 replaces it with trusted-proxy logic).
  - `type Limiter struct{...}`; `NewLimiter() *Limiter`; `(l) Check(key string, now time.Time) (retryAfter time.Duration)`; `(l) Fail(key, now)`; `(l) Reset(key)`.
  - `type Middleware struct{ Store *Store }`; `(m) Session(next http.Handler) http.Handler` (loads the user into the context, enforces CSRF); `RequireUser(next)`, `RequireAdmin(next)`; `func UserFrom(ctx) (User, bool)`.
  - Routes: `GET /api/v1/setup/status → {"needed":bool}`, `POST /api/v1/setup {username,password} → 201 {user}` (404 once set up), `POST /api/v1/auth/login → 200 {user}` + cookie, `POST /api/v1/auth/logout → 204`, `GET /api/v1/me → {user}`. While setup is needed, every `/api/v1/*` except the `setup/*` routes returns `409 {"error":"setup required"}`.
  - `server.New(deps Deps) http.Handler`, with `type Deps struct{ Auth *auth.Store; Healthy func() error; Mount func(mux *http.ServeMux, mw *auth.Middleware); Web fs.FS }`. `GET /healthz` → 200 `ok` or 503 with the error text.

- [ ] **Step 1: Failing tests**

```go
func TestLimiterBackoff(t *testing.T) {
    // 5 Fail → Check == 0; 6th Fail → Check == 1s; 7th → 2s; ... capped at 15m; Reset → 0
}
func TestLoginLockedReturns429(t *testing.T)   // after 6 bad logins for "admin": 429 + Retry-After header
func TestLoginLockPerIPAndPerUser(t *testing.T) // locking user "a" from IP1 also blocks "a" from IP2; IP1 locked for user "b" too
func TestSetupFlow(t *testing.T)               // status needed=true; POST setup 201; status needed=false; POST setup again 404
func TestSetupRequiredGate(t *testing.T)       // before setup, GET /api/v1/me → 409
func TestCSRFHeaderRequired(t *testing.T)      // logged-in POST /auth/logout without header → 403; with header → 204
func TestCookieFlags(t *testing.T)             // Set-Cookie has HttpOnly, SameSite=Lax, Path=/; no Secure over plain HTTP
func TestHealthz(t *testing.T)                 // Healthy returns nil → 200; returns err → 503
```
- [ ] **Step 2:** Run `go test ./internal/... -race`. Expect FAIL.
- [ ] **Step 3:** Implement. `main.go` wires config → `db.Open(DataDir/onlineprinter.db)` → `auth.Store` → `server.New` → `http.Server` with `ReadHeaderTimeout: 10s`, plus graceful shutdown on SIGTERM.
- [ ] **Step 4:** Run `go test ./internal/... -race`. Expect PASS.
- [ ] **Step 5:** Commit `feat(auth): login, setup and session endpoints with backoff`.

### Task 5: CUPS client (CLI) and job lister

**Files:**
- Create: `internal/cups/cli.go`, `internal/cups/jobs.go`
- Test: `internal/cups/cli_test.go`

**Interfaces:**
- Produces:
  - `type Runner interface { Run(ctx context.Context, name string, args ...string) ([]byte, error) }`, plus `ExecRunner{Env []string}`, which sets `CUPS_SERVER` and returns stderr inside the error.
  - `type Client struct{ R Runner }`
  - `(c) AddQueue(ctx, id, uri, ppdPath string) error` → `lpadmin -p <id> -E -v <uri> -m everywhere`, or `-P <ppdPath>` when ppdPath != "".
  - `(c) RemoveQueue(ctx, id string) error` → `lpadmin -x <id>`; "does not exist" is treated as success.
  - `(c) Print(ctx, queue, file, title string, args []string) (int, error)` → `lp -d <queue> -t <title> <args...> -- <file>`, parsing the job id.
  - `(c) Cancel(ctx, cupsJobID int) error` → `cancel <id>`.
  - `func ParseRequestID(out []byte) (int, error)` parses `request id is p_ab12cd-17 (1 file(s))` → 17.
  - `type CupsJob struct{ ID int; Queue string; State int; Reasons []string; Message string }`; `type JobLister interface{ Jobs(ctx) ([]CupsJob, error) }`; `IPPJobLister{Socket string}`, which uses go-ipp over the socket: `Get-Jobs` with `which-jobs=all`, `requested-attributes = job-id, job-state, job-state-reasons, job-printer-state-message, job-printer-uri`.

- [ ] **Step 1: Failing tests** with a fake Runner that records calls:

```go
func TestAddQueueArgs(t *testing.T)    // want ["lpadmin","-p","p_ab12cd","-E","-v","ipp://10.0.0.5/ipp/print","-m","everywhere"]
func TestAddQueueWithPPD(t *testing.T) // "-P","/data/ppd/p_ab12cd.ppd" instead of "-m","everywhere"
func TestParseRequestID(t *testing.T)  // ok case → 17; "lp: error" → error
func TestPrintPassesFileAfterDoubleDash(t *testing.T) // file named "-n 99.pdf" can't become an option
func TestRemoveQueueMissingIsOK(t *testing.T)
```
- [ ] **Step 2:** Run `go test ./internal/cups/...`. Expect FAIL.
- [ ] **Step 3:** Implement. Queue ids match `^p_[a-z0-9]{8}$`; validate this before running any command.
- [ ] **Step 4:** Run `go test ./internal/cups/...`. Expect PASS.
- [ ] **Step 5:** Commit `feat(cups): queue, print and cancel through the CUPS CLI`.

### Task 6: Container, cupsd supervisor, integration harness

**Files:**
- Create: `internal/cups/supervisor.go`, `docker/Dockerfile`, `docker/cupsd.conf`, `docker-compose.yml`, `docker-compose.test.yml`, `internal/cups/integration_test.go` (build tag `integration`), `web/embed.go` (placeholder `dist/index.html` until Task 14)
- Modify: `cmd/onlineprinter/main.go`

**Interfaces:**
- Produces: `type Supervisor struct{ Cmd func() *exec.Cmd; Socket string; Log *slog.Logger }`; `(s) Start(ctx) error` (returns once the socket accepts connections, timeout 15 s); it restarts cupsd with 1 s → 30 s backoff if cupsd exits; `(s) Healthy() error` dials the socket.
- `cupsd.conf`: `Listen /run/cups/cups.sock`, `WebInterface No`, `Browsing No`, `DefaultAuthType None`, `<Location />` `Order allow,deny` + `Allow localhost`, `MaxJobs 500`, `PreserveJobHistory 1h`, `LogLevel warn`, `ErrorLog stderr`, `AccessLog none`.
- Dockerfile targets: `web` (node:22-alpine, `npm ci && npm run build`), `build` (golang:1.24-bookworm, copies `web/dist`, `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"`), `test` (golang:1.24-bookworm + cups, cups-client, cups-filters, cups-ipp-utils; runs `go test -tags integration ./...`), `runtime` (debian:bookworm-slim + cups, cups-client, cups-filters, tini, ca-certificates; `ENTRYPOINT ["tini","--","/usr/local/bin/onlineprinter"]`; `VOLUME /data`; `HEALTHCHECK CMD wget -qO- http://127.0.0.1:${PORT:-8080}/healthz || exit 1`. Install `wget` or use `onlineprinter healthcheck`; pick the subcommand to keep the image smaller).
- `docker-compose.yml`: service `onlineprinter`, `network_mode: host`, `volumes: [./data:/data]`, `restart: unless-stopped`, commented env examples.

- [ ] **Step 1: Failing integration test** (`//go:build integration`):

```go
func TestCupsRoundTrip(t *testing.T) {
    // start supervisor; start `ippeveprinter -p 8631 -f application/pdf,image/jpeg,image/png "Test Printer"` as a subprocess
    // AddQueue("p_test0001", "ipp://localhost:8631/ipp/print", "")
    // Print a 1-page PDF fixture → id > 0
    // poll IPPJobLister.Jobs until job id reaches state 9 (completed) within 30s
    // RemoveQueue
}
func TestSupervisorRestartsCupsd(t *testing.T) // kill cupsd pid → Healthy() becomes nil again within 5s
```
- [ ] **Step 2:** Run `docker compose -f docker-compose.test.yml run --rm test`. Expect FAIL.
- [ ] **Step 3:** Implement the supervisor and Docker files; `main.go` starts the supervisor before the HTTP server and passes `Healthy` to `server.Deps`.
- [ ] **Step 4:** Run `docker compose -f docker-compose.test.yml run --rm test`. Expect PASS. Also run `docker build -f docker/Dockerfile --target runtime -t onlineprinter:dev .` and confirm the image is ≤ 250 MB compressed (`docker save onlineprinter:dev | gzip | wc -c`).
- [ ] **Step 5:** Commit `build(docker): runtime image with supervised cupsd and integration tests`.

### Task 7: Printer capabilities and manual probe (IPP)

**Files:**
- Create: `internal/ipp/printer.go`, `internal/ipp/probe.go`
- Test: `internal/ipp/printer_test.go`, plus a case in `internal/cups/integration_test.go`

**Interfaces:**
- Produces:
  - `type Capabilities struct { MakeModel string; UUID string; Sides []string; ColorModes []string; Media []string; MediaDefault string; MaxCopies int; NumberUp []int; Qualities []int; Orientations []int; FitToPage bool; Collate bool; DocumentFormats []string }` (JSON tags in snake_case; stored in `printers.capabilities_json`).
  - `func ParseCapabilities(attrs ipp.Attributes) Capabilities` (pure, unit-tested).
  - `func Query(ctx context.Context, uri string) (Capabilities, error)` → `Get-Printer-Attributes`, `requested-attributes=all`; TLS for `ipps` with `InsecureSkipVerify` (printers use self-signed certs; comment why); 10 s timeout. Network errors (dial, timeout, TLS) are returned wrapping `ErrUnreachable`.
  - `func ProbeHost(ctx context.Context, host string, query func(context.Context, string) (Capabilities, error)) (uri string, caps Capabilities, err error)`. Tries `ipps://host/ipp/print`, `ipp://host/ipp/print`, `ipp://host:631/ipp/print` in order. If `host` already starts with `ipp://` or `ipps://`, it is tried as-is only. `var ErrUnreachable`.
  - Mapping rules: `FitToPage` = `print-scaling-supported` contains `fit` **or** `fit-to-page-supported`; `Collate` = `multiple-document-handling-supported` contains `separate-documents-collated-copies`; `MaxCopies` = upper bound of `copies-supported`, default 1.

- [ ] **Step 1: Failing tests**

```go
func TestParseCapabilitiesColorLaser(t *testing.T) // fixture attrs → Sides {"one-sided","two-sided-long-edge","two-sided-short-edge"}, ColorModes {"color","monochrome"}, MaxCopies 99
func TestParseCapabilitiesMonoSimplex(t *testing.T) // only one-sided, only monochrome → Sides len 1, ColorModes {"monochrome"}
func TestProbeOrder(t *testing.T)                   // fake query fails ipps, succeeds ipp → returns "ipp://h/ipp/print"; call order asserted
func TestProbeAllFail(t *testing.T)                 // → errors.Is(err, ErrUnreachable)
func TestProbeExplicitURI(t *testing.T)             // "ipp://h:8000/x" → only that URI tried
```
Integration: `Query("ipp://localhost:8631/ipp/print")` against ippeveprinter returns non-empty `Media` and `DocumentFormats`.
- [ ] **Step 2:** Run `go test ./internal/ipp/...`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/ipp/...` and the integration suite. Expect PASS.
- [ ] **Step 5:** Commit `feat(ipp): read printer capabilities and probe hosts`.

### Task 8: Discovery

**Files:**
- Create: `internal/discovery/discovery.go`
- Test: `internal/discovery/discovery_test.go`

**Interfaces:**
- Produces:
  - `type Found struct { Name, Host string; Port int; UUID, URI string; Secure bool }` (`URI` is built from the TXT `rp`, default `ipp/print`, and `ipps` when secure).
  - `type Browser interface { Browse(ctx context.Context, d time.Duration) ([]Found, error) }`; `DNSSDBrowser{}` browses `_ipp._tcp.local.` and `_ipps._tcp.local.` with `brutella/dnssd`, returning when `d` elapses (default 4 s).
  - `func Merge(in []Found) []Found` merges by UUID (TXT `UUID`, lowercased, `urn:uuid:` stripped), else by host. It prefers the `ipps` record and sorts by Name.

- [ ] **Step 1: Failing tests**

```go
func TestMergePrefersIPPS(t *testing.T)    // same UUID ipp+ipps → 1 entry, Secure true, URI "ipps://..."
func TestMergeByHostWithoutUUID(t *testing.T)
func TestMergeNormalizesUUID(t *testing.T) // "urn:uuid:ABC" and "abc" merge
func TestURIFromTXT(t *testing.T)          // rp="ipp/print" port 631 → "ipp://host:631/ipp/print"
```
- [ ] **Step 2:** Run `go test ./internal/discovery/...`. Expect FAIL.
- [ ] **Step 3:** Implement. The `dnssd` browse opens its socket with port reuse (library default); comment that this must coexist with a host avahi.
- [ ] **Step 4:** Run `go test ./internal/discovery/...`. Expect PASS.
- [ ] **Step 5:** Commit `feat(discovery): browse IPP printers over mDNS`.

### Task 9: Printers service and API

**Files:**
- Create: `internal/printers/store.go`, `internal/printers/service.go`, `internal/printers/handlers.go`
- Modify: `cmd/onlineprinter/main.go` (calls `Reconcile` after cupsd starts; mounts routes)
- Test: `internal/printers/service_test.go`, `internal/printers/handlers_test.go`

**Interfaces:**
- Consumes: `cups.Client`, `ipp.Query`, `ipp.ProbeHost`, `discovery.Browser`, `discovery.Merge`, `auth.RequireAdmin`.
- Produces:
  - `type Printer struct { ID, Name, URI, Host, UUID string; Capabilities *ipp.Capabilities; CapabilitiesAt time.Time }`
  - `type Service struct{ DB *sql.DB; Cups *cups.Client; Query func(context.Context,string)(ipp.Capabilities,error); Browser discovery.Browser; Now func() time.Time }`
  - `(s) List(ctx) ([]Printer, error)`; `(s) Get(ctx, id) (Printer, error)`; `var ErrNotFound, ErrDuplicate`
  - `(s) Add(ctx, name, uri string) (Printer, error)`. It queries capabilities first (unreachable → wrapped `ipp.ErrUnreachable`), dedupes by UUID then URI (`ErrDuplicate`), generates id `p_` + 8 random `[a-z0-9]`, runs `AddQueue`, and inserts devices + printers rows in one transaction. If the DB insert fails, it removes the queue.
  - `(s) Rename(ctx, id, name string) error` (name trimmed, 1–64 chars); `(s) Remove(ctx, id) error` (RemoveQueue, then delete; job history rows are removed by cascade).
  - `(s) RefreshCapabilities(ctx, id) (ipp.Capabilities, error)`
  - `(s) Reconcile(ctx) error`. For every DB printer it runs `AddQueue` (idempotent), logging and continuing on per-printer error, so offline printers still get queues.
  - `(s) Discover(ctx) ([]DiscoveredPrinter, error)`, where `DiscoveredPrinter{ discovery.Found; AddedAs string }` (`AddedAs` is the printer id if it's already added, matched by UUID then URI). When an added printer's UUID shows up at a **different URI** (its IP address changed), it updates `printers.uri` and `devices.host` and re-runs `AddQueue`, so jobs follow the printer.
  - Routes: `GET /api/v1/printers` (user), `GET /api/v1/printers/{id}` (user), `GET /api/v1/discovery` (user), `POST /api/v1/printers/probe {host}` (admin) → `{uri, capabilities}`, `POST /api/v1/printers {name, uri}` (admin) → 201, `PATCH /api/v1/printers/{id} {name}` (admin), `DELETE /api/v1/printers/{id}` (admin) → 204, `POST /api/v1/printers/{id}/capabilities/refresh` (admin). Status codes: unreachable 502, duplicate 409, not found 404, bad name 400.

- [ ] **Step 1: Failing tests** (fake Runner, fake Query, fake Browser, temp DB)

```go
func TestAddCreatesQueueAndRows(t *testing.T)
func TestAddUnreachableCreatesNothing(t *testing.T) // Query error → 0 rows, no lpadmin call
func TestAddDuplicateUUID(t *testing.T)             // same UUID, different URI → ErrDuplicate
func TestAddRollsBackQueueOnDBError(t *testing.T)
func TestReconcileContinuesPastFailure(t *testing.T) // 2 printers, first AddQueue fails → second still called, err nil
func TestDiscoverMarksAdded(t *testing.T)
func TestDiscoverFollowsAddressChange(t *testing.T) // same UUID, new host → uri updated, AddQueue called with new uri, no duplicate
func TestPrinterMutationsAdminOnly(t *testing.T)    // user-role session → 403 on POST/PATCH/DELETE
func TestAddUnreachableIs502(t *testing.T)
```
- [ ] **Step 2:** Run `go test ./internal/printers/...`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/printers/... -race`. Expect PASS.
- [ ] **Step 5:** Commit `feat(printers): add, rename, remove and discover printers`.

### Task 10: Files: upload, sniffing, page count, text to PDF

**Files:**
- Create: `internal/files/sniff.go`, `internal/files/files.go`, `internal/files/handlers.go`
- Test: `internal/files/sniff_test.go`, `internal/files/files_test.go`, `internal/files/handlers_test.go`, fixtures in `internal/files/testdata/` (1-page PDF, 3-page PDF, encrypted PDF, truncated PDF, JPEG, PNG, UTF-8 text, ZIP renamed `.pdf`)

**Interfaces:**
- Produces:
  - `type Kind string` with `KindPDF="pdf"`, `KindJPEG="jpeg"`, `KindPNG="png"`, `KindText="text"`; `func Sniff(head []byte) (Kind, bool)` (≤ 512 bytes. Text = valid UTF-8 with no NUL and no other magic match).
  - `type File struct { ID, OriginalName string; Kind Kind; Size int64; Pages int; Path, PrintPath string; UserID int64; CreatedAt time.Time }`
  - `type Store struct{ DB *sql.DB; Dir string; MaxBytes int64; ToPDF func(ctx context.Context, src, dst string) error; Now func() time.Time }`
  - `(s) Save(ctx, userID int64, name string, r io.Reader) (File, error)`. It streams to `Dir/<id>` through `io.LimitReader(MaxBytes+1)`; over the limit → `ErrTooLarge`; empty → `ErrEmpty`; unknown kind → `ErrUnsupported`. PDF: page count via pdfcpu; encrypted → `ErrEncrypted`, unreadable → `ErrCorrupt`. Images: pages = 1. Text: `ToPDF` → `<id>.pdf`, pages counted from the result. **On any error every file written is removed.** `id` = 16 random bytes hex.
  - `(s) Get(ctx, id string) (File, error)`, scoped by caller in handlers (owner or admin).
  - `CupsfilterToPDF(ctx, src, dst)` runs `cupsfilter -m application/pdf -i text/plain <src>` with stdout to `dst`.
  - Routes: `POST /api/v1/files` (multipart, one or more `file` parts; `http.MaxBytesReader` at `MaxBytes*count+1MiB` overall, and the per-file check in `Save`) → 201 `[{id, name, kind, pages, size}]`; errors: 413 too large, 415 unsupported/empty, 422 encrypted/corrupt, all with a message that names the file. `GET /api/v1/files/{id}/content` (owner or admin) serves the print file with `Content-Type` from the kind and `Content-Disposition: inline`.

- [ ] **Step 1: Failing tests**

```go
func TestSniff(t *testing.T)                   // table over fixtures; zip-renamed-pdf → (_, false)
func TestSaveCountsPDFPages(t *testing.T)      // 3-page fixture → Pages 3
func TestSaveRejectsEncrypted(t *testing.T)    // ErrEncrypted; Dir is empty afterwards
func TestSaveRejectsCorrupt(t *testing.T)      // ErrCorrupt; Dir empty
func TestSaveRejectsEmpty(t *testing.T)
func TestSaveTooLarge(t *testing.T)            // MaxBytes=1024, 2048-byte reader → ErrTooLarge; Dir empty; reader consumed ≤ 1025 bytes
func TestSaveTextConvertsToPDF(t *testing.T)   // fake ToPDF writes the 1-page fixture → PrintPath ends ".pdf", Pages 1
func TestUploadHandlerStatusCodes(t *testing.T) // 413/415/422 mapping; other user's file → 404 on GET content
```
- [ ] **Step 2:** Run `go test ./internal/files/...`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/files/... -race`. Expect PASS. Add a `cupsfilter` round trip to the integration suite (text fixture → valid PDF).
- [ ] **Step 5:** Commit `feat(files): validated uploads with page counting`.

### Task 11: Print options

**Files:**
- Create: `internal/jobs/options.go`
- Test: `internal/jobs/options_test.go`

**Interfaces:**
- Consumes: `ipp.Capabilities`.
- Produces:
  - `type Options struct { Copies int; PageRanges string; Sides, ColorMode, Media string; Orientation int; NumberUp int; FitToPage, Collate bool; Quality int }` (JSON snake_case; zero value = "printer default / not sent").
  - `func ParseRanges(s string, pages int) (selected int, err error)`. `""` = all. Syntax `N`, `N-M`, comma-separated, spaces ignored. Errors for N<1, N>M, M>pages, non-numeric; the error text quotes the bad part.
  - `func Validate(o Options, c ipp.Capabilities, pages int) error`. Copies 1..MaxCopies; each non-empty string/non-zero int must be in the matching capability list (`ErrUnsupportedOption` naming the option); `FitToPage`/`Collate` only if supported; page ranges via `ParseRanges`.
  - `func LpArgs(o Options) []string` → `-n <copies>` (when >1), `-o page-ranges=…`, `-o sides=…`, `-o print-color-mode=…`, `-o media=…`, `-o orientation-requested=…`, `-o number-up=…`, `-o fit-to-page`, `-o print-quality=…`, `-o collate=true` (when Copies>1 and Collate), in that order, omitting zero values.

- [ ] **Step 1: Failing tests**

```go
func TestParseRanges(t *testing.T) {
    // ("",3)→3; ("1-2,3",3)→3; ("2",3)→1; (" 1 - 2 ",3)→2
    // ("5-2",9) err contains "5-2"; ("0",3) err; ("1-999",3) err contains "999"; ("a",3) err
}
func TestValidateRejectsUnsupported(t *testing.T) // Sides "two-sided-long-edge" on simplex caps → ErrUnsupportedOption mentioning "sides"
func TestValidateCopiesBounds(t *testing.T)       // 0 → ok (default); 100 with MaxCopies 99 → error
func TestLpArgsOrderAndOmission(t *testing.T)
```
- [ ] **Step 2:** Run `go test ./internal/jobs/...`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/jobs/...`. Expect PASS.
- [ ] **Step 5:** Commit `feat(jobs): validate print options against printer capabilities`.

### Task 12: Jobs: submit, cancel, reprint, poll, live updates

**Files:**
- Create: `internal/jobs/service.go`, `internal/jobs/poller.go`, `internal/jobs/sse.go`, `internal/jobs/handlers.go`
- Modify: `cmd/onlineprinter/main.go`
- Test: `internal/jobs/service_test.go`, `internal/jobs/poller_test.go`, `internal/jobs/handlers_test.go`; integration case for submit → done

**Interfaces:**
- Consumes: `printers.Service.Get`, `files.Store.Get`, `cups.Client`, `cups.JobLister`, `jobs.Validate`, `jobs.LpArgs`, `auth.UserFrom`.
- Produces:
  - `type Job struct { ID int64; UserID *int64; Username string; PrinterID, PrinterName string; FileID *string; FileName string; FileAvailable bool; Options Options; State, Reason string; CreatedAt, UpdatedAt time.Time }`
  - `type Service struct{ DB *sql.DB; Printers *printers.Service; Files *files.Store; Cups *cups.Client; Hub *Hub; Now func() time.Time }`
  - `(s) Submit(ctx, u auth.User, printerID string, fileIDs []string, o Options) ([]Job, error)`. All files must belong to `u` (admins: any) and still exist; options are validated per file against cached capabilities, refreshing once if none are cached. Then one `lp` per file in the given order, with title = original file name. A row is inserted `queued` with `cups_job_id`. If `lp` fails for one file, that row is `failed` with the CUPS message and the rest continue.
  - `(s) Cancel(ctx, u, jobID) error`: owner or admin, only from `queued`/`printing`; `ErrNotCancellable`.
  - `(s) Reprint(ctx, u, jobID) ([]Job, error)` resubmits the same printer/file/options; file gone → `ErrFileGone`.
  - `(s) List(ctx, u, all bool, limit int, before int64) ([]Job, error)`: `all` is honoured only for admins; newest first; default limit 50.
  - Poller: `type Poller struct{ DB *sql.DB; Lister cups.JobLister; Hub *Hub; Interval time.Duration /*2s*/; OnTerminal func() }`; `(p) Run(ctx)`. `OnTerminal` is called after any job reaches done/failed/cancelled (main wires it to `Janitor.Sweep` when `FILE_RETENTION=0`). It ticks only while any job is `queued`/`printing`, woken by `Hub.Kick()` on submit. State map: 3,4 → `queued`; 5,6 → `printing`; 7 → `cancelled`; 8 → `failed` (reason from `job-printer-state-message`, else reasons joined); 9 → `done`. A job missing from CUPS for 3 consecutive polls → `failed`, reason "lost by print system".
  - `type Hub struct{...}`; `(h) Publish(userID *int64, j Job)`; `(h) Kick()`; `GET /api/v1/jobs/events` (SSE): a user gets their own jobs and admins get all; event `job` with the Job JSON; `: ping` comment every 25 s.
  - Routes: `POST /api/v1/jobs {printer_id, file_ids, options}` → 201 `[Job]`; `GET /api/v1/jobs?scope=mine|all&before=<id>`; `POST /api/v1/jobs/{id}/cancel` → 204; `POST /api/v1/jobs/{id}/reprint` → 201 `[Job]`. Errors: validation 400, someone else's job/file 404, not cancellable 409, file gone 410.

- [ ] **Step 1: Failing tests**

```go
func TestSubmitOneJobPerFileInOrder(t *testing.T)    // 2 files → 2 lp calls in order, 2 rows queued
func TestSubmitPartialLpFailure(t *testing.T)        // 2nd lp errors → [queued, failed]
func TestSubmitRejectsOthersFile(t *testing.T)       // user B's file id from user A → not found
func TestSubmitInvalidRangeIs400(t *testing.T)
func TestPollerMapsStates(t *testing.T)              // fake lister 5 → printing; 9 → done; Hub got 2 publishes
func TestPollerAbortedCarriesReason(t *testing.T)    // state 8 + message "Printer not responding" → failed, reason same
func TestPollerLostJob(t *testing.T)                 // absent 3 polls → failed "lost by print system"
func TestCancelRules(t *testing.T)                   // done job → ErrNotCancellable; other user's → not found; admin ok
func TestReprintFileGone(t *testing.T)               // files.deleted_at set → ErrFileGone
func TestListScopeAllIgnoredForUsers(t *testing.T)
```
Integration: submit through the service to the ippeveprinter queue; the poller drives the job to `done` within 30 s. Then stop ippeveprinter, submit again, and expect `failed` or still `queued` with a reason within 60 s, **never** stuck `printing` once CUPS reports aborted.
- [ ] **Step 2:** Run `go test ./internal/jobs/... -race`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/jobs/... -race` and the integration suite. Expect PASS.
- [ ] **Step 5:** Commit `feat(jobs): print, cancel, reprint with live status`.

### Task 13: File retention janitor

**Files:**
- Create: `internal/files/janitor.go`
- Modify: `cmd/onlineprinter/main.go` (run at startup, then every 10 min; with `FILE_RETENTION=0` also via `Poller.OnTerminal`)
- Test: `internal/files/janitor_test.go`

**Interfaces:**
- Produces: `type Janitor struct{ DB *sql.DB; Retention time.Duration; Now func() time.Time; Log *slog.Logger }`; `(j) Sweep(ctx) (deleted int, err error)`.
  - Retention > 0: deletes files whose `created_at` < now − retention and that are not referenced by a `queued`/`printing` job.
  - Retention == 0: deletes files whose every referencing job is terminal, plus unreferenced files older than 1 h (uploaded but never printed).
  - Deletion removes `path` and `print_path` from disk (a missing file is OK) and sets `deleted_at`. Rows stay, so history shows "file deleted".

- [ ] **Step 1: Failing tests**

```go
func TestSweepOldFiles(t *testing.T)            // 25h old → deleted from disk and deleted_at set; 23h old kept
func TestSweepKeepsActiveJobFiles(t *testing.T) // 25h old but job printing → kept
func TestSweepZeroRetention(t *testing.T)       // job done → deleted immediately; job queued → kept
func TestSweepMissingOnDiskOK(t *testing.T)
```
- [ ] **Step 2:** Run `go test ./internal/files/...`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/files/... -race`. Expect PASS.
- [ ] **Step 5:** Commit `feat(files): delete uploads after the retention window`.

### Task 14: Frontend shell, setup and login

**Files:**
- Create: `web/package.json`, `web/vite.config.ts`, `web/index.html`, `web/src/main.ts`, `web/src/App.svelte`, `web/src/lib/api.ts`, `web/src/lib/router.ts`, `web/src/pages/Setup.svelte`, `web/src/pages/Login.svelte`, `web/src/app.css`
- Modify: `web/embed.go`, `internal/server/server.go` (serves `web/dist`; unknown non-`/api` paths fall back to `index.html`)
- Test: `web/src/lib/api.test.ts`

**Interfaces:**
- Produces:
  - `api.ts`: `request<T>(method, path, body?) : Promise<T>`. It always sends `X-Requested-With: onlineprinter` and `credentials: 'same-origin'`. Non-2xx throws `ApiError{status, message}`; 401 sends you to `#/login`, 409 "setup required" to `#/setup`.
  - `router.ts`: hash router exposing a Svelte store `route` with `{ name: 'setup'|'login'|'printers'|'print'|'jobs', params }`.
  - App layout: top bar with app name, bottom tab bar on narrow screens (Print, Jobs, Printers), side nav from 768 px up. Light/dark via `prefers-color-scheme` CSS variables. Visible focus rings and labels on every input; contrast meets WCAG AA.
  - Setup page: username, password, confirm password; "Create account" → POST setup → logged in → `#/printers`. Login page: username, password, error text, and a 429 message showing the wait time.

- [ ] **Step 1: Failing tests** (Vitest, `fetch` mocked):

```ts
test('sends csrf header', ...)            // header X-Requested-With === 'onlineprinter'
test('409 setup required redirects', ...) // location.hash === '#/setup'
test('throws ApiError with message', ...) // {error:"bad"} 400 → ApiError.message === 'bad'
```
- [ ] **Step 2:** Run `cd web && npm test`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `cd web && npm test && npm run build`. Expect PASS, with `web/dist/index.html` built. Then `go test ./internal/server/...` (SPA fallback test: `GET /printers` → 200 HTML; `GET /api/v1/nope` → 404 JSON).
- [ ] **Step 5:** Commit `feat(web): app shell with setup and login`.

### Task 15: Frontend printers page

**Files:**
- Create: `web/src/pages/Printers.svelte`, `web/src/components/AddPrinterDialog.svelte`
- Test: `web/src/components/AddPrinterDialog.test.ts`

**Interfaces:**
- Consumes: `GET /printers`, `GET /discovery`, `POST /printers/probe`, `POST /printers`, `PATCH`/`DELETE /printers/{id}`, `me.role`.
- Behaviour: "Your printers" list (name, model, host; admins get Rename and Remove, with a confirm step for Remove). "Found on your network" list with Add buttons for entries where `added_as` is empty, plus "Scan again". "Add by IP address" field → probe → Add dialog. The Add dialog pre-fills the name from mDNS or make-model; the name is required (1–64 chars). A 502 shows "Couldn't reach the printer at <host>. Check it's on and on the same network." Users without the admin role see the lists only.

- [ ] **Step 1: Failing tests:** `test('add disabled until name entered')`, `test('shows unreachable message on 502')`.
- [ ] **Step 2:** Run `npm test`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `npm test`. Expect PASS.
- [ ] **Step 5:** Commit `feat(web): printers page with discovery and manual add`.

### Task 16: Frontend print and jobs pages

**Files:**
- Create: `web/src/pages/Print.svelte`, `web/src/components/PrintOptions.svelte`, `web/src/pages/Jobs.svelte`, `web/src/lib/jobsStream.ts`
- Test: `web/src/components/PrintOptions.test.ts`, `web/src/lib/jobsStream.test.ts`

**Interfaces:**
- Consumes: `POST /files`, `GET /printers/{id}`, `POST /jobs`, `GET /jobs`, `GET /jobs/events`, `POST /jobs/{id}/cancel|reprint`.
- Behaviour:
  - Print page: choose files (multiple; `accept` lists PDF/JPEG/PNG/text), upload with a per-file progress bar and errors per file. Pick a printer (remembers the last one in `localStorage`). Options are pre-filled from the user's last choices for that printer (`localStorage`, key `op.opts.<printerId>`), dropping any value the printer no longer supports. Per-printer admin defaults arrive in M3 and take precedence then. Options come from `PrintOptions`. The Print button shows "Print 2 files · 6 pages".
  - `PrintOptions` props `{ capabilities, pages, value }`. It renders **only** the controls whose capability list has more than one value (copies when `max_copies > 1`; fit-to-page/collate when supported), with readable labels ("Two-sided (long edge)", "A4", "Black & white"). The page-range input is validated client-side with the same rules as `ParseRanges`; the server stays the authority.
  - Jobs page: live list from the SSE stream (`EventSource`, reconnecting); a state badge per job; Cancel on queued/printing; Reprint when `file_available`; "file deleted" otherwise. Admins get a "Mine / All" toggle. "Load more" pages with `before`.

- [ ] **Step 1: Failing tests**

```ts
test('hides duplex when printer is simplex', ...)     // caps.sides ['one-sided'] → no "Two-sided" text
test('shows color choice only when both modes', ...)
test('flags bad page range', ...)                     // pages=3, input "1-999" → error text visible
test('jobsStream merges updates by id', ...)
```
- [ ] **Step 2:** Run `npm test`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `npm test && npm run build`. Expect PASS.
- [ ] **Step 5:** Commit `feat(web): upload, print options and live job queue`.

### Task 17: End-to-end check and README stub

**Files:**
- Create: `README.md` (what it is, `docker-compose.yml`, the host-network requirement, env table for M1 variables, "printers made before ~2012 may need a driver: coming in a later release"), `scripts/smoke.sh`
- Modify: `docker-compose.test.yml` (adds a `smoke` service)

**Interfaces:**
- `scripts/smoke.sh BASE_URL PRINTER_URI`: curl through setup → login (cookie jar) → `POST /printers` → upload a fixture PDF → `POST /jobs` with `{"copies":1}` → poll `GET /jobs` until `done` (60 s) → exit 0. Any non-expected status exits non-zero, printing the response body.

- [ ] **Step 1:** Write `scripts/smoke.sh` and the `smoke` compose service, which runs the runtime image plus ippeveprinter and calls the script against them.
- [ ] **Step 2:** Run `docker compose -f docker-compose.test.yml run --rm smoke`. Expect `smoke: OK`.
- [ ] **Step 3:** Manual check on a Linux host or Pi with a real printer: `docker compose up -d`, open `http://<host>:8080` on a phone, create the account, see the printer under "Found on your network", add it as "Office", print a 2-page PDF two-sided, and watch it go queued → printing → done. Note the printer model and result in the commit message body.
- [ ] **Step 4:** Commit `docs: readme and smoke test for milestone 1`.

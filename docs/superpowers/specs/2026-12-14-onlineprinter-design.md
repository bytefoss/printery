# OnlinePrinter: design

Status: draft for review, 2026-12-14
Working name: **OnlinePrinter** (final name before publishing is the owner's call)

## 1. Intent

A self-hosted, open-source print server in a single Docker container. It runs on anything from a
Raspberry Pi Zero 2 to a homelab server. You open it in a browser on your phone or laptop, from
home or (through a Cloudflare Tunnel or Tailscale) from anywhere. It finds the printers on your
network, lets you save them under friendly names, and lets you upload documents and print them
with full options. It also scans from network scanners and multifunction printers, saving the
result to the device you're using.

**Why:** print from any device without installing drivers or vendor apps on each one, with the
homelab as the single place every print job goes through. The project is going to be
**published**, so every decision is for a stranger's setup, not one specific homelab.

**What success looks like:** someone with a Pi and a printer made in the last ten years can run one
`docker compose up`, create an account, have their printer detected, and print a PDF from their
phone within five minutes. The image is small and idles at low memory.

## 2. Goals, non-goals, anti-goals

### Goals (v1)

**Printers**
- Auto-discover network printers (mDNS/DNS-SD: `_ipp._tcp`, `_ipps._tcp`).
- Add a printer manually by IP or hostname (for VLAN setups where discovery can't see printers).
- A custom display name for each printer. Rename and remove printers.
- Show only the options a printer actually supports, read from the printer itself.
- Print a test page.
- Show status: online/offline, idle/printing, errors (paper jam, out of paper, cover open), and
  ink/toner levels where the printer reports them.
- Default options per printer (e.g. "always duplex, mono"), pre-filled in the print dialog.

**Printing**
- Upload one or more files in one go.
- Accepted types: PDF, JPEG, PNG, plain text. With the `full` image, also DOC/DOCX, XLS/XLSX,
  PPT/PPTX, ODT/ODS/ODP and RTF.
- Preview pages before printing.
- Options: copies, page range, duplex (one-sided / long edge / short edge), color/mono, paper
  size, orientation, pages per sheet, fit to page, print quality, collate. Each appears only if
  the selected printer supports it.

**Jobs**
- Live queue with status updates. Cancel a job.
- History. Reprint from history while the file is still retained.

**Scanning**
- Auto-discover network scanners that speak eSCL/AirScan (`_uscan._tcp`, `_uscans._tcp`); add
  manually by IP. A multifunction device appears once, as one named device that can print and scan.
- Options shown only if the scanner supports them: source (glass, feeder, duplex feeder),
  color/grey/black-and-white, resolution, paper size.
- Page-by-page preview: scan another page, remove a page, done. The feeder pulls in all pages in one go.
- The person scanning picks the format: **PDF** (multi-page) or **image** (JPEG default, PNG
  option; several pages download as one ZIP).
- The result downloads to the device that started the scan. Nothing is kept on the server afterwards
  (it goes one minute after the download).

**Phone**
- Mobile-first layout. Light and dark themes follow the system setting.
- Installable as an app (PWA).
- Android "Share → OnlinePrinter" from any app (Web Share Target).
- "Take photo" on the upload screen (camera capture).

**Users and access**
- First-run setup: the first visit shows "Create your account". That account is the admin. The
  setup screen never appears again.
- Admin can add, edit and remove users. Roles: `admin`, `user`.
- Optional monthly page quota per user.
- Optional login bypass for trusted networks (section 6.3).

**Integration**
- REST API with personal API tokens (for Home Assistant, scripts).
- AirPrint / IPP re-sharing of added printers on the LAN (off by default, per printer; section 6.9).
- `/healthz` endpoint for Docker healthchecks.

**Distribution**
- Two image variants: `latest` (slim) and `full` (with LibreOffice).
- Architectures: `linux/amd64`, `linux/arm64`, `linux/arm/v7`.
- Published to GHCR and Docker Hub by CI, semver tags.
- README with compose examples, plus Cloudflare Tunnel and Tailscale guides.

### Non-goals

- Single sign-on (OIDC, Authelia/Authentik forward-auth).
- Notifications (ntfy, webhooks, email on job completion).
- Email-to-print: planned for a later phase, not v1. Its agreed design is kept in section 6.8 so
  the later phase starts from it.
- Cloud print services, billing or payments.
- Bundled drivers for legacy printers that can't print driverless (roughly pre-2012). The only
  support is that an admin can upload a vendor PPD for a printer (section 6.1); the app ships no
  drivers.
- Scanning: copying (scan straight to a printer), saving scans to a server folder (e.g. for
  Paperless-ngx), OCR, and scanners that need vendor/SANE drivers or are attached by USB.
- USB printers attached to the host: not designed for or tested in v1 (may work if passed through,
  not promised).
- Non-Linux Docker hosts (Docker Desktop on Mac/Windows can't do host networking for mDNS).
- iOS share-to-print (Safari doesn't support Web Share Target; iOS users upload in the app).

### Anti-goals (failure even if it technically works)

- Anyone on the internet can print without logging in. In particular, a tunnel must never be
  treated as a trusted local connection.
- Uploaded documents stay on disk longer than the configured retention.
- The slim image needs anything beyond the one container, or grows heavy (target: ≤ 250 MB
  compressed for slim).
- An external database or a second container is needed for core features.
- The CUPS admin interface is reachable from outside the container.

## 3. Constraints

- **Host networking is required** (`network_mode: host`). mDNS discovery and AirPrint
  advertising use multicast, which doesn't cross Docker's bridge network. Document this clearly.
- **RAM budget:** the slim image should idle under ~80 MB total (cupsd + app) so it fits a
  512 MB Pi Zero 2 with room to spare. LibreOffice in `full` is only run on demand, never kept
  resident.
- **All configuration through env vars**; all state in one volume, `/data`.
- **Cloudflare free plan caps request bodies at 100 MB**, so the default upload limit stays below it.
- **Many hosts (Raspberry Pi OS included) already run avahi-daemon** on port 5353. The container
  must coexist with it (see 6.1).

## 4. Approaches considered

| Approach | Trade-off | Decision |
|---|---|---|
| **A. Go backend + Svelte SPA, one static binary** | App adds ~15 MB and idles at ~20 MB RAM; trivial cross-compiling to armv7/arm64/amd64. Go's printing libraries are thin, so the app drives CUPS through its CLI tools and speaks IPP directly where needed. | **Chosen.** "Lightweight enough for a Pi" is a stated goal, and people judge a published image by its size and memory. |
| B. Python (FastAPI) + Svelte | Fastest to write, mature `pycups`/`zeroconf`. ~60–80 MB larger image, ~60–90 MB idle RAM, slower multi-arch builds. | Rejected: weight. |
| C. Node/TypeScript + Svelte | One language. Heaviest runtime on a Pi, least mature IPP libraries. | Rejected. |

Office-file support:

| Approach | Decision |
|---|---|
| **Two image tags from one Dockerfile (`latest`, `full`); the app detects `soffice` at startup.** | **Chosen.** One container, one setting; you only pay for LibreOffice if you choose it. |
| Separate converter sidecar, enabled by a compose profile | Rejected: two containers to run and update, and idle memory cost on a Pi. |

## 5. Architecture

One container, one `/data` volume, host networking.

```
 browser / PWA / API client
        │ HTTP(S) (direct, Cloudflare Tunnel, Tailscale)
        ▼
 ┌────────────────────── container ──────────────────────┐
 │  onlineprinter (Go binary, PID 1 under tini)          │
 │   ├─ HTTP: Svelte SPA (embedded) + /api/*             │
 │   ├─ auth, users, sessions, API tokens                │
 │   ├─ discovery + AirPrint advertising (mDNS, in Go)   │
 │   ├─ job service → lp / lpstat / cancel / lpadmin     │
 │   ├─ IPP client → printers (capabilities, ink, state) │
 │   ├─ converter (soffice, only in `full`)              │
 │   ├─ scanner client (eSCL)                            │
 │   └─ janitor (file retention)                         │
 │  cupsd (child process, listens on a Unix socket only*)│
 │  SQLite + uploads in /data                            │
 └───────────────────────────────────────────────────────┘
        │ IPP / IPPS
        ▼
     network printers
 * while a printer is shared, the Go binary opens CUPS_PORT and passes on its jobs (6.9)
```

- **The app's database is the source of truth for printers.** CUPS state is not persisted. On
  startup the app recreates its CUPS queues from the database (`lpadmin -p <id> -E -v <uri> -m
  everywhere`). This keeps `/data` the only thing to back up, and recovers cleanly from image
  upgrades.
- **The app supervises cupsd** (starts it, restarts it if it dies and then recreates its queues,
  reports it in `/healthz`).
- **cupsd must not collide with a host CUPS** (host networking shares ports). The container's cupsd
  listens on a Unix socket under `/run` and nowhere else. Only while a printer is shared (6.9), the
  app itself opens `CUPS_PORT` (default `631`; set another port if the host already runs CUPS:
  mDNS advertises the port, so clients follow it). The app talks to cupsd over the socket (`CUPS_SERVER`).
- Queues for printers that are offline at startup are still created; they just show offline.
- **Frontend:** Svelte, built to static files and embedded in the Go binary (`embed`). pdf.js
  renders page previews in the browser.

## 6. Behavior in detail

### 6.1 Discovery
- Browse `_ipp._tcp` and `_ipps._tcp` from Go (no avahi-daemon in the container). This avoids
  fighting a host avahi-daemon over D-Bus or port 5353. Use a socket opened with port reuse so it
  coexists with a host mDNS responder.
- Discovery runs on page open plus a "Scan again" button, and in the background every few
  minutes, so offline/online status stays current.
- Discovered printers not yet added show as "Found on your network → Add".
- Manual add: an IP or hostname. The app probes `ipps://host/ipp/print` and then
  `ipp://host/ipp/print`, falls back to `ipp://host:631/ipp/print`, and accepts a full URI for
  odd devices.
- Legacy printers: on a printer's settings, an admin may upload a vendor PPD. It is stored at
  `/data/ppd/<printer id>.ppd` and used instead of `-m everywhere` when the queue is (re)built
  (`lpadmin -P <file>`). If the PPD needs a vendor filter binary that isn't in the image, printing
  fails with a clear error; the app doesn't install filters.
- Identity: a printer is matched by its UUID (`printer-uuid` / mDNS `UUID` TXT) when available,
  otherwise by URI, so a DHCP address change doesn't create a duplicate.

### 6.2 Printer capabilities and status
- Capabilities and status come from an IPP `Get-Printer-Attributes` request to the printer:
  `sides-supported`, `print-color-mode-supported`, `media-supported`, `copies-supported`,
  `number-up-supported`, `print-quality-supported`, `printer-state`, `printer-state-reasons`,
  `marker-names`/`marker-levels`/`marker-colors`.
- Capabilities are cached in the DB and refreshed when the printer is opened or on demand.
- Ink/toner is shown only if the printer reports `marker-*` attributes.

### 6.3 Authentication and access
- **First run:** while no user exists, every route redirects to `/setup`, which creates the admin.
  Once a user exists, `/setup` returns 404. Creating the first user must be atomic, so two
  simultaneous setup requests can't both succeed.
- **Login:** username + password. Passwords hashed with argon2id. Login attempts are rate-limited
  per IP and per username (exponential backoff).
- **Sessions:** a random token in a cookie (`HttpOnly`, `SameSite=Lax`, `Secure` when the request
  arrived over HTTPS or via a trusted proxy reporting HTTPS). Default lifetime 30 days, sliding.
  Sessions are stored server-side so they can be revoked (log out everywhere, user deleted).
- **CSRF:** `SameSite=Lax` plus a required custom header (`X-Requested-With`) on state-changing
  API calls from the SPA. API-token requests are exempt (no cookie).
- **API tokens:** each user can create and revoke personal tokens (`Authorization: Bearer …`).
  Stored hashed; shown once on creation.
- **Roles:**
  - `user`: print, see and cancel their own jobs, see printers, manage their own tokens and password.
  - `admin`: everything, plus add/rename/remove printers, set printer defaults, manage users and
    quotas, see and cancel all jobs, settings (AirPrint).
- **Trusted-network bypass:**
  - `TRUSTED_NETWORKS` is a comma-separated CIDR list, empty by default (no bypass).
  - `TRUSTED_PROXIES` is a comma-separated CIDR list, empty by default. Only for a request whose
    socket address is a trusted proxy does the app read the client IP from `X-Forwarded-For`
    (rightmost untrusted hop). Otherwise the socket address is the client IP.
  - **A request is never bypassed if it carries `Cf-Connecting-Ip`, `Cf-Ray`, or
    `Tailscale-User-Login`**, whatever its source address. This is what stops a tunnel from
    looking local.
  - **A bypass never grants admin.** A bypassed request acts as a built-in account, "Guest
    (trusted network)", with the `user` role: it can print, scan, and see its own jobs. Admin
    pages and admin API calls always require a real login. The admin can give the guest account
    a quota like any other user, and can point the bypass at a different `user`-role account
    with `TRUSTED_NETWORKS_USER` (an admin account is refused at startup).

### 6.4 Upload and preview
- `MAX_UPLOAD_MB` default 50, per file. Enforced at the HTTP layer and checked again by content sniffing
  (magic bytes, not the extension). Unsupported types are rejected with a clear message.
- Files are stored as `/data/uploads/<random id>`; original names are kept only in the DB.
- Normalization to PDF for preview and page counting:
  - PDF: as is (page count read server-side).
  - Images: previewed as images; printed through CUPS's own image filters; count as 1 page each.
  - Text: converted to PDF server-side with CUPS's text filter (or rendered by the app) so the
    preview matches the print.
  - Office files (`full` only): `soffice --headless --convert-to pdf`, one conversion at a time,
    with a timeout (default 120 s), in a throwaway profile dir. The resulting PDF is what gets
    previewed and printed.
- Encrypted or corrupt PDFs are rejected at upload with a clear error, not at print time.

### 6.5 Printing
- The print dialog shows the selected printer's supported options, pre-filled from that printer's
  defaults (set by the admin) and then from the user's last choices.
- Submit → `lp -d <queue> -n <copies> -o sides=… -o print-color-mode=… -o media=… -o
  orientation-requested=… -o number-up=… -o fit-to-page -o print-quality=… -o page-ranges=… -o
  collate=… <file>`. The app records the CUPS job id.
- Several files in one submission → one CUPS job each, same options, in upload order.
- **Quota:** pages = (pages in the selected range ÷ pages per sheet, rounded up) × copies, with
  duplex counted as sheets, not sides. If the user's remaining monthly quota is less than that,
  the job is refused before reaching CUPS. Quota resets on the 1st of the month (container TZ).
  Admins have no quota.
- Test page: prints a small built-in PDF (app name, printer name, date, color bars).

### 6.6 Jobs, queue, history
- Job status is polled from CUPS (`lpstat` / IPP `Get-Jobs` against the local cupsd) every couple
  of seconds while any job is active, and pushed to open browsers via Server-Sent Events.
- States shown: queued, converting, printing, done, failed (with reason), cancelled.
- The poller tracks **every** job on cupsd, not only ones the app submitted. Jobs that arrive via
  AirPrint re-sharing (6.9) are recorded with the owner "Network (AirPrint)", appear in the
  admin's queue and history, can be cancelled by admins, have no file to reprint, and don't
  count toward any quota.
- History is kept in the DB indefinitely (it's small). "Reprint" is available while the file is
  retained; afterwards the entry shows "file deleted".

### 6.7 File retention
- `FILE_RETENTION` default `24h`. A janitor deletes uploads (and converted PDFs) older than that,
  plus files that were uploaded but never printed after the same window. `0` = delete right
  after the job finishes (reprint disabled).
- Deletion is also triggered at startup, so a container that was down still cleans up.

### 6.8 Email-to-print: LATER PHASE, NOT v1 (kept for reference; build nothing from this section)
- Configured in Settings (admin) or env: IMAP host/port/TLS, username, password, folder, poll
  interval, allowed senders (exact addresses or `@domain`), target printer, and whether to print
  the body as well as attachments.
- **Secret print address:** the app generates a random token and shows the address to send to,
  using plus-addressing: `<mailbox>+<token>@<domain>` (e.g. `print+k7f3q9x2@example.com`). A mail
  is printed only if it was sent to that exact address (checked in `To`/`Cc`/`Delivered-To`)
  **and** its sender is on the allowed list. Faking a From address isn't enough without the
  secret. The admin can regenerate the token at any time, which invalidates the old address.
  The README notes which mail providers support plus-addressing.
- Mail from anyone not on the allowed list is ignored. Processed mail is marked read and moved to
  a `Printed` (or `Rejected`) folder so it's never processed twice.
- Accepted attachments follow the same type, size and quota rules. Jobs are owned by the user
  mapped to that sender (configurable), or by a configured user.
- Recommend a dedicated mailbox in the README.

### 6.9 AirPrint / IPP re-sharing (off by default, per printer)
- When enabled for a printer, the app opens `CUPS_PORT` on the LAN and advertises the printer over
  mDNS as `_ipp._tcp` with the `_universal` subtype and the TXT
  records iOS/macOS need (`URF`, `pdl`, `rp`, `UUID`, …).
- The port is a gateway in the Go binary, not cupsd. It accepts requests from the local network only,
  and passes on a fixed list of print operations, for shared printers only. cupsd takes the
  target printer from the message rather than the URL, so the gateway checks both.
- Re-shared printers are reachable by anyone on the LAN without the app's login (that's how
  AirPrint works). The setting explains this. cupsd stays on its Unix socket, so its
  admin operations are never reachable.
- Main use: printers that don't do AirPrint natively, or making a VLAN-isolated printer
  printable from the main LAN.

### 6.10 API
- The SPA uses the same REST API that tokens use; no private endpoints.
- JSON over `/api/v1/...`. An OpenAPI document is published at `/api/v1/openapi.json`.
- Core resources: `printers`, `printers/{id}/capabilities`, `printers/{id}/status`,
  `scanners`, `scanners/{id}/capabilities`, `scans` (session, pages, result download),
  `discovery`, `files` (upload), `jobs`, `users`, `tokens`, `settings`, `me`.
  There is no separate `devices` resource: a multifunction device has the same id in `printers` and
  `scanners`, and clients join on it.

### 6.11 PWA
- Install and share-to-print need HTTPS (a browser rule for service workers). They work through
  Cloudflare Tunnel or Tailscale HTTPS (`tailscale serve`) out of the box. On plain
  `http://<host>:8080` the app works fully but can't be installed; the UI says so once. For
  LAN HTTPS without a tunnel, the user can supply `TLS_CERT_FILE` and `TLS_KEY_FILE` and the app
  serves HTTPS itself. No self-signed cert generation.
- Web manifest, icons, a service worker that caches only the app shell (never documents or API
  data).
- `share_target` (POST, multipart) → the upload lands on the print screen with the file attached.
  Requires being logged in; if not, log in first, then continue with the shared file.
- The upload control also offers camera capture (`accept="image/*" capture="environment"`).

### 6.12 Devices: printers and scanners together
- The DB models a **device** (custom name, identity = UUID, else host) with an optional printer
  part and an optional scanner part. Discovery merges `_ipp`/`_ipps` and `_uscan`/`_uscans`
  records with the same UUID (or, failing that, the same host) into one device.
- The UI lists devices; a device shows "Print", "Scan" or both. Renaming renames both.

### 6.13 Scanning
- Protocol: **eSCL** (AirScan) spoken directly by the Go app over HTTP(S): `ScannerCapabilities`
  for options, `ScannerStatus` for idle/busy/errors, `POST ScanJobs` then `GET NextDocument`
  until done, `DELETE` to cancel. No SANE, no drivers in the image.
- Pages are requested from the scanner as JPEG (compressed by the scanner), so a 300 dpi color
  A4 page is a few hundred KB, not tens of MB. RAM stays low on a Pi.
- **Session flow:** start a scan session on a scanner → each "Scan page" (glass) or "Scan"
  (feeder, all pages) appends pages → thumbnails shown → remove pages as needed → "Done":
  - PDF: the app assembles one PDF by embedding the JPEGs as they are (no re-encoding).
  - Image: JPEG pages as they are, or PNG (converted by the app) for black-and-white text.
    Black-and-white pages are always PNG, also when JPEG was picked: JPEG blurs hard edges.
    One page = one file; several pages = one ZIP.
  - The file is offered as a browser download (`Content-Disposition: attachment`), named
    `scan-<device>-<YYYY-MM-DD-HHMM>.<ext>`.
- **Lock:** one active session per scanner. Others see "Scanner busy (in use by <name>)". A
  session with no activity for 10 minutes expires and releases the lock. The scanner's own busy
  state (e.g. someone at the panel, eSCL 503) is also shown as busy.
- **Retention:** pages and the result are stored under `/data/scans/<session id>/`. They're deleted
  one minute after a complete download (some browsers ask for the file twice), when the session is cancelled or expires, and in any case
  when the app starts or stops. `FILE_RETENTION` doesn't apply to scans.
- **Log:** each finished scan is recorded (who, device, pages, format, time), with no file kept.
  Visible to the user (their own) and admins (all). Scans don't count toward print quotas.
- Errors shown plainly: feeder empty, paper jam, cover open, scanner offline.
- Testing: a small fake eSCL server in Go tests (capabilities, a two-page feeder job, busy, jam),
  since there's no standard virtual eSCL scanner for CI.

## 7. Configuration (env vars)

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | HTTP port the app listens on |
| `DATA_DIR` | `/data` | DB and uploads |
| `MAX_UPLOAD_MB` | `50` | Upload size limit |
| `FILE_RETENTION` | `24h` | How long uploads are kept (`0` = delete after printing) |
| `SESSION_DAYS` | `30` | Login lifetime |
| `TRUSTED_NETWORKS` | empty | CIDRs that skip login |
| `TRUSTED_NETWORKS_USER` | built-in guest | Which `user`-role account bypassed requests act as |
| `TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-*` headers are trusted |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | empty | Serve HTTPS directly with this cert |
| `CUPS_PORT` | `631` | LAN port for AirPrint re-sharing (change if the host runs CUPS) |
| `CONVERT_TIMEOUT` | `120s` | Office conversion timeout (`full` only) |
| `TZ` | `UTC` | Quota reset and timestamps |
| `LOG_LEVEL` | `info` | |

AirPrint re-sharing is configured per printer in the UI (stored in the DB).

## 8. Image and distribution
- Images: `bytefoss/printery` (Docker Hub) and `ghcr.io/bytefoss/printery`.
- Base: `debian:trixie-slim`, not older: Debian 12's CUPS 2.4.2 crashes when a printer is removed while still
  being set up (good armv7 support, LibreOffice packages for all three archs).
- `latest`: cups, cups-filters (or libcupsfilters + cups-filters split as the distro ships it),
  ipp tools, tini, ca-certificates, the binary.
- `full`: `latest` + `libreoffice-writer`, `-calc`, `-impress` (no Java, no GUI extras) + a basic
  font set.
- Multi-stage build: Node stage builds the SPA, Go stage cross-compiles with `CGO_ENABLED=0`
  (pure-Go SQLite driver, e.g. `modernc.org/sqlite`), final stage copies the binary.
- CI (GitHub Actions): lint, unit tests, integration test, `docker buildx` for both variants ×
  three archs, push on tags: `X.Y.Z`, `X.Y`, `latest`; `X.Y.Z-full`, `X.Y-full`, `full`.
- Docker `HEALTHCHECK` hits `/healthz`.

## 9. Testing
- Go unit tests for: trusted-network/proxy decision, quota maths, option → `lp` argument mapping,
  content-type sniffing, retention.
- Integration test in CI with **`ippeveprinter`** (CUPS's virtual IPP printer) acting as a real
  network printer: discover → add → capabilities → print → job completes → cancel. No hardware.
- Frontend: component tests for the print dialog (only supported options show), plus one
  end-to-end flow (setup → login → upload → print) with Playwright against the container.
- Manual check before each release on at least one real printer and a Raspberry Pi.

## 10. Decided by the owner
- Go + Svelte (approach A).
- `latest` / `full` image variants; LibreOffice only in `full`.
- Login always on; first visit creates the account; optional trusted-network bypass.
- Remote access via Cloudflare Tunnel or Tailscale (documented, not built into the app).
- v1 scope = everything in section 2 Goals; SSO and notifications are out.
- Published for general use.
- Scanning is in v1 for scanners and multifunction devices. The person scanning chooses PDF
  (multi-page) or image, and the file saves to the device they're using.
- A trusted-network bypass is print/scan only, never admin.
- Email-to-print moves to a later phase. When built, it requires a secret print address plus an
  allowed-senders list.

## 11. Calls made while writing this (the owner can overturn any)
- Multi-user with admin/user roles (proposed earlier, not explicitly confirmed).
- Discovery and AirPrint advertising in Go, no avahi-daemon in the container (avoids host conflicts).
- CUPS state is rebuilt from the app DB at every start; only `/data` is persisted.
- Default upload limit 50 MB; default retention 24 h; default port 8080; sessions 30 days.
- Quota counts sheets of paper, monthly, resetting on the 1st; admins unlimited.
- Trusted-network requests act as a built-in "Guest (trusted network)" user account.
- Scanning: eSCL only (no SANE); multi-page images download as a ZIP; one active session per
  scanner with a 10-minute idle timeout; scan files deleted after download; a scan log without
  files; scans don't count toward quota; every user may scan.
- Admins can upload a vendor PPD per printer, kept in `/data/ppd`, so hand-added drivers survive restarts.
- cupsd talks to the app over a Unix socket; its LAN port is configurable to avoid a host CUPS.
- AirPrint-received jobs are tracked under a "Network (AirPrint)" owner, quota-exempt.
- PWA install needs HTTPS: works via tunnel/Tailscale; optional user-supplied cert for LAN; no self-signed generation.
- Upload limit is per file.

## 12. Left to the builder
- Go HTTP router, SQLite driver, mDNS and IPP library choices (pure Go preferred, for
  `CGO_ENABLED=0`).
- Svelte setup (SvelteKit static adapter or plain Svelte + Vite), component library or none.
- DB schema and migrations tool.
- Exact visual design, within: mobile-first, accessible (WCAG AA contrast, keyboard navigable),
  light/dark following the system.
- How the text-to-PDF conversion is done.
- Repository layout, Makefile/Taskfile.

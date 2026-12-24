# OnlinePrinter Milestone 4 ("Phone and sharing") Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** OnlinePrinter installs on a phone like an app, takes files from Android's Share menu and photos from the camera, and an admin can offer any added printer to iPhones, iPads and Macs as an AirPrint printer.

**Architecture:**
- **AirPrint gateway:** a new package, `internal/airprint`, opens `CUPS_PORT` only while at least one printer is shared. It is a small IPP reverse proxy in Go that forwards an allowlist of print operations, for shared printers only, to the private cupsd socket. cupsd itself never listens on the network.
- **Advertising:** `brutella/dnssd` (already a dependency) announces `_ipp._tcp`. It cannot answer the `_universal` subtype query that iOS sends, so a second, small mDNS socket answers only that one question.
- **Foreign jobs:** network jobs can only enter through the gateway, so the gateway records each one in `jobs` when cupsd accepts it. The existing poller then tracks it unchanged.
- **PWA:** a static manifest, icons and a hand-written service worker in `web/public/`. The worker caches the app shell and receives shared files. It keeps a shared file in browser storage only until the Print page picks it up, so sharing survives a login.

**Tech Stack:** Go stdlib (`httputil.ReverseProxy`), the existing `dnssd`, and `miekg/dns` and `golang.org/x/net`, which move from indirect to direct dependencies. Svelte 5 + Vitest. No new npm packages.

**Spec:** `docs/superpowers/specs/2026-12-14-onlineprinter-design.md` (sections 2 Goals/Phone and Integration, 5, 6.6 foreign jobs, 6.9, 6.11, 7 `CUPS_PORT`). The roadmap row comes from `docs/superpowers/plans/2026-12-14-m1-print-from-phone.md`.

## Deviation from the spec (for the owner to confirm)

Spec 6.9 says cupsd itself listens on the LAN. This plan puts the Go gateway in front instead:

- With cupsd on the LAN, "admin access stays local" and "only shared printers are reachable" would both rest on `cupsd.conf` rules, and changing them means reloading cupsd while jobs run.
- cupsd picks the target printer from the request body, not the URL. Path rules alone would let a LAN client reach unshared queues and read other people's document names.
- The gateway enforces both rules in code that ordinary unit tests cover.

What users see is what the spec describes. Task 4 updates section 6.9 to match.

## Global Constraints

- `CUPS_PORT`: default `631`, range 1–65535. It must differ from `PORT`; the error is `CUPS_PORT: must differ from PORT`.
- Re-sharing is off by default and set per printer, by admins only. Nothing listens on `CUPS_PORT` while no printer is shared.
- Network jobs (spec 6.6): owner `Network (AirPrint)`, visible to and cancellable by admins, no file to reprint, no quota charge.
- The gateway forwards only these IPP operations: Print-Job `0x0002`, Validate-Job `0x0004`, Create-Job `0x0005`, Send-Document `0x0006`, Cancel-Job `0x0008`, Get-Job-Attributes `0x0009`, Get-Printer-Attributes `0x000B`, Close-Job `0x003B`, Identify-Printer `0x003C`. It answers Get-Jobs `0x000A` itself with an empty list. Every other operation gets status `0x0501`.
- The service worker caches only the app shell, never documents or API data. A shared file waits in its own cache, `op-share`, for at most 1 hour and is deleted when the Print page takes it.
- The PWA needs HTTPS. On plain HTTP the app works fully and says so once.
- Web budget: main JS ≤ 120 kB, CSS ≤ 15 kB. Text in the UI stays WCAG AA and every control has a name.
- `CGO_ENABLED=0`. Unit tests open no real sockets except `httptest` on 127.0.0.1; tests that need cupsd carry the `integration` build tag.
- Commits follow Conventional Commits.

## Review Focus

1. **A printer shared by this app is discovered by this app.** It must not appear under "Found on your network", and an added printer must never be re-pointed at our own gateway, which would loop every job. (Task 4)
2. **A LAN client names an unshared printer or someone else's job in the request body while using a shared printer's URL.** It must be refused. (Task 2)
3. **The host already runs CUPS on port 631.** Turning sharing on must fail with a message naming `CUPS_PORT`, and leave the switch off. (Task 4)
4. **A file is shared while logged out.** After login the Print page opens with that file, once only. (Task 7)
5. **The app is updated while installed on a phone.** The next online start shows the new version, not the cached one. (Task 6)

## File Structure

| File | Responsibility |
|---|---|
| `internal/airprint/wire.go` | Read an IPP request's operation group, rewrite a response, build short replies |
| `internal/airprint/gateway.go` | The HTTP handler: source address, path, operation and target checks, then proxy |
| `internal/airprint/advert.go` | Turn a printer into a DNS-SD service (name, TXT, UUID) and answer the subtype question |
| `internal/airprint/mdns.go` | The real sockets: the dnssd responder plus the subtype socket |
| `internal/airprint/manager.go` | Start, stop and refresh the listener and the advertising |
| `internal/jobs/network.go` | Record and look up network jobs |
| `internal/db/migrations/0003_job_title.sql` | `jobs.title` |
| `web/public/` | `manifest.webmanifest`, `sw.js`, `icons/` |
| `web/src/lib/share.ts` | Take a shared file out of `op-share` |
| `web/src/components/InstallHint.svelte` | Install button, or the one-time HTTPS note |
| `scripts/gen-icons/main.go` | Draws the PNG icons |

---

### Task 1: Network jobs in the database and the Jobs page

**Files:**
- Create: `internal/db/migrations/0003_job_title.sql`, `internal/jobs/network.go`, `internal/jobs/network_test.go`
- Modify: `internal/jobs/service.go` (`selectJobs`), `docker/cupsd.conf`, `web/src/pages/Jobs.svelte`, `web/src/pages/Jobs.test.ts`

**Interfaces:**
- Produces: `const jobs.NetworkOwner = "Network (AirPrint)"`
- Produces: `func (s *Service) RecordNetwork(ctx context.Context, printerID string, cupsID int, title string) error`
- Produces: `func (s *Service) NetworkJobPrinter(ctx context.Context, cupsID int) (printerID string, ok bool, err error)`

- [ ] **Step 1: Write the failing tests** in `network_test.go`, using `newEnv`, `newPoller` and `fakeLister`:

```go
func TestRecordNetworkJob(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.RecordNetwork(ctx, e.pid, 7, "Holiday.pdf"))
	all, err := e.svc.List(ctx, e.admin, true, 0, 0)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, NetworkOwner, all[0].Username)
	require.Equal(t, "Holiday.pdf", all[0].FileName)
	require.Nil(t, all[0].UserID)
	require.False(t, all[0].FileAvailable)
	require.Equal(t, "queued", all[0].State)
	mine, err := e.svc.List(ctx, e.alice, true, 0, 0)
	require.NoError(t, err)
	require.Empty(t, mine)
	require.ErrorIs(t, e.svc.Cancel(ctx, e.alice, all[0].ID), ErrNotFound)
	_, err = e.svc.Reprint(ctx, e.admin, all[0].ID)
	require.ErrorIs(t, err, ErrFileGone)
	require.NoError(t, e.svc.Cancel(ctx, e.admin, all[0].ID))
}
```

  Also add:
  - `TestNetworkJobTitle`: an empty or blank title becomes `AirPrint document`; invalid UTF-8 is cleaned; a 300-rune title is cut to 255 runes.
  - `TestNetworkJobIsPolled`: with the lister reporting `{ID: 7, Queue: e.pid, State: 9}`, `pollOnce` moves the job to `done`.
  - `TestNetworkJobPrinter`: returns `(e.pid, true)` for id 7 and `ok=false` for an unknown id. It also returns `ok=false` when a newer row for a user's own job has the same `cups_job_id`, because ids restart with a new container.
  - `TestRecordNetworkFailureCancelsJob`: with the DB closed, `RecordNetwork` returns an error and the runner saw `cancel <pid>-7`.

- [ ] **Step 2: Run** `GOARCH=amd64 go test ./internal/jobs/ -run Network`. Expected: a build failure, `undefined: NetworkOwner`.

- [ ] **Step 3: Implement.**
  - Migration: `ALTER TABLE jobs ADD COLUMN title TEXT;`
  - `selectJobs` uses `COALESCE(f.original_name, j.title, '')`.
  - `RecordNetwork` inserts with `user_id` NULL, `owner_label` = `NetworkOwner`, `options_json` `'{}'`, `pages_charged` 0 and state `queued`. It then publishes and calls `Hub.Kick()`. On an insert error it cancels the CUPS job, as `Submit` does.
  - `NetworkJobPrinter` reads only the newest row for that `cups_job_id`.

- [ ] **Step 4: Add `PreserveJobFiles No` to `docker/cupsd.conf`**, under `PreserveJobHistory`, with the comment `# Documents leave the spool as soon as the job ends; the app keeps its own copy under FILE_RETENTION.` The CUPS default would keep AirPrint documents outside our retention rule.

- [ ] **Step 5: Jobs page.** Write the failing test in `Jobs.test.ts`: a job with `file_id: null`, `user_id: null`, `username: 'Network (AirPrint)'` shows its title and the text `Printed over the network`, and does not show `Original file deleted`. Then change the condition in `Jobs.svelte` so that `file_id === null` shows the new text.

- [ ] **Step 6: Run** `GOARCH=amd64 go test ./... && (cd web && npm test)`. Expected: all pass.

- [ ] **Step 7: Commit** `feat(jobs): record print jobs that arrive over the network`

---

### Task 2: The AirPrint gateway

**Files:**
- Create: `internal/airprint/wire.go`, `internal/airprint/gateway.go`, `internal/airprint/wire_test.go`, `internal/airprint/gateway_test.go`, `internal/airprint/integration_test.go`

**Interfaces:**
- Consumes: `RecordNetwork` and `NetworkJobPrinter` from Task 1, through the interface below.
- Produces:

```go
// Jobs is implemented by *jobs.Service.
type Jobs interface {
	RecordNetwork(ctx context.Context, printerID string, cupsID int, title string) error
	NetworkJobPrinter(ctx context.Context, cupsID int) (printerID string, ok bool, err error)
}

type Gateway struct {
	Shared  func(printerID string) bool // is this printer shared right now
	Jobs    Jobs
	Backend http.RoundTripper     // dials the cupsd socket; a fake in tests
	Allowed func(netip.Addr) bool // may this source address print
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request)
func SocketTransport(socket string) http.RoundTripper
func LocalAddr(a netip.Addr, nets []netip.Prefix) bool
func UUID(printerID string) string
```

**The wire format.** An IPP message is flat, so no decoder is needed (go-ipp's decoder panics on collections):
- Header: version (2 bytes), operation or status (2 bytes), request id (4 bytes).
- Then items. A tag byte below `0x10` starts a group; `0x03` ends the attributes. Any other tag is a value: tag, name length (2), name, value length (2), value. An empty name means "another value of the previous attribute".

`wire.go` holds `readRequest(r io.Reader) (head []byte, q request, err error)`, `rewriteResponse(body []byte, host, uuid string) (out []byte, jobID int, err error)` and `reply(q request, status uint16) []byte`:
- `readRequest` reads the header and the operation group (tag `0x01`) only, up to 64 KiB, and returns the bytes it consumed so the handler can put them back in front of the body.
- `request` has `Version, Op uint16; ID uint32; PrinterURIs, JobURIs []string; JobIDs []int; Title string`. `Title` is `job-name`, else `document-name`.

- [ ] **Step 1: Write the failing wire tests**, with a small test helper that builds IPP messages:
  - `TestReadRequestLeavesDocument`: for a Print-Job with a `%PDF` document, `head` plus the rest of the reader equals the original bytes, and `Title` and `PrinterURIs` are set.
  - `TestReadRequestRejectsGarbage`: an empty body, a truncated value length, and an operation group over 64 KiB each return an error and never panic.
  - `TestRewriteResponse`: `uri` values (tag `0x45`) whose host is `localhost` get the client's `Host`, for example `ipp://localhost/printers/p_ab12cd34` → `ipp://op-ab12cd34.local:631/printers/p_ab12cd34`. Lengths are correct, and a `uri` with another host is untouched. `printer-uuid` becomes `UUID(id)`. `job-id` is returned. A collection passes through byte for byte.

- [ ] **Step 2: Run** `GOARCH=amd64 go test ./internal/airprint/`. Expected: a build failure, `undefined: readRequest`.

- [ ] **Step 3: Implement `wire.go`.** `UUID` is `urn:uuid:` plus a UUID made from the SHA-256 of `"onlineprinter-airprint:" + printerID`, with the version 5 and variant bits set. It must differ from the real printer's UUID, or discovery would merge the two.

- [ ] **Step 4: Write the failing gateway tests.** The backend is a fake `RoundTripper` that records requests. Each refusal test also asserts that the backend was **not** called:

| Test | Request | Expected |
|---|---|---|
| `TestGatewayForwardsPrintJob` | Print-Job to a shared printer | Backend sees the same path, `Host: localhost` and the full body. `RecordNetwork` is called with the job id and title before the client gets its answer |
| `TestGatewayRefusesOtherPaths` | `GET /`, `/admin`, `/jobs`, `/printers/`, `GET /printers/<shared>` | HTTP 404 |
| `TestGatewayRefusesUnsharedPrinter` | The path names an unshared printer | HTTP 404 |
| `TestGatewayRefusesBodyTarget` | Shared path; `printer-uri` names an unshared printer, or two `printer-uri` values are sent, or none | IPP `0x0406` |
| `TestGatewayRefusesAdminOps` | CUPS-Add-Modify-Printer `0x4003`, Pause-Printer `0x0010`, Print-URI `0x0003` | IPP `0x0501` |
| `TestGatewayRefusesForeignJob` | Cancel-Job, Get-Job-Attributes and Send-Document for a job that `NetworkJobPrinter` does not know, or that belongs to another printer | IPP `0x0406` |
| `TestGatewayJobURI` | Get-Job-Attributes by `job-uri`, posted to `/jobs/7` | Forwarded when job 7 is a network job of a shared printer |
| `TestGatewayHidesJobList` | Get-Jobs | IPP `0x0000`, no job attributes |
| `TestGatewayRefusesInternet` | Source `203.0.113.9` | HTTP 403 |
| `TestGatewayRecordFailure` | `RecordNetwork` returns an error | HTTP 502 |
| `TestGatewayBackendDown` | The backend returns an error | HTTP 502 |

  Also add `TestLocalAddr`: private, loopback and link-local addresses are allowed, and so is a public IPv6 address inside one of `nets` (iPhones often use one at home). `203.0.113.9`, a public IPv6 address outside `nets`, and `100.64.0.1` are refused. IPv4-mapped IPv6 addresses are unwrapped first.

- [ ] **Step 5: Run** the package tests. Expected: FAIL, the gateway is not implemented.

- [ ] **Step 6: Implement `gateway.go`** with `httputil.ReverseProxy`:
  - Accept only `POST` with `Content-Type: application/ipp` on `/printers/{id}` and `/jobs/{n}`.
  - Job operations take their id from `job-uri` or `job-id`, and exactly one distinct id must be present.
  - Record jobs in `ModifyResponse`, for Create-Job and Print-Job answers with a status below `0x0100`.
  - Cap the request body at 512 MiB and the response at 8 MiB. Fix `Content-Length` after rewriting.
  - Delete `Authorization` and `X-Forwarded-*` before forwarding.

- [ ] **Step 7: Write the integration test** (`//go:build integration`): start cupsd and `ippeveprinter` as `internal/cups/integration_test.go` does, then add a queue. Through the gateway, Get-Printer-Attributes must succeed with no `localhost` in the answer, and a Print-Job must reach state 9.
  Run: `GOARCH=amd64 GOOS=linux go vet -tags integration ./internal/airprint/`. Expected: no output. Running it needs `docker compose -f docker-compose.test.yml run --rm test`.

- [ ] **Step 8: Run** `GOARCH=amd64 go test ./...`. Expected: all pass.

- [ ] **Step 9: Commit** `feat(airprint): add an IPP gateway for shared printers`

---

### Task 3: Advertising over mDNS

**Files:**
- Create: `internal/airprint/advert.go`, `internal/airprint/mdns.go`, `internal/airprint/advert_test.go`
- Modify: `go.mod` (direct: `github.com/miekg/dns`, `golang.org/x/net`)

**Interfaces:**
- Consumes: `UUID(printerID string) string` from Task 2.
- Produces:

```go
type Share struct {
	ID, Name, MakeModel string
	Color, Duplex       bool
}

func shareOf(p printers.Printer) Share
func service(s Share, port int) (dnssd.Service, error)
func subtypeReply(q *dns.Msg, svcs []dnssd.Service, iface *net.Interface) *dns.Msg // nil = not our question

type Advertiser interface {
	// Advertise announces shares until ctx ends, then says goodbye. It returns when done.
	Advertise(ctx context.Context, shares []Share, port int) error
}
type MDNS struct{} // the real Advertiser
```

- [ ] **Step 1: Write the failing tests**:

```go
func TestServiceRecords(t *testing.T) {
	s, err := service(Share{ID: "p_ab12cd34", Name: "Office", MakeModel: "Acme 5", Color: true, Duplex: true}, 631)
	require.NoError(t, err)
	require.Equal(t, "Office @ OnlinePrinter", s.Name)
	require.Equal(t, "_ipp._tcp", s.Type)
	require.Equal(t, "op-ab12cd34", s.Host)
	require.Equal(t, map[string]string{
		"txtvers": "1", "qtotal": "1", "priority": "0", "rp": "printers/p_ab12cd34",
		"ty": "Acme 5", "product": "(Acme 5)", "note": "",
		"pdl": "application/pdf,image/jpeg,image/urf",
		"URF": "V1.4,CP1,W8,PQ3-4-5,RS300,SRGB24,DM1",
		"UUID": strings.TrimPrefix(UUID("p_ab12cd34"), "urn:uuid:"),
		"Color": "T", "Duplex": "T", "Copies": "T", "Kind": "document", "PaperMax": "legal-A4",
	}, s.Text)
}
```

  Also add:
  - `TestServiceMono`: without colour and duplex, `URF` is `V1.4,CP1,W8,PQ3-4-5,RS300` and both flags are `F`. An empty `MakeModel` uses the printer's name.
  - `TestServiceLongName`: a name of 64 `ü` gives an instance name of at most 63 bytes of valid UTF-8 that still ends in ` @ OnlinePrinter`.
  - `TestSubtypeReply`: a PTR question for `_universal._sub._ipp._tcp.local.` (any letter case) gets one PTR per service, from the subtype name to `s.EscapedServiceInstanceName()`, with SRV and TXT in Extra. A question for `_ipp._tcp.local.`, a non-PTR type, a response message, and an empty share list each return nil.

  The host name is `op-<id>`, never the machine's own name, so it cannot conflict with an avahi-daemon on the host.

- [ ] **Step 2: Run** the package tests. Expected: a build failure, `undefined: service`.

- [ ] **Step 3: Implement `advert.go`.** Build records with the exported `dnssd.PTR`, `SRV`, `TXT`, `A` and `AAAA`. `shareOf` sets `Color` when `Capabilities.ColorModes` contains `color`, and `Duplex` when `Sides` has an entry other than `one-sided`. Nil capabilities mean both are false.

- [ ] **Step 4: Implement `mdns.go`.**
  - dnssd: a new responder for each call, one service per share, ended by **cancelling** the context. A deadline-derived context makes dnssd's readers spin; see the comment in `internal/discovery/discovery.go`.
  - Subtype socket: `net.ListenUDP` on `224.0.0.251:5353` wrapped in `ipv4.PacketConn`, joined on `dnssd.MulticastInterfaces()`, TTL 255, with `FlagInterface`. IPv4 only.
  - Use `handle.Service()` for the instance name, because dnssd may rename a service after a conflict.
  - Answer to the group, or straight to the sender when the source port is not 5353 or the question's top class bit (unicast reply wanted) is set.
  - Announce the subtype PTR twice, 1 s apart, at the start. Send it with TTL 0 at the end.
  - Smoke test: `TestAdvertiseSmoke`, skipped unless `OP_MDNS_TESTS=1`, like the existing one in `internal/discovery`.

- [ ] **Step 5: Run** `go mod tidy && GOARCH=amd64 go test ./... && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...`. Expected: all pass, and `go.mod` gains no new module.

- [ ] **Step 6: Commit** `feat(airprint): advertise shared printers over mDNS`

---

### Task 4: Turning sharing on and off

**Files:**
- Create: `internal/airprint/manager.go`, `internal/airprint/manager_test.go`
- Modify: `internal/config/config.go`, `internal/printers/store.go`, `internal/printers/service.go`, `internal/printers/handlers.go`, their tests, `cmd/onlineprinter/main.go`, `internal/server/openapi.json`, `docker-compose.yml`, `README.md`, the design spec section 6.9

**Interfaces:**
- Consumes: `Gateway`, `Advertiser`, `shareOf`, `SocketTransport`, `LocalAddr`.
- Produces: `config.Config.CupsPort int`
- Produces, in `printers`:

```go
type Sharing interface {
	Sync(ctx context.Context) error // re-read which printers are shared and apply it
	Problem() string                // "" when sharing works or is off
}
// Service gains: Sharing Sharing (nil = nothing to sync)
// Printer gains: AirPrint bool `json:"airprint"`; AirPrintProblem string `json:"airprint_problem,omitempty"`
func (s *Service) SetAirPrint(ctx context.Context, id string, on bool) error
var ErrSharePort = errors.New("sharing port is in use")
```

- Produces, in `airprint`:

```go
type Manager struct {
	Printers func(context.Context) ([]printers.Printer, error)
	Gateway  *Gateway
	Adv      Advertiser
	Port     int
	Listen   func(port int) (net.Listener, error) // nil = tcp on all interfaces
}
func (m *Manager) Sync(ctx context.Context) error
func (m *Manager) Problem() string
func (m *Manager) Shared(id string) bool
func (m *Manager) Run(ctx context.Context) // first Sync, a retry every minute after a failure, stop on ctx end
```

- API: `PUT /api/v1/printers/{id}/airprint` with `{"enabled": bool}`, admin only. It returns the printer.

- [ ] **Step 1: Write the failing tests**:
  - Config: `CUPS_PORT` defaults to 631; `0` and `70000` are refused; `PORT=631` alone gives `CUPS_PORT: must differ from PORT`.
  - `TestManagerListensOnlyWhenShared` (`Listen` returns a 127.0.0.1:0 listener, fake `Advertiser`): with no share there is no listener. After sharing one, the gateway answers and the advertiser has one share. After unsharing, the connection is refused and the advertiser's context has ended.
  - `TestManagerRenameReadvertises`: a changed name ends the old `Advertise` call and starts one with the new name, and the listener stays open. An unchanged list restarts nothing.
  - `TestManagerPortBusy`: `Sync` returns an error matching `printers.ErrSharePort` with the text `port 631 is already in use on this host (is CUPS running there?); set CUPS_PORT to a free port`. `Problem()` returns the same text, nothing is advertised, and a later `Sync` with a free port clears it.
  - `TestSetAirPrint`: on and off are stored in `airprint_shared`. When `Sync` fails while turning on, the row goes back to 0 and the error is returned. An unknown id gives `ErrNotFound`.
  - `TestRenameAndRemoveSyncSharing`: both call `Sync` for a shared printer, and a `Sync` error there does not fail the rename or the removal.
  - `TestDiscoverSkipsOwnShares`: a `Found` with URI `ipp://192.168.1.5:631/printers/<own id>` is not listed and changes no printer's URI, even when its UUID equals an added printer's. A `Found` with `/printers/p_other000` is still listed.
  - Handler: `PUT …/airprint` is 401/403 for non-admins, 200 with `"airprint": true`, 400 without a body, and 409 with the port message for `ErrSharePort`.

- [ ] **Step 2: Run** `GOARCH=amd64 go test ./...`. Expected: build failures naming the new fields and types.

- [ ] **Step 3: Implement.**
  - `Listen` errors other than "address in use" are wrapped with their own text.
  - The gateway's `http.Server` has `ReadHeaderTimeout` 10 s and `IdleTimeout` 60 s. Stopping it waits up to 5 s for running requests.
  - In `main`, `Allowed` reads the interface prefixes through `net.InterfaceAddrs()` on each request, so an address change needs no restart. `go manager.Run(ctx)` starts after `Reconcile`. On shutdown, wait for `Run` to return so the mDNS goodbye is sent.

- [ ] **Step 4: Document.**
  - `openapi.json`: the new route and the two printer fields (`TestOpenAPI…` fails until this is done).
  - `docker-compose.yml`: a commented `CUPS_PORT: "631"`.
  - README: a `CUPS_PORT` row and a section "Share printers with iPhones, iPads and Macs (AirPrint)". It says that anyone on the network can print without logging in, that jobs show as "Network (AirPrint)" and don't count toward quotas, that only addresses on the local network are accepted, and what to do when the host runs CUPS. Also correct the opening claim that cupsd is "never over the network", so it describes the gateway.
  - Spec 6.9: replace the first bullet's mechanism with the gateway, and update the footnote in section 5 and the `CUPS_PORT` sentence there.

- [ ] **Step 5: Run** `GOARCH=amd64 go test ./... && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...`. Expected: all pass.

- [ ] **Step 6: Commit** `feat(airprint): let admins share a printer on the network`

---

### Task 5: The AirPrint switch on the Printers page

**Files:**
- Modify: `web/src/pages/Printers.svelte`, `web/src/pages/Printers.test.ts`, `web/src/components/Icon.svelte` (Lucide `share-2`)

**Interfaces:**
- Consumes: the `airprint` and `airprint_problem` printer fields and `PUT /printers/{id}/airprint` from Task 4.

- [ ] **Step 1: Write the failing tests**:
  - Admins see an `AirPrint` button on each card; users don't.
  - The dialog for an unshared printer has the button `Share on this network` and this text: `iPhones, iPads and Macs on your network will see this printer and can print to it without logging in. Their jobs don't count toward page quotas.` Pressing the button sends `PUT /printers/p1/airprint` with `{"enabled":true}`.
  - For a shared printer the button reads `Stop sharing` and sends `false`. The card shows `Shared with AirPrint` to everyone.
  - A 409 shows the server's message in the dialog, which stays open.
  - `airprint_problem` appears on the card as an error, for admins only.

- [ ] **Step 2: Run** `cd web && npx vitest run src/pages/Printers.test.ts`. Expected: the new tests FAIL.

- [ ] **Step 3: Implement** as a third `settings.kind`, `'airprint'`, in the existing dialog.

- [ ] **Step 4: Run** `cd web && npm test && npx svelte-check && npm run build`. Expected: all pass, 0 errors, and sizes inside the budget.

- [ ] **Step 5: Commit** `feat(web): switch AirPrint sharing per printer`

---

### Task 6: Installable app

**Files:**
- Create: `scripts/gen-icons/main.go`, `web/public/manifest.webmanifest`, `web/public/sw.js`, `web/public/icons/{icon-192,icon-512,maskable-512,apple-touch-180}.png`, `web/src/sw.test.ts`, `web/src/components/InstallHint.svelte`, `web/src/components/InstallHint.test.ts`
- Modify: `web/index.html`, `web/src/main.ts`, `web/src/App.svelte`, `internal/server/server.go`, `internal/server/server_test.go`

**Interfaces:**
- Produces: `web/public/sw.js`, registered as `/sw.js?v=<main script file name>`. Its shell cache is named `op-shell-<v>`. Task 7 adds the share handler to it.

- [ ] **Step 1: Write the failing server test** `TestPWAFiles`: `/manifest.webmanifest` has type `application/manifest+json`; `/sw.js` has a JavaScript type and `Cache-Control: no-cache`; `/assets/app.js` has no `no-cache`. Implement it with `mime.AddExtensionType` in the existing `init` and one header in `spa`.

- [ ] **Step 2: Icons and manifest.**
  - `gen-icons` draws the printer glyph as plain rectangles, white on the app's dark `#18181b`, with `image/draw`. The maskable icon keeps the glyph inside the middle 60 %. Run it once and commit the PNGs.
  - Manifest: `name` and `short_name` `OnlinePrinter`, `id` and `start_url` `/`, `scope` `/`, `display` `standalone`, `background_color` and `theme_color` `#18181b`, and the three icons, with `purpose: maskable` on the maskable one.
  - `index.html`: links to the manifest and the apple-touch icon, and a `theme-color` meta for each colour scheme that matches `--bg` in `app.css`: `#ffffff` light, `#09090b` dark.

- [ ] **Step 3: Write the failing worker tests** in `sw.test.ts`. Load the source with `import src from '../public/sw.js?raw'` and run it through `new Function('self', 'caches', 'fetch', src)` with small in-memory fakes:
  - A navigation goes to the network and stores the answer; when the network fails, the stored page is returned.
  - A navigation answered with a non-200 status or from another origin (a tunnel's login page after a redirect) is returned but not stored.
  - `/assets/x.js` is fetched once and then served from the cache.
  - `/api/v1/me`, `/healthz` and any non-GET request are not handled: `respondWith` is never called.
  - `activate` deletes `op-shell-old` and keeps `op-shell-<v>` and `op-share`.

- [ ] **Step 4: Run** `npx vitest run src/sw.test.ts`. Expected: FAIL, the file does not exist.

- [ ] **Step 5: Implement `sw.js`** (network first for navigations, cache first for `/assets/`, `skipWaiting` and `clients.claim`). In `main.ts`, register it when `import.meta.env.PROD && window.isSecureContext && 'serviceWorker' in navigator`. `v` is the last path segment of `import.meta.url`, so each new build installs a new worker. A failed registration is ignored.

- [ ] **Step 6: Write the failing `InstallHint` tests**:
  - On an insecure context it shows `To install OnlinePrinter as an app, open it over HTTPS.` with a `Dismiss` button. After dismissing, a second mount shows nothing (`localStorage` key `op:install-hint`).
  - On a secure context it shows nothing until `beforeinstallprompt`, then an `Install app` button that calls `prompt()` and disappears.
  - It shows nothing when `matchMedia('(display-mode: standalone)')` matches.

- [ ] **Step 7: Implement it** and place it at the top of `<main>` in `App.svelte`.

- [ ] **Step 8: Run** `cd web && npm test && npx svelte-check && npm run build && ls dist`, then `GOARCH=amd64 go test ./internal/server/`. Expected: all pass, and `dist` contains `sw.js`, `manifest.webmanifest` and `icons`.

- [ ] **Step 9: Check in a browser** with the dev binary on `http://localhost` (a secure context): the worker is active, a reload works with the server stopped, and there are no console errors.

- [ ] **Step 10: Commit** `feat(web): make the app installable`

---

### Task 7: Share to print, and take a photo

**Files:**
- Create: `web/src/lib/share.ts`, `web/src/lib/share.test.ts`
- Modify: `web/public/sw.js`, `web/public/manifest.webmanifest`, `web/src/sw.test.ts`, `web/src/App.svelte`, `web/src/App.test.ts`, `web/src/pages/Print.svelte`, `web/src/pages/Print.test.ts`, `web/src/components/Icon.svelte` (Lucide `camera`), `internal/server/server.go`, `internal/server/server_test.go`, `README.md`

**Interfaces:**
- Consumes: `sw.js` from Task 6.
- Produces, in `share.ts`:

```ts
export async function hasShared(): Promise<boolean>
export async function takeShared(): Promise<File[]> // empties the stash; [] when there is none
```

- Stash format, shared by the worker and `share.ts`: cache `op-share`, one entry per file at `/share/<index>`. The body is the file, with headers `Content-Type`, `X-Name` (`encodeURIComponent` of the name) and `X-Time` (ms since epoch).

- [ ] **Step 1: Write the failing worker and server tests**:
  - `POST /share-target` with two `files` in the form data clears an older stash, stores both and answers 303 to `/#/print`.
  - With no files, or when storing fails (storage full), it answers 303 to `/#/print?share=failed`.
  - Server `TestShareTargetWithoutWorker`: `POST /share-target` answers 303 to `/#/print?share=failed` without reading the body. This route is what a browser reaches when the worker isn't installed.

- [ ] **Step 2: Write the failing `share.ts` tests**: files come back in order with name and type; a second `takeShared` returns `[]`; entries older than 1 hour are deleted and not returned; both functions return `false`/`[]` when `caches` is undefined (plain HTTP).

- [ ] **Step 3: Write the failing page tests**:
  - App: after a login, the route is `print` when a file is waiting, and `printers` otherwise.
  - Print: a waiting `good.pdf` is uploaded on mount and listed with `3 pages`. With `#/print?share=failed` the page shows `The shared file didn't arrive. Try sharing it again, or choose it here.`
  - Print: a `Take photo` control exists whose input has `accept="image/*"` and `capture="environment"`. A chosen photo goes through the same upload path as other files.

- [ ] **Step 4: Run** `npx vitest run` and `GOARCH=amd64 go test ./internal/server/`. Expected: the new tests FAIL.

- [ ] **Step 5: Implement.**
  - Manifest: `share_target` with `action` `/share-target`, `method` `POST`, `enctype` `multipart/form-data` and `params.files` `[{ "name": "files", "accept": [...] }]`. The list is the same as `baseAccept` plus `officeAccept` in `Print.svelte`; the slim image already explains why it refuses an Office file.
  - `Print.svelte`: split `addFiles(e)` so both inputs and the stash call `addFileList(files: File[])`.
  - `Take photo` shows only under `@media (pointer: coarse)`; a desktop would just open a second file picker.

- [ ] **Step 6: README.** Add "On your phone": installing (needs HTTPS through a tunnel, `tailscale serve` or `TLS_CERT_FILE`), Android's Share menu, no share menu on iOS (a Safari limit), and taking a photo.

- [ ] **Step 7: Run** `cd web && npm test && npx svelte-check && npm run build`, then `GOARCH=amd64 go test ./...`. Expected: all pass, inside the budget.

- [ ] **Step 8: Check in a browser** on `http://localhost`: post a form with a file to `/share-target`, land on Print with the file listed, reload, and see that it is not added again.

- [ ] **Step 9: Commit** `feat(web): print shared files and photos from the phone`

---

## After the last task

- [ ] Run everything once more: `GOARCH=amd64 go test ./...`, `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...`, `CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build ./...`, and `cd web && npm test && npx svelte-check && npm run build`. Expected: all pass.
- [ ] Refresh the knowledge graph in `graphify-out/`, including the changed docs.

## Needs real hardware (not covered by the tests above)

- Docker: the integration tests, including the gateway against a real cupsd.
- iPhone or iPad: the shared printer appears in the print dialog, a PDF and a photo print, and the job shows under Jobs → All. AirPrint is picky about TXT records, so this is the most likely place for a surprise.
- The same on a Pi whose host runs avahi-daemon, and with a host CUPS on port 631.
- Android over HTTPS: install, share a PDF while logged in and while logged out, and take a photo.

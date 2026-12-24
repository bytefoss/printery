# OnlinePrinter Milestone 3 ("Printer polish") Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** People see what they are about to print (page preview) and what state the printer is in (idle, printing, out of paper, ink levels). The admin sets default options per printer, prints a test page, and can give an old printer a vendor PPD. The `full` image prints Office documents.

**Architecture:**
- **Printer status:** `ipp` gains a second `Get-Printer-Attributes` call, `QueryStatus`, that shares its transport with the existing `Query`. `printers.Service.Status` asks the printer live; an unreachable printer reads as `offline`, not as an error.
- **Defaults and test page:** defaults live in the existing `printers.defaults_json` column. They are validated by `jobs.Validate` against the printer's capabilities, so their route sits in `jobs.Handlers`, beside the test page. The test page is a small PDF generated in Go (`internal/testpage`), saved through `files.Store` and printed through `jobs.Service.Submit`, so it appears in Jobs like any other job.
- **Vendor PPD:** the PPD plumbing already exists: `cups.Client.AddQueue` takes a PPD path, `printers.ppd_path` exists, and `Reconcile` prefers it. The new parts are upload and remove.
- **Office conversion:** `files` learns to recognise Office documents and converts them with an injected `Office` converter. `main` sets the converter only when `soffice` is on `PATH`, which is true only in the `full` image.
- **Preview:** the web app renders PDFs with pdf.js, loaded lazily as its own chunk, from the existing `/files/{id}/content` route. That route already serves the converted PDF for text and Office files.

**Tech Stack:** Go stdlib + the existing `go-ipp`, `pdfcpu`, `modernc.org/sqlite`. Svelte 5 + Vitest. One new npm runtime dependency: `pdfjs-dist`. LibreOffice (`-nogui` packages) only in the `full` image.

**Spec:** `docs/superpowers/specs/2026-12-14-onlineprinter-design.md` (sections 2 Goals/Printers and Printing, 6.1 legacy printers, 6.2, 6.4 office and preview, 6.5 defaults and test page, 7 `CONVERT_TIMEOUT`, 8 `full` image). The roadmap row comes from `docs/superpowers/plans/2026-12-14-m1-print-from-phone.md`.

## Global Constraints

- New env var (spec section 7): `CONVERT_TIMEOUT`.
  - A Go duration, default `120s`.
  - Allowed range: `10s` to `30m`.
  - Error message: `CONVERT_TIMEOUT: "<v>" must be a duration between 10s and 30m`.
- Status (spec 6.2):
  - Attributes asked for: `printer-state`, `printer-state-reasons`, `marker-names`, `marker-levels`, `marker-colors`.
  - Ink/toner is shown only when the printer reports `marker-*`.
- Defaults (spec 6.5):
  - Prefill order on the Print page: the printer's defaults first, then the user's last choices on top. Anything the printer no longer supports is dropped.
  - Only admins set defaults.
  - `page_ranges` is never a default.
- Test page (spec 6.5): "a small built-in PDF (app name, printer name, date, color bars)".
- Vendor PPD (spec 6.1):
  - Stored at `DATA_DIR/ppd/<printer id>.ppd`, admin only.
  - The queue is rebuilt with `lpadmin -P <file>`.
  - When a PPD needs a vendor filter binary that isn't in the image, printing fails with a clear error. The app installs nothing.
- Office (spec 6.4):
  - Only in the `full` image: DOC/DOCX, XLS/XLSX, PPT/PPTX, ODT/ODS/ODP, RTF.
  - Converted with `soffice --headless --convert-to pdf`, one conversion at a time, with a timeout (`CONVERT_TIMEOUT`), in a throwaway profile dir.
  - The resulting PDF is what gets previewed, counted and printed.
  - The slim image rejects Office files with: `Office documents (Word, Excel, PowerPoint, OpenDocument, RTF) need the full image`.
- `full` image (spec 8): `latest` plus `libreoffice-writer-nogui`, `libreoffice-calc-nogui`, `libreoffice-impress-nogui`, `fonts-liberation2` and `fonts-dejavu-core`, with `--no-install-recommends`. No Java, no GUI.
- Carried over:
  - API errors are `{"error": "<human message>"}`.
  - Cookie-authenticated non-GET requests need `X-Requested-With: onlineprinter`.
  - Every new route is in `internal/server/openapi.json`. `TestOpenAPICoversRoutes` enforces this, so each task that adds a route updates the document in the same commit.
  - `CGO_ENABLED=0`. No new Go modules. The only new npm package is `pdfjs-dist`.
- Go tests on this Windows machine: `GOARCH=amd64 go test ./...`. Tests open no real network sockets except `httptest` on 127.0.0.1, and never run a real `lpadmin`, `lp` or `soffice`, except under the existing `integration` build tag.
- Web checks: `cd web && npm test && npx svelte-check`. Bundle (`npm run build`):
  - Main JS chunk ≤ 120 kB raw. That is raised from 100 kB, because the main chunk is already at 99.97 kB and this milestone adds printer settings UI.
  - CSS ≤ 15 kB raw.
  - pdf.js and its worker must be separate, lazily loaded files and never part of the main chunk.
- Commits use Conventional Commits.
- After each task's commit, refresh the knowledge graph with the graphify `--update` flow (`graphify-out/`). The project owner asked for this.

## Review Focus

1. **A conversion that hangs or crashes.**
   - `soffice` stuck past `CONVERT_TIMEOUT`: the whole process group is killed, the throwaway profile and output dirs are removed, and the upload gets 422 `couldn't convert <name> to PDF`.
   - A second upload during a conversion waits its turn, and does not fail.
   - Test owner: Task 5 (`TestSofficeTimeoutKillsAndCleansUp`, `TestOfficeConversionsRunOneAtATime`).
2. **Hostile or look-alike archives.**
   - A ZIP that is not an Office document (a plain `.zip`, or a JAR) is rejected as unsupported, without extracting anything. Only the central directory and a ≤ 100-byte `mimetype` entry are read.
   - An RTF in the slim image is rejected with the full-image message. It is no longer printed as raw markup.
   - Test owner: Task 5 (`TestSniffOffice`, `TestSaveOfficeRules`).
3. **A bad PPD upload.**
   - A file that doesn't start with `*PPD-Adobe:`, or is over 4 MB, gets 400 and changes nothing.
   - When `lpadmin` rejects the PPD, the previous queue stays: the old PPD or driverless keeps working, `ppd_path` is unchanged and the new file is deleted.
   - Removing the printer deletes its vendor PPD.
   - `Reconcile` after a restart uses the vendor PPD.
   - Test owner: Task 4 (`TestSetPPD*`, `TestRemoveDeletesVendorPPD`).
4. **An offline printer's status.**
   - `GET /printers/{id}/status` returns 200 `{"state":"offline"}` within the IPP timeout. It is never a 502, so the Printers page renders.
   - A non-admin user can read status.
   - Test owner: Task 1 (`TestStatusOfflineIs200`).
5. **Defaults that no longer fit the printer.**
   - Capabilities refreshed after defaults were saved (for example, duplex is gone): the Print page drops the unsupported default.
   - The test page prints with the still-valid defaults instead of failing.
   - Test owner: Task 3 (`TestTestPageDropsStaleDefaults`) and Task 7 (`'printer defaults prefill, saved choices win, unsupported dropped'`).

---

## File Structure

```
internal/ipp/printer.go              getAttributes (shared transport), Query, QueryStatus
internal/ipp/status.go               Status, Reason, Marker, ParseStatus
internal/printers/store.go           Printer gains Defaults (json.RawMessage) and Driver ("everywhere"|"ppd")
internal/printers/service.go         Status, SetDefaults, SetPPD, ClearPPD; Remove deletes vendor PPD
internal/printers/handlers.go        GET /printers/{id}/status, POST/DELETE /printers/{id}/ppd
internal/testpage/testpage.go        PDF(printerName string, now time.Time) []byte
internal/jobs/defaults.go            CleanDefaults, Service.TestPage
internal/jobs/handlers.go            PUT /printers/{id}/defaults, POST /printers/{id}/test-page
internal/files/sniff.go              KindOffice, zip signal, OLE and RTF magic
internal/files/office.go             officeZip, SofficeToPDF (one at a time, timeout, throwaway profile)
internal/files/office_unix.go        process-group kill (build tag unix)
internal/files/office_other.go       plain kill elsewhere
internal/files/files.go              Store.Office; Save converts office files
internal/config/config.go            ConvertTimeout
internal/users/handlers.go           /me gains features.office
internal/server/openapi.json         every new route
cmd/onlineprinter/main.go            wire Office when soffice is on PATH
docker/Dockerfile                    `full` stage
docker-compose.yml                   comment showing target: full
web/src/lib/pdf.ts                   lazy pdf.js wrapper: loadPdf(url)
web/src/lib/printPrefs.ts            loadOpts(printerId, caps, defaults)
web/src/components/PreviewDialog.svelte
web/src/components/PrinterStatus.svelte
web/src/components/PrintOptions.svelte   + ranges prop (false hides page ranges)
web/src/pages/Printers.svelte        status, Defaults, Test page, Driver
web/src/pages/Print.svelte           defaults prefill, status warning, office accept, Preview
web/src/components/Icon.svelte       + eye, sliders, file-check, alert
README.md                            status, defaults, test page, PPD, full image, CONVERT_TIMEOUT
```

---

### Task 1: Printer status and ink levels

**Files:**
- Create: `internal/ipp/status.go`, `internal/ipp/status_test.go`
- Modify: `internal/ipp/printer.go`, `internal/printers/service.go`, `internal/printers/handlers.go`, `internal/printers/handlers_test.go`, `internal/printers/service_test.go`, `internal/server/openapi.json`

**Interfaces:**
- Produces:
  - `ipp.Status{State string; Reasons []Reason; Markers []Marker}` with JSON `state`, `reasons`, `markers`.
  - `ipp.Reason{Code, Label, Severity string}`, where Severity is `"error"` or `"warning"`.
  - `ipp.Marker{Name string; Level int; Color string}`. Level is 0–100, or -1 when unknown.
  - `ipp.ParseStatus(goipp.Attributes) Status`
  - `ipp.QueryStatus(ctx, uri string) (Status, error)`
  - `printers.Service.QueryStatus func(context.Context, string) (ipp.Status, error)` (an injectable field, like `Query`)
  - `printers.Service.Status(ctx, id) (ipp.Status, error)`
  - `GET /api/v1/printers/{id}/status` (RequireUser)

- [ ] **Step 1: Write the failing tests**

- `TestParseStatus` (table):
  - `printer-state` 3 → `idle`, 4 → `printing`, 5 → `stopped`.
  - Reasons:
    - `none` is dropped.
    - `media-empty-error` → `{Code:"media-empty", Label:"Out of paper", Severity:"error"}`.
    - `toner-low-report` → `{Label:"Ink or toner low", Severity:"warning"}`.
    - `media-jam` (no suffix) → error `Paper jam`.
    - `cover-open` and `door-open` → error `Cover open`.
    - `marker-supply-empty-error` → error `Ink or toner empty`.
    - An unknown `spool-area-full-warning` → warning `Spool area full` (hyphens become spaces, first letter upper-case).
  - Markers: names, levels and colors are zipped by index. Levels -1, -2 and -3 → -1. Levels above 100 → 100. When the color lists are shorter, the missing colors are `""`.
- `TestStatusOfflineIs200`: `QueryStatus` returns an error wrapping `ipp.ErrUnreachable`. The handler answers 200 with `{"state":"offline","reasons":[],"markers":[]}`. Any other error is 502 `couldn't read the printer's status`. An unknown id is 404.
- `TestStatusForUser`: a `user`-role cookie gets 200.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/ipp/ ./internal/printers/`
Expected: FAIL to build (`undefined: ParseStatus`, `undefined: Service.Status`).

- [ ] **Step 3: Implement**

- Factor the HTTP and IPP exchange out of `Query` into `getAttributes(ctx, uri string, requested []string) (goipp.Attributes, error)`. Keep every existing error wrap, including `ErrUnreachable`.
- `Query` becomes `ParseCapabilities(getAttributes(..., requestedAttributes))`.
- `QueryStatus` asks for `printer-state`, `printer-state-reasons`, `marker-names`, `marker-levels` and `marker-colors`.
- Severity rule:
  - A `-error` suffix → error. A `-warning` or `-report` suffix → warning.
  - No suffix → error for `media-jam`, `media-empty`, `media-needed`, `cover-open`, `door-open`, `input-tray-missing`, `output-area-full`, `marker-supply-empty` and `toner-empty`; warning otherwise.
- Labels for the known codes:

  | Codes | Label |
  |---|---|
  | `media-needed` | Load paper |
  | `input-tray-missing` | Paper tray missing |
  | `output-area-full` | Output tray full |
  | `marker-supply-low`, `toner-low` | Ink or toner low |
  | `marker-supply-empty`, `toner-empty` | Ink or toner empty |
  | `offline` | Offline |

- `printers.Service.Status` looks up the printer (`ErrNotFound`, so 404) and calls `s.QueryStatus(ctx, p.URI)`. `main` sets `QueryStatus: ipp.QueryStatus`.
- Add the route to `openapi.json`, with a `Status` schema.

- [ ] **Step 4: Run tests**

Run: `GOARCH=amd64 go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit** `feat(printers): live status, errors and ink levels`, then refresh the graph.

---

### Task 2: Per-printer default options

**Files:**
- Create: `internal/jobs/defaults.go`, `internal/jobs/defaults_test.go`
- Modify: `internal/printers/store.go`, `internal/printers/service.go`, `internal/jobs/handlers.go`, `internal/jobs/handlers_test.go`, `internal/server/openapi.json`

**Interfaces:**
- Consumes: `jobs.Validate(o Options, c ipp.Capabilities, pages int) error`, `jobs.Options`.
- Produces:
  - `printers.Printer.Defaults json.RawMessage` (JSON `defaults`: `null` when unset).
  - `printers.Service.SetDefaults(ctx, id string, raw []byte) error`. A nil `raw` stores NULL.
  - `jobs.CleanDefaults(raw json.RawMessage, c ipp.Capabilities) Options`. It returns only the fields `Validate` accepts one at a time, so a stale field is dropped rather than failing the rest.
  - `PUT /api/v1/printers/{id}/defaults` (RequireAdmin). The body is an `Options` object, or `null` to clear. Answers 200 with the printer.

- [ ] **Step 1: Write the failing tests**

- `TestSetDefaultsAPI`:
  - An admin PUTs `{"sides":"two-sided-long-edge","color_mode":"monochrome"}` and gets 200. `GET /printers/{id}` then shows them under `defaults`.
  - A user gets 403.
  - `{"page_ranges":"1-2"}` gets 400 `page ranges can't be a default`.
  - An option the printer doesn't support gets 400 with `Validate`'s message.
  - `null` gets 200, and `defaults` reads `null` afterwards.
  - A printer with no cached capabilities: the server fetches them first. If the printer is unreachable, 502.
- `TestCleanDefaults`: saved `{"sides":"two-sided-long-edge","copies":3}` against capabilities without duplex → `{copies:3}`. Bad JSON → empty `Options`.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/jobs/ ./internal/printers/`
Expected: FAIL to build.

- [ ] **Step 3: Implement**

- `selectPrinters` also reads `p.defaults_json`.
- The handler sits in `jobs.Handlers`, because `jobs` owns `Options` and `Validate` and already imports `printers`. It validates with `pages = 1`, after rejecting `page_ranges`. Capabilities come through the existing `Service.capabilities`.
- Add the route to `openapi.json`. Add `defaults` to the printer schema.

- [ ] **Step 4: Run tests**

Run: `GOARCH=amd64 go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit** `feat(printers): default print options per printer`, then refresh the graph.

---

### Task 3: Test page

**Files:**
- Create: `internal/testpage/testpage.go`, `internal/testpage/testpage_test.go`
- Modify: `internal/jobs/defaults.go`, `internal/jobs/handlers.go`, `internal/jobs/handlers_test.go`, `internal/server/openapi.json`

**Interfaces:**
- Consumes: `files.Store.Save`, `jobs.Service.Submit`, `CleanDefaults` (Task 2).
- Produces:
  - `testpage.PDF(printerName string, now time.Time) []byte`
  - `jobs.Service.TestPage(ctx, u auth.User, printerID string) ([]Job, error)`
  - `POST /api/v1/printers/{id}/test-page` (RequireAdmin). Answers 201 with the jobs, like `POST /jobs`.

- [ ] **Step 1: Write the failing tests**

- `TestTestPagePDF`:
  - The output starts with `%PDF-1.4` and ends with `%%EOF`.
  - `pdfcpu`'s page count is 1.
  - The bytes contain `OnlinePrinter`, the printer name and `2026-12-16` for a fixed `now`.
  - A name with `(`, `)` and `\` is escaped and still parses.
  - A non-Latin-1 name is replaced by `?` characters rather than breaking the file.
- `TestTestPageAPI`: an admin gets 201 and one job whose file is named `Test page.pdf`. The fake `lp` runner saw the queue id. A user gets 403.
- `TestTestPageDropsStaleDefaults`: the defaults include a duplex the printer no longer has. The job still prints, without `-o sides`.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/testpage/ ./internal/jobs/`
Expected: FAIL to build.

- [ ] **Step 3: Implement**

- The PDF is hand-written (no new module):
  - One A4 page (595×842), with the base-14 font Helvetica, so nothing is embedded.
  - Text: "OnlinePrinter test page", the printer name, `now` as `2006-01-02 15:04 MST`, and "If you can read this and the bars below show cyan, magenta, yellow and black, printing works."
  - Four filled rectangles in CMYK (`k` operator).
  - Byte offsets in the xref table are computed while writing.
  - Strings are escaped (`\`, `(`, `)`), and anything outside printable ASCII becomes `?`.
- `TestPage`:
  1. Saves the bytes through `Files.Save(ctx, u.ID, "Test page.pdf", …)`.
  2. Takes the options from `CleanDefaults(printer.Defaults, caps)`.
  3. Calls `Submit`.
- Admins have no quota, so the test page never charges one.
- Add the route to `openapi.json`.

- [ ] **Step 4: Run tests**

Run: `GOARCH=amd64 go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit** `feat(printers): print a test page`, then refresh the graph.

---

### Task 4: Vendor PPD for legacy printers

**Files:**
- Modify: `internal/printers/service.go`, `internal/printers/store.go`, `internal/printers/handlers.go`, `internal/printers/service_test.go`, `internal/printers/handlers_test.go`, `internal/server/openapi.json`, `README.md`

**Interfaces:**
- Consumes: `cups.Client.AddQueue(ctx, id, uri, ppdPath string) error` (it already maps a non-empty `ppdPath` to `-P`); `Service.PPDCacheDir` (= `DATA_DIR/ppd`).
- Produces:
  - `printers.Printer.Driver string` (JSON `driver`: `"ppd"` when `PPDPath != ""`, else `"everywhere"`).
  - `printers.ErrBadPPD`
  - `printers.Service.SetPPD(ctx, id string, r io.Reader) error`
  - `printers.Service.ClearPPD(ctx, id string) error`
  - `POST /api/v1/printers/{id}/ppd`: multipart field `ppd`, RequireAdmin, 200 with the printer.
  - `DELETE /api/v1/printers/{id}/ppd`: RequireAdmin, 200 with the printer.

- [ ] **Step 1: Write the failing tests**

- `TestSetPPD`: a valid PPD is written to `PPDCacheDir/<id>.ppd`. The runner saw `lpadmin` with `-P` and that path, `ppd_path` is set, and `driver` is `"ppd"`.
- `TestSetPPDRejectsNonPPD`: content not starting with `*PPD-Adobe:` → `ErrBadPPD`. Content over 4 MB → `ErrBadPPD`. In both cases no file is written and `lpadmin` isn't called.
- `TestSetPPDLpadminFailsKeepsOld`: the fake runner fails `lpadmin`. The error message includes CUPS's output, `ppd_path` keeps its old value, the new file is gone, and an earlier vendor PPD file is still in place.
- `TestClearPPD`: the queue is rebuilt with the cached everywhere PPD when it exists, else `-m everywhere`. `ppd_path` becomes NULL, the vendor file is deleted, and `driver` is `"everywhere"`.
- `TestRemoveDeletesVendorPPD`
- `TestReconcileUsesVendorPPD`: this already holds; the test pins it.
- Handler: a user gets 403. A missing `ppd` field gets 400. `ErrBadPPD` gets 400 `that file isn't a PPD printer driver`. An `lpadmin` failure gets 400 `CUPS rejected this driver: <output>`.

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/printers/`
Expected: FAIL to build.

- [ ] **Step 3: Implement**

- `SetPPD`:
  1. Reads at most 4 MB + 1 byte and checks the prefix.
  2. Writes to `<id>.ppd.new`.
  3. Calls `AddQueue(…, <id>.ppd.new)`. `lpadmin -P` copies the PPD into CUPS's own directory, so CUPS never needs the source path again.
  4. On failure, removes `.new`; the old `<id>.ppd` and `ppd_path` are untouched.
  5. On success, renames `.new` over `<id>.ppd` and sets `ppd_path` to `<id>.ppd`. That is the file `Reconcile` uses after a restart.
- The path is built only from the validated printer id (`checkQueue` rules), never from the upload's file name.
- Add both routes to `openapi.json`. Add `driver` to the printer schema.
- README: a section "Printer settings" covering status and ink, defaults, test page, and "Old printers: vendor PPD". The PPD part says the app ships no drivers, and that a PPD needing a vendor filter binary fails with CUPS's message.

- [ ] **Step 4: Run tests**

Run: `GOARCH=amd64 go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit** `feat(printers): vendor PPD upload for legacy printers`, then refresh the graph.

---

### Task 5: Office documents and the `full` image

**Files:**
- Create: `internal/files/office.go`, `internal/files/office_unix.go`, `internal/files/office_other.go`, `internal/files/office_test.go`
- Modify: `internal/files/sniff.go`, `internal/files/sniff_test.go`, `internal/files/files.go`, `internal/files/handlers.go`, `internal/files/files_test.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/users/handlers.go`, `internal/users/handlers_test.go`, `cmd/onlineprinter/main.go`, `docker/Dockerfile`, `docker-compose.yml`, `README.md`, `internal/server/openapi.json` (the `Me` schema)

**Interfaces:**
- Produces:
  - `files.KindOffice Kind = "office"`
  - `files.ErrNeedsFull`
  - `files.Store.Office func(ctx context.Context, src, dst string) error` (nil means not available)
  - `files.SofficeToPDF(timeout time.Duration) func(ctx, src, dst string) error`
  - `config.Config.ConvertTimeout time.Duration`
  - `/me` gains `"features":{"office":bool}`. `users.Handlers` gets `Office bool`.

- [ ] **Step 1: Write the failing tests**

- `TestSniffOffice`:
  - The OLE magic `D0 CF 11 E0 A1 B1 1A E1` → `KindOffice`.
  - `{\rtf1` → `KindOffice`, not text.
  - `PK\x03\x04` → the internal zip signal.
  - The existing PDF, JPEG, PNG and text cases are unchanged.
- `TestOfficeZip`: build archives in the test with `archive/zip`:
  - `[Content_Types].xml` + `word/document.xml` → true. The same with `xl/` and `ppt/` → true.
  - A first entry `mimetype` = `application/vnd.oasis.opendocument.text` → true. The same for `spreadsheet` and `presentation`.
  - A plain zip with `a.txt` → false.
  - A `mimetype` of 10 kB → false, after reading only 100 bytes.
  - Not a zip → false.
- `TestSaveOfficeRules`:
  - With `Office` nil, a DOCX gets `ErrNeedsFull`. The handler maps it to 415 with the exact full-image message, and no file is left on disk.
  - With a fake `Office` that writes `one.pdf`: kind `office`, `pages` from the converted PDF, `print_path` the PDF, and `/files/{id}/content` serves `application/pdf`.
  - A fake converter that errors → 422 `couldn't convert <name> to PDF`. Both files are removed.
- `TestOfficeConversionsRunOneAtATime`: two concurrent `Save`s with a fake converter that blocks on a channel. The second converter call starts only after the first returns.
- `TestSofficeTimeoutKillsAndCleansUp`: skipped unless `runtime.GOOS != "windows"`. It points `SofficeToPDF` at a fake `soffice` shell script (on a temp `PATH`) that sleeps and spawns a child that also sleeps.
  - With a 1 s timeout: the call returns an error within 3 s, and the throwaway profile and outdir are gone.
  - `ps` or `kill -0` on the child's pid (the script writes it to a file) shows it is dead.
- `TestSofficeArgs`: same skip. The fake script records its argv. The args include `--headless`, `--convert-to pdf`, `--outdir <tmp>` and `-env:UserInstallation=file://<tmp profile>`, and the result is moved to `dst`.
- `TestConvertTimeoutVar`: the default is 120 s. `5s` and `1h` are rejected with the exact message. `90s` is accepted.
- `TestMeReportsOfficeFeature`

- [ ] **Step 2: Run to verify failure**

Run: `GOARCH=amd64 go test ./internal/files/ ./internal/config/ ./internal/users/`
Expected: FAIL to build.

- [ ] **Step 3: Implement**

- `Save`:
  - A zip signal → `officeZip(path)`. False → `ErrUnsupported`.
  - Office with `s.Office == nil` → `ErrNeedsFull`.
  - Otherwise convert into `pdfPath` through a dedicated one-slot semaphore (separate from `bounded`, so conversions queue while uploads of other kinds don't). Then count pages like text.
- `SofficeToPDF`:
  1. Creates `os.MkdirTemp` for the profile and for the outdir.
  2. Runs `soffice --headless --norestore --convert-to pdf --outdir <out> -env:UserInstallation=file://<profile> <src>` under `context.WithTimeout`.
  3. Moves `<out>/<base>.pdf` to `dst`, then removes both dirs (`defer`).
- Kill on timeout: in `office_unix.go`, `SysProcAttr{Setpgid:true}` and `cmd.Cancel` kills `-pid`. `office_other.go` keeps the default kill.
- `main`: `if _, err := exec.LookPath("soffice"); err == nil`, set `Office: files.SofficeToPDF(cfg.ConvertTimeout)` and log `"office", true`.
- The `full` stage in the Dockerfile goes after `runtime` and before `smoke`. It sets `HOME=/tmp`, because LibreOffice wants a writable home.
- `docker-compose.yml`: a comment line showing `target: full`.
- README:
  - Add `CONVERT_TIMEOUT` to the Configuration table.
  - A "Office documents (full image)" section: build or pull `full`, the accepted types, and the timeout.
  - Remove the "Office documents come later" limit line.

- [ ] **Step 4: Run tests**

Run: `GOARCH=amd64 go test ./...`
Expected: PASS. The two `soffice` tests report SKIP on Windows.

- [ ] **Step 5: Commit** `feat(files): office documents in the full image`, then refresh the graph.

---

### Task 6: Web: printer status, defaults, test page and driver on the Printers page

**Files:**
- Create: `web/src/components/PrinterStatus.svelte`, `web/src/components/PrinterStatus.test.ts`
- Modify: `web/src/pages/Printers.svelte`, `web/src/pages/Printers.test.ts`, `web/src/components/PrintOptions.svelte`, `web/src/components/Icon.svelte`, `web/src/app.css`

**Interfaces:**
- Consumes:
  - `GET /printers/{id}/status` (Task 1)
  - `PUT /printers/{id}/defaults` (Task 2)
  - `POST /printers/{id}/test-page` (Task 3)
  - `POST`/`DELETE /printers/{id}/ppd` (Task 4)
  - the printer fields `defaults` and `driver`
- Produces:
  - `PrinterStatus` component (prop `status`)
  - `PrintOptions` prop `ranges = true`

- [ ] **Step 1: Write the failing tests**

- `PrinterStatus.test.ts`:
  - `'shows state, reasons and ink'`: `{state:"idle", reasons:[{label:"Ink or toner low", severity:"warning"}], markers:[{name:"Black", level:20, color:"#000000"}]}` shows `Idle`, `Ink or toner low`, and a meter labelled `Black 20%`.
  - `'offline'`: shows `Offline` and no meters.
  - `'level -1 shows unknown'`
- `Printers.test.ts`:
  - `'each printer shows its status'`: `/status` is fetched per printer.
  - `'admin sets defaults'`: the Defaults dialog has no page-range field. Saving PUTs only the changed options. A 400 shows the server message.
  - `'admin prints a test page'`: a POST to `/test-page`, then the toast-like status `Test page sent`.
  - `'admin uploads and removes a PPD'`: the multipart POST carries field `ppd`. `driver` `ppd` shows `Vendor driver (PPD)` and a Remove button; Remove sends DELETE.
  - `'user sees status but no settings buttons'`

- [ ] **Step 2: Run to verify failure**

Run: `cd web && npx vitest run src/components/PrinterStatus.test.ts src/pages/Printers.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement**

- The status line goes inside each printer card. Ink uses `<meter min=0 max=100>` with a text label. The color is decoration only, so the label carries the meaning (WCAG).
- The Defaults dialog reuses `PrintOptions` with `ranges={false}` and `pages={1}`.
- Driver dialog: a file input with `accept=".ppd"`, the current driver, and Remove.
- Icons from Lucide: `eye`, `sliders-horizontal` (as `sliders`), `file-check`, `triangle-alert` (as `alert`).

- [ ] **Step 4: Run web checks**

Run: `cd web && npm test && npx svelte-check`
Expected: PASS, 0 errors.

- [ ] **Step 5: Commit** `feat(web): printer status, defaults, test page and driver`, then refresh the graph.

---

### Task 7: Web: preview with pdf.js, defaults prefill, status warning and Office on the Print page

**Files:**
- Create: `web/src/lib/pdf.ts`, `web/src/components/PreviewDialog.svelte`, `web/src/components/PreviewDialog.test.ts`
- Modify: `web/package.json` (+ `pdfjs-dist` in `dependencies`), `web/package-lock.json`, `web/src/lib/printPrefs.ts`, `web/src/lib/printPrefs.test.ts`, `web/src/pages/Print.svelte`, `web/src/pages/Print.test.ts`, `web/src/lib/me.ts` (`features`), `web/src/app.css`

**Interfaces:**
- Consumes: `/files/{id}/content` (it serves the PDF for pdf, text and office, and the image for jpeg/png), the printer `defaults`, `/printers/{id}/status`, `Me.features.office`.
- Produces:
  - `loadPdf(url: string): Promise<{ pages: number; render(page: number, canvas: HTMLCanvasElement, cssWidth: number): Promise<void>; destroy(): void }>`
  - `loadOpts(printerId, caps, defaults?)`

- [ ] **Step 1: Write the failing tests**

- `printPrefs.test.ts`, `'printer defaults prefill, saved choices win, unsupported dropped'`:
  - Defaults `{sides:"two-sided-long-edge", color_mode:"monochrome"}` and saved `{color_mode:"color"}` give `{sides:…long-edge, color_mode:"color"}`.
  - When the capabilities lack duplex, `sides` is dropped.
- `PreviewDialog.test.ts` (mocks `../lib/pdf`):
  - `'pdf shows page 1 of N and pages through'`: Next and Prev call `render(2)` and `render(1)`. Prev is disabled on page 1 and Next on the last page.
  - `'image kinds show an img, no pdf.js'`: `loadPdf` is not called.
  - `'load error shows a message'`: `Couldn't show a preview. You can still print.`
  - `'closing destroys the document'`
- `Print.test.ts`:
  - `'each ready file has a Preview button that opens the dialog'`
  - `'office files are accepted when the server has the full image'`: the file input's `accept` includes `.docx` only when `/me` says `features.office`.
  - `'warns when the printer has an error'`: status `media-empty` error shows `Office: Out of paper` near the printer picker. Offline shows `Office is offline`. Printing is still allowed.

- [ ] **Step 2: Run to verify failure**

Run: `cd web && npx vitest run src/lib/printPrefs.test.ts src/components/PreviewDialog.test.ts src/pages/Print.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement**

- `npm install pdfjs-dist` (current major).
- `lib/pdf.ts` is the only file that imports it: `const pdfjs = await import('pdfjs-dist')`. The worker comes from `import('pdfjs-dist/build/pdf.worker.min.mjs?url')`, so both stay out of the main chunk.
- Rendering:
  - Render one page at a time at `cssWidth × devicePixelRatio`, capped at 2× to keep memory low on phones.
  - Use `withCredentials: true` (same origin, so the cookie goes along).
- The Preview button sits on each uploaded row. The dialog is native `<dialog>`, like the others. Escape and Close return focus to the button.
- Office `accept` additions: `.doc,.docx,.xls,.xlsx,.ppt,.pptx,.odt,.ods,.odp,.rtf` plus their MIME types.

- [ ] **Step 4: Run web checks and the bundle**

Run: `cd web && npm test && npx svelte-check && npm run build`
Expected:
- All pass, 0 errors.
- The main `index-*.js` is ≤ 120 kB and CSS is ≤ 15 kB.
- The build output lists the pdf.js chunk and worker as separate files.

- [ ] **Step 5: Commit** `feat(web): page preview, printer defaults and status on print`, then refresh the graph.

---

## Final checks (after Task 7)

- `GOARCH=amd64 go test ./...` → all ok. `cd web && npm test && npx svelte-check && npm run build` → green and within budget.
- Graph refreshed, with the node and edge counts reported.
- Manual, where Docker is available:
  - `docker build -f docker/Dockerfile --target full -t onlineprinter:full .` → builds. Report the compressed size.
  - Inside it, upload a DOCX and an ODS: both preview and print.
  - Run the `latest` target and check that the same DOCX gets the full-image message.
- Manual on a real printer (the owner's Pi):
  - Status and ink show, and pulling the paper tray shows an error.
  - Set defaults, then check that Print pre-fills them.
  - The test page prints.
  - Preview works on an Android phone.
- Out of scope, so do not build: discovery's background refresh (status is fetched on page open), AirPrint re-share and `CUPS_PORT` (M4), and multi-arch CI publishing (M6).

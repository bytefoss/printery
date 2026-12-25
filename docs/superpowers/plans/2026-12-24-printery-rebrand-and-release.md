# Printery Rename, Logo and First Release: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rename OnlinePrinter to Printery with a new logo, and make a version tag publish tested images to `bytefoss/printery`.

**Architecture:** A scripted rename in one commit, then one small `Brand` component and one icon generator that share the logo's geometry. GitHub Actions runs every check in containers, and the release workflow calls the same checks before it builds and pushes.

**Tech Stack:** Go 1.26, Svelte 5, Docker buildx, GitHub Actions, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-24-printery-rebrand-and-release-design.md`

## Global Constraints

- Display name `Printery`. Go module `github.com/bytefoss/printery`. Binary `/usr/local/bin/printery`. Database `/data/printery.db`. Header `X-Requested-With: printery`.
- Images `bytefoss/printery` and `ghcr.io/bytefoss/printery`, for `linux/amd64`, `linux/arm64`, `linux/arm/v7`.
- Tags: `X.Y.Z`, `X.Y`, `latest`; `X.Y.Z-full`, `X.Y-full`, `full`.
- Licence MIT, `Copyright (c) 2026 ByteFOSS`. The Lucide notice stays in the README.
- Files under `docs/superpowers` keep the old name. `graphify-out/` is never staged.
- Commits follow Conventional Commits.
- `go env GOARCH` is `386` on this PC: run Go tests and vet with `GOARCH=amd64`.
- Pushing, tagging, publishing and anything on the Pi wait for the owner's yes. Tokens are never typed, printed or committed.

## Decisions made while planning

- **The abbreviation `op` goes too.** It is short for the old name and shows up where users see it (API tokens start with `op_`). Changing it after a release would log everyone out and break their tokens.
- **The switched-off-printer fix (Task 6) comes after the first push.** It needs the reasons a real CUPS reports. This PC has no Docker; GitHub's build machines do, so the Pi stays untouched. Until then one known test is red, and the release workflow can't publish because it requires every test.
- **Remote access guides** already exist in the README, so nothing is added there.

## Review Focus

1. A browser that still has the old installed app: the new service worker must delete caches starting with `op-`. Test in Task 1.
2. The favicon on a dark browser tab: the mark must not be black on black. Test in Task 2.
3. A printer that is switched off and back on: the job goes `queued`, then `printing`, then `done`, without help. Test in Task 6.
4. A job paused for a reason unrelated to the connection, such as no paper, must stay `printing` with the printer's own message. Test in Task 6.
5. A pre-release tag such as `v0.2.0-rc.1` must not move `latest`, `full` or `0.2`. Checked in Task 7.

---

### Task 1: Rename

**Files:**
- Rename: `cmd/onlineprinter` → `cmd/printery`
- Modify: every file listed by `git grep -il onlineprinter -- . ':!docs/superpowers'`, plus the `op` names below

**Interfaces:**
- Produces: import path `github.com/bytefoss/printery/internal/...` and `github.com/bytefoss/printery/web`; binary `printery`.

- [ ] **Step 1: Change the test for old caches first.** In `web/src/sw.test.ts`, the clean-up test opens `op-shell-index-1.js`, `op-share`, `printery-shell-index-1.js`, `printery-shell-index-2.js` and `printery-share`, and expects only the last two to remain.
- [ ] **Step 2: Run** `cd web && npx vitest run src/sw.test.ts`. Expected: FAIL.
- [ ] **Step 3: Rename in this order.** `git mv cmd/onlineprinter cmd/printery`, then replace in tracked files outside `docs/superpowers`:

| Order | From | To |
|---|---|---|
| 1 | `"onlineprinter/internal/`, `"onlineprinter/web"` | `"github.com/bytefoss/printery/internal/`, `"github.com/bytefoss/printery/web"` |
| 2 | `module onlineprinter` | `module github.com/bytefoss/printery` |
| 3 | `OnlinePrinter` | `Printery` |
| 4 | `onlineprinter` | `printery` |
| 5 | cookie `op_session` | `printery_session` |
| 6 | token prefix `op_` (`internal/auth/tokens.go`, its tests, `openapi.json`, `Account.test.ts`) | `printery_` |
| 7 | caches `op-shell-`, `op-share` | `printery-shell-`, `printery-share` |
| 8 | AirPrint host `"op-"` | `"printery-"` |
| 9 | `OP_MDNS_TESTS` | `PRINTERY_MDNS_TESTS` |

  Then `gofmt -w cmd internal scripts web/embed.go`. In the README's clone line use `https://github.com/bytefoss/printery`.
- [ ] **Step 4: Search for leftovers.** Expected: no output from either.

```bash
git grep -n -i "onlineprinter\|online printer" -- . ':!docs/superpowers'
git grep -n -E "\bop[_-](session|share|shell|ab)|OP_MDNS" -- . ':!docs/superpowers' ':!web/src/sw.test.ts'
```

- [ ] **Step 5: Run every check.** Expected: all pass, `svelte-check` 0 errors.

```bash
test -z "$(gofmt -l cmd internal scripts)"
GOARCH=amd64 go vet ./... && GOARCH=amd64 go test ./...
GOOS=linux GOARCH=amd64 go vet -tags integration ./...
for a in amd64 arm64 arm; do GOOS=linux GOARCH=$a GOARM=7 CGO_ENABLED=0 go build -o /dev/null ./cmd/printery; done
(cd web && npx vitest run && npx svelte-check && npm run build)
bash -n scripts/smoke.sh && bash -n scripts/smoke-entry.sh
```

- [ ] **Step 6: Commit** `refactor!: rename the project to Printery`

---

### Task 2: Logo

**Files:**
- Create: `web/public/icons/logo.svg`, `web/src/components/Brand.svelte`, `web/src/components/Brand.test.ts`, `scripts/gen-icons/main_test.go`
- Modify: `scripts/gen-icons/main.go`, `web/public/icons/*.png` (generated), `web/index.html`, `web/src/App.svelte`, `web/src/pages/Login.svelte`, `web/src/pages/Setup.svelte`, `web/src/app.css`, `README.md`

**Interfaces:**
- Produces: `<Brand />`, no props: the mark plus the word `Printery` inside `span.brand`. In Go: `func inside(x, y float64) bool` on the 256 grid.

The mark, exactly:

```
M52 40 A16 16 0 0 1 68 24 H106 A98 98 0 0 0 204 122 V216 A16 16 0 0 1 188 232 H68 A16 16 0 0 1 52 216 Z
M126 24 H156 A48 48 0 0 0 204 72 V102 A78 78 0 0 1 126 24 Z
M174 24 H204 V54 A30 30 0 0 1 174 24 Z
```

- [ ] **Step 1: Write the failing tests.**

```go
func TestInside(t *testing.T) {
	for _, c := range []struct {
		x, y float64
		want bool
	}{
		{100, 180, true},  // page
		{53, 25, false},   // rounded corner
		{200, 28, true},   // corner dot, radius < 30
		{204 - 39, 25, false}, // first gap, 30 to 48
		{204 - 63, 25, true},  // ring, 48 to 78
		{204 - 88, 25, false}, // second gap, 78 to 98
		{40, 128, false}, {210, 128, false},
	} {
		require.Equal(t, c.want, inside(c.x, c.y), "%v,%v", c.x, c.y)
	}
}
```

  `Brand.test.ts`: the text is `Printery`; the SVG has `aria-hidden="true"` and `fill="currentColor"`. It also reads `logo.svg?raw` and expects the three paths above and a `prefers-color-scheme: dark` rule.
- [ ] **Step 2: Run** `GOARCH=amd64 go test ./scripts/gen-icons` and `npx vitest run src/components/Brand.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement.** `gen-icons` samples `inside` 8×8 per pixel for smooth edges and keeps its four file names. The mark covers .66 of `icon-192` and `icon-512`, .62 of `apple-touch-180` and .5 of `maskable-512`. `Brand` replaces the four copies of the brand markup. `index.html` lists `logo.svg` as `image/svg+xml` before the PNG icon. The README opens with the logo at 96 px.
- [ ] **Step 4: Run** `go run ./scripts/gen-icons`, both tests, then the whole web suite, `svelte-check` and `npm run build`. Expected: PASS, 0 errors.
- [ ] **Step 5: Look at it.** In the built-in browser: login, setup and the main screen at 375 px and desktop, light and dark. Render the mark at 16 px beside the Cast and Wi-Fi symbols. If it reads as Cast, change the radii in `logo.svg`, `Brand.svelte` and `inside` together and say so.
- [ ] **Step 6: Commit** `feat(web): add the Printery logo`

---

### Task 3: Licence and the root-only Office tests

**Files:** Create `LICENSE`. Modify `internal/files/office_test.go`, `README.md`

- [ ] **Step 1: See the cause.** `fakeSoffice` uses `t.TempDir()`, which sits in a folder only root can enter, while the app runs the converter as `nobody`. The fake also writes `argv`, `child` and `profile` next to itself.
- [ ] **Step 2: Fix the helper.** `fakeSoffice` uses `os.MkdirTemp("", "fake-soffice-")`, `chmod 0777` and `t.Cleanup(os.RemoveAll)`. `TestSofficeRunsUnprivileged` then uses the same helper instead of its own copy. The app's code does not change.
- [ ] **Step 3: Run** `GOARCH=amd64 go test ./internal/files` and `GOOS=linux GOARCH=amd64 go vet ./internal/files`. Expected: PASS here (the Office tests skip on Windows). The real proof is the root run in Task 5.
- [ ] **Step 4: Add** the MIT text to `LICENSE` and a `## Licence` section to the README linking to it.
- [ ] **Step 5: Commit** `test(files): let the unprivileged converter reach its fake` and `docs: add the MIT licence`

---

### Task 4: Test workflow and browser test

**Files:**
- Create: `.github/workflows/test.yml`, `web/playwright.config.ts`, `web/e2e/print.e2e.ts`
- Modify: `web/package.json`, `web/package-lock.json`, `scripts/smoke-entry.sh`, `docker/Dockerfile`, `README.md`, `.gitignore`

**Interfaces:**
- Produces: a workflow other workflows can call (`on: workflow_call`). `SERVE_ONLY=1` makes the smoke container start the fake printer and the app and keep running instead of running `smoke.sh`.

- [ ] **Step 1: Dockerfile.** The `web` and `build` stages get `--platform=$BUILDPLATFORM`. The `build` stage takes `ARG TARGETOS TARGETARCH TARGETVARIANT` and builds with `GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v}`.
- [ ] **Step 2: Browser test** `setup, log in, upload and print`. Playwright's `testMatch` is `*.e2e.ts`, so Vitest ignores it. Base URL from `E2E_URL`, default `http://127.0.0.1:8080`.
  1. Open `/`, expect `Welcome to Printery`, create the admin with a random password. Log out, then log in again.
  2. Add the fake printer with `page.request` (`POST /api/v1/printers`, header `X-Requested-With: printery`, uri `ipp://127.0.0.1:8631/ipp/print`). Expect 201.
  3. On `#/print`, set `one.pdf` on `#files`, press the print button.
  4. On `#/jobs`, expect the job to reach `Done` within 60 s.
- [ ] **Step 3: Workflow** `test.yml`, on `push`, `pull_request` and `workflow_call`, `permissions: contents: read`. Four jobs side by side:

| Job | Runs |
|---|---|
| `go` | gofmt check, `go vet ./...`, `go test -race ./...`, builds for the three architectures |
| `web` | `npm ci`, `vitest run`, `svelte-check`, `npm run build` |
| `integration` | `docker compose -f docker-compose.test.yml run --rm test` |
| `container` | `docker compose -f docker-compose.test.yml run --rm smoke`, then the smoke image with `SERVE_ONLY=1` and the browser test. On failure, uploads the container log and Playwright's report |

  Look up each action's current major version and pin it to a commit hash with the version in a comment.
- [ ] **Step 4: Check what can be checked here.** `npx playwright test --list` shows one test; `npx vitest run` doesn't pick it up; `go run github.com/rhysd/actionlint/cmd/actionlint@latest` reports nothing; `bash -n scripts/smoke-entry.sh`; Task 1's three builds.
- [ ] **Step 5: README.** The Development section gains the browser test. Commit `ci: test every push` and `test(web): print a file in a real browser`

---

### Task 5: First push (needs the owner)

- [ ] **Step 1: Owner's yes** to merge into `main` and push it to `github.com/bytefoss/printery`. The owner creates that repository, empty and public.
- [ ] **Step 2: Before pushing**, search the whole history for secrets and private details: `.env` was never committed (`git log --all --oneline -- .env` is empty), and search for tokens, email addresses and home network addresses. Show the owner anything found, including the author name and email that every commit will make public.
- [ ] **Step 3: Push and read the runs.** This is the first real build of the Dockerfile. Expected: `go`, `web` and `container` pass; `integration` fails only in `TestSubmitToDoneAndPrinterDown`. The two Office tests pass as root. Fix anything else before going on.

---

### Task 6: A printer that is switched off

**Captured on GitHub, run 51674591982 (CUPS, job-state 5 in every row):**

| Moment | `job-printer-state-reasons` | `job-printer-state-message` |
|---|---|---|
| Printing | `cups-waiting-for-job-completed` | "Printing." |
| Printer off | `none` | "The printer may not exist or is unavailable at this time." |
| Printer back, printing | `cups-waiting-for-job-completed` | the same old message |

CUPS has no reason keyword for "printer off", and it keeps old ones such as `marker-supply-low-warning` from
earlier jobs. So the printer's own answer decides: three polls in a row without one make the job "queued", one
answer makes it "printing" again. CUPS's message is shown only with a keyword for a real problem, such as
`media-empty-error`. Out of paper was not captured; its value comes from the IPP standard.

**Files:** Modify `internal/cups/jobs.go`, `internal/jobs/poller.go`, `internal/jobs/poller_test.go`, `internal/jobs/integration_test.go`

**Interfaces:**
- Produces: `CupsJob.PrinterReasons []string`, from the job attribute `job-printer-state-reasons`.

- [ ] **Step 1: Capture the facts.** On a branch, request `job-printer-state-reasons` and log `Reasons`, `PrinterReasons` and `Message` for every poll in `TestSubmitToDoneAndPrinterDown`. Push the branch and read the log. Write the values seen into this plan. If they don't separate "unreachable" from "no paper", stop and ask: the design rules out matching the English message.
- [ ] **Step 2: Write the failing tests** with the captured value as `UNREACHABLE`:

| Test | Job from CUPS | Expected |
|---|---|---|
| `TestPollerPrinterUnreachable` | state 5, reason `UNREACHABLE` | `queued`, `Waiting for the printer. Check that it's on and connected.` |
| same test, next poll | state 5, no reason | `printing` |
| `TestPollerOutOfPaperStaysPrinting` | state 5, reason `media-empty-error`, message `Load paper` | `printing`, `Load paper` |

- [ ] **Step 3: Run** `GOARCH=amd64 go test ./internal/jobs`. Expected: FAIL.
- [ ] **Step 4: Implement** in `mapState`, for state 5 only. Extend the integration test: restart `ippeveprinter` on the same port and expect `done` within 90 s.
- [ ] **Step 5: Run** the Go tests here and the workflow on the branch. Expected: every job green.
- [ ] **Step 6: Commit** `fix(jobs): say a job is waiting when its printer is off`

---

### Task 7: Release workflow

**Files:** Create `.github/workflows/release.yml`. Modify `README.md`, `docs/superpowers/specs/2026-12-14-onlineprinter-design.md` (section 8: the image names)

- [ ] **Step 1: Workflow** on tags `v*`. Job `test` calls `test.yml`. Job `image` needs `test`, has `permissions: contents: read, packages: write`, and runs once per variant (`runtime`, `full`) side by side:
  1. Set up QEMU and buildx, log in to `ghcr.io` with `GITHUB_TOKEN` and to Docker Hub with the organisation secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`.
  2. For each of the three platforms, build and load the image, start it, and wait up to 120 s for `docker exec … printery healthcheck` to succeed. Nothing is pushed if one fails.
  3. Build all three together from the same cache and push. `docker/metadata-action` makes the tags. The `full` variant uses the suffix `-full` and adds the plain tag `full` only when the tag has no pre-release part.
- [ ] **Step 2: Check** with `actionlint`. Then list the tags `metadata-action` gives for `v0.1.0` and `v0.2.0-rc.1` with a manually started dry run that never logs in or pushes. Expected for `v0.1.0`: the six tags of the Global Constraints. For `v0.2.0-rc.1`: only `0.2.0-rc.1` and `0.2.0-rc.1-full`.
- [ ] **Step 3: README quick start** uses `image: bytefoss/printery:latest`, no `build:`, and names `:full` for Office files. Building from source moves to Development. Commit `ci: publish images on version tags` and `docs: install Printery from Docker Hub`

---

### Task 8: Release (needs the owner)

- [ ] **Step 1: Owner** creates `bytefoss` on Docker Hub, makes an access token with read and write rights, and stores it in the GitHub repository as the secret `DOCKERHUB_TOKEN`, with the variable `DOCKERHUB_USERNAME`.
- [ ] **Step 2: Owner's yes**, then tag `v0.1.0` and push the tag. Expected: six tags on both registries, three platforms each (`docker buildx imagetools inspect`, or the registries' own pages).
- [ ] **Step 3: On the Pi**, with the owner's yes and a fresh Portainer token: install `bytefoss/printery:0.1.0`, print a page on the HP, switch the printer off and on during a job, save a scan to a phone. Then remove everything of this project from the Pi.
- [ ] **Step 4: Fix what turned up**, then ask before tagging `v1.0.0`.
- [ ] **Step 5: Refresh the knowledge graph.** (Also after Task 2, once the rename has settled.)

## Not covered

- The 32-bit image is only started under emulation unless the owner has a 32-bit Pi.
- iPhone and Android differ when saving scans; only the owner's phone is checked.

# UI Refresh Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restyle every screen of the web app in a quiet shadcn-style look, light and dark, that works as well on desktop as on phones, without changing behaviour or adding dependencies.

**Architecture:** Design tokens and all shared styles live in `web/src/app.css`. One new `Icon` component holds inline Lucide SVGs. Pages keep their structure, logic and tests; markup changes are limited to classes, icons, the app shell and the Jobs list becoming one responsive table. No backend changes.

**Tech Stack:** Svelte 5, Vite 6, Vitest + jsdom, plain CSS custom properties.

**Spec:** `docs/superpowers/specs/2026-12-15-ui-refresh-design.md`

## Global Constraints

- No new npm dependencies (runtime or dev), no CSS framework, no web font. Font stack: `ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif`.
- Tokens (exact): light `--bg #ffffff`, `--fg #09090b`, `--muted #f4f4f5`, `--muted-fg #52525b`, `--border #e4e4e7`, `--primary #18181b`, `--on-primary #fafafa`; dark `--bg #09090b`, `--fg #fafafa`, `--muted #27272a`, `--muted-fg #a1a1aa`, `--border #27272a`, `--primary #fafafa`, `--on-primary #18181b`.
- Status colours (light / dark): `--ok #15803d / #4ade80` (ready, done), `--info #1d4ed8 / #93c5fd` (queued, printing), `--danger #dc2626 / #f87171` (failed, errors, destructive buttons), cancelled/offline use `--muted-fg`.
- Radius 8 px for controls, 10 px for cards and dialogs. Inputs and selects use 16 px font on all widths (no iOS zoom). Tap targets ≥ 44 px.
- Light/dark follow `prefers-color-scheme` only. Keep `:focus-visible` outlines, `prefers-reduced-motion`, native `<dialog>`.
- Desktop breakpoint stays `min-width: 768px` (as today).
- Status is never colour alone: badges always carry their text label.
- Icons are decorative: `aria-hidden="true"`, no `<title>`, so button text and accessible names are unchanged.
- Behaviour, API calls, copy of error messages and existing test intents must not change; tests may change selectors only where the markup changes (named per task).
- Printers have no live status in this milestone (that's M3): printer cards show no status badge.
- Bundle (`npm run build`): JS stays ≤ 90 kB raw (today 80 kB), CSS ≤ 15 kB raw (today 4 kB).
- Commits in Conventional Commits form, no AI attribution lines.

## Review Focus

1. Long names (a 60-character file name, printer name or host) on a 320 px wide phone: text wraps inside its card or table cell; the page never scrolls sideways. Owner: every task's CSS (`overflow-wrap: anywhere`, `min-width: 0`); checked in Task 6.
2. Dark mode readability: muted text, status dots and badge text against their backgrounds meet WCAG AA. Owner: Task 1, pinned by `tokens.test.ts`.
3. Non-admin users: no empty action columns, headers or buttons they can't use (Jobs actions column, Printers header action). Owner: Tasks 3 and 4, pinned by tests.
4. Admin "All jobs" view on desktop shows who printed each job (a User column only in that scope). Owner: Task 4, pinned by a test.
5. Keyboard only: every sidebar/tab link and the log-out button is reachable with a visible focus ring; the current section is announced (`aria-current="page"`). Owner: Task 2, pinned by a test.

---

### Task 1: Tokens, base styles and Icon

**Files:**
- Modify: `web/src/app.css`
- Create: `web/src/components/Icon.svelte`, `web/src/components/Icon.test.ts`, `web/src/tokens.test.ts`
- Modify: `README.md` (credits)

**Interfaces:**
- Produces: `<Icon name={IconName} size?={number} />` where `IconName = 'printer' | 'upload' | 'list' | 'plus' | 'pencil' | 'trash' | 'x' | 'rotate-ccw' | 'log-out' | 'file' | 'search'`; renders one `<svg aria-hidden="true" focusable="false" class="icon">` with Lucide paths (24×24 viewBox, `stroke="currentColor"`, stroke-width 2, round caps/joins), default size 16.
- Produces CSS classes used by later tasks: `.page-head` (title + description left, actions right; stacks on phones), `.desc` (muted one-liner), `.card`, `.card-grid` (1 column, 2 columns ≥ 768 px), `.icon-box` (34 px muted square holding an icon), `.badge` + state modifier classes `queued printing done failed cancelled` (outlined pill with a dot coloured per Global Constraints, label text unchanged), `button` (primary), `button.secondary` (outline), `button.ghost` (no border), `button.danger`, `button.sm` (compact, still ≥ 44 px tap area on phones), `.muted`, `.error`, `.stack` (vertical gap).

- [ ] **Step 1: Write the failing tests**

`tokens.test.ts` reads `src/app.css` as text (`fs.readFileSync`), extracts the custom properties of the light `:root` block and of the `@media (prefers-color-scheme: dark)` block, and asserts:
  - every token in Global Constraints has its exact value in each theme;
  - WCAG contrast ≥ 4.5 for `--fg`/`--bg`, `--muted-fg`/`--bg`, `--muted-fg`/`--muted`, `--on-primary`/`--primary`, `--danger`/`--bg`, and ≥ 3 for `--ok`, `--info`, `--danger` against `--bg` (dots), in both themes.
  Include a small `contrast(hexA, hexB): number` helper in the test (relative luminance per WCAG 2.x).

`Icon.test.ts`:
  - `test('renders a decorative svg')`: mount `Icon` with `name: 'printer'` → one `svg`, `aria-hidden="true"`, `focusable="false"`, width and height `16`, at least one `path`/`rect`, `textContent === ''`.
  - `test('size prop')`: `size: 20` → width and height `20`.

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/tokens.test.ts src/components/Icon.test.ts` — Expected: FAIL (tokens missing, Icon not found).

- [ ] **Step 3: Implement**

Rewrite `app.css` with the tokens and classes above (keep existing class names that pages use today — `.card`, `.center`, `.rows`, `.grow`, `.actions`, `.check`, `.seg`, `.shell`, `.topbar`, `.tabs`, `.who`, `.spacer` — restyled; Task 2 may replace shell classes). Copy the 11 Lucide icon bodies (from lucide.dev, ISC) into `Icon.svelte` as a `Record<IconName, string>` of inner SVG markup rendered with `{@html}`. Add to README a "Credits" line: icons from Lucide (ISC licence) with the link `https://lucide.dev/license`.

- [ ] **Step 4: Run all web tests**

Run: `cd web && npm test` — Expected: all pass (existing 47 + new).

- [ ] **Step 5: Commit** — `feat(web): shadcn-style tokens, base styles and icons`

### Task 2: App shell (sidebar on desktop, tab bar on phones)

**Files:**
- Modify: `web/src/App.svelte`, `web/src/app.css`
- Create: `web/src/App.test.ts`

**Interfaces:**
- Consumes: `Icon` (Task 1).
- Layout: phones — a top bar (printer icon + "OnlinePrinter", then a ghost icon button "Log out" with `aria-label="Log out"`), content, bottom tab bar with icon above label (`upload` Print, `list` Jobs, `printer` Printers). Desktop ≥ 768 px — no top bar; 240 px left sidebar on `--muted` (dark: one step darker than `--bg`) with brand at top, the three links with icons, and at the bottom the username, role ("Admin" / "User") and the Log out button; content column max 64 rem, padded 24–32 px. Active link: phones `--fg` text; desktop `--bg` (dark: `--muted`) background pill. Use one `<nav aria-label="Main">` and one Log out control per width (hide the other with CSS `display:none` so it leaves the accessibility tree).
- Loading and boot-error screens centred with the brand mark.

- [ ] **Step 1: Write the failing test** `App.test.ts` (stub `fetch`: `/setup/status` → `{needed:false}`, `/me` → `{user:{id:1,username:'rahul',role:'admin'}}`; stub `EventSource` like `Jobs.test.ts`; set `location.hash = '#/printers'`):
  - `test('nav marks the current section')`: links named Print, Jobs, Printers exist inside `nav[aria-label=Main]`; the Printers link has `aria-current="page"`, the others don't.
  - `test('log out is reachable by name')`: a `button` whose accessible name (text or `aria-label`) is "Log out" exists.
  - `test('shows who is signed in')`: body text contains `rahul`.

- [ ] **Step 2: Run** `cd web && npx vitest run src/App.test.ts` — Expected: FAIL on the first assertion that the old shell can't meet (or PASS for parts already true; the test must exist before the rewrite).

- [ ] **Step 3: Implement** the shell in `App.svelte` and its CSS.

- [ ] **Step 4: Run** `cd web && npm test` — Expected: all pass.

- [ ] **Step 5: Commit** — `feat(web): sidebar and tab bar app shell`

### Task 3: Printers page and printer dialogs

**Files:**
- Modify: `web/src/pages/Printers.svelte`, `web/src/components/AddPrinterDialog.svelte`, `web/src/app.css`
- Test: `web/src/pages/Printers.test.ts`, `web/src/components/AddPrinterDialog.test.ts`

**Interfaces:**
- Consumes: `Icon`, `.page-head`, `.card`, `.card-grid`, `.icon-box`, button classes (Task 1).
- Layout: `.page-head` with `<h1>Printers</h1>` and desc "Printers on your network that you can print to.". "Your printers" and "Found on your network" render as `.card-grid` lists (keep `<ul>/<li>`), each card: icon box with `printer`, name (`strong`), muted make/model · host, actions on the right (`button.secondary.sm` with `pencil` "Rename", `trash` "Remove"; found printers: primary `button.sm` with `plus` "Add"). "Scan again" is a secondary button with `search` icon. "Add by IP address" sits in a `.card` (admin only, as today). Dialogs: title, body, `.actions` right-aligned; destructive confirm uses `button.danger`.

- [ ] **Step 1: Add the failing test** to `Printers.test.ts`: `test('printer cards show model and host')` — a listed printer `{name:'Office', host:'192.168.1.5', capabilities:{make_model:'HP Ink Tank 410'}}` renders inside `li.card` with text `Office` and `HP Ink Tank 410 · 192.168.1.5`. Existing tests stay as they are (buttons are still found by their text: icons add no text).
- [ ] **Step 2: Run** `cd web && npx vitest run src/pages/Printers.test.ts` — Expected: the new test FAILs (no `li.card`).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd web && npm test` — Expected: all pass, including the existing non-admin test that finds no inputs.
- [ ] **Step 5: Commit** — `feat(web): restyle printers page and dialogs`

### Task 4: Jobs page as one responsive table

**Files:**
- Modify: `web/src/pages/Jobs.svelte`, `web/src/app.css`
- Test: `web/src/pages/Jobs.test.ts`

**Interfaces:**
- Consumes: `Icon`, `.page-head`, `.badge`, button classes (Task 1).
- Markup: `.page-head` (`<h1>Jobs</h1>`, desc "Your print jobs, newest first." — admins in All scope: "Everyone's print jobs, newest first."; the Mine/All segmented control sits in the head's action slot). The list becomes `<table class="jobs">` with `<thead>` columns File, Printer, (User — only when `scope === 'all'`), Status, When, and an actions column with a visually hidden header "Actions" present only when at least one row has an action. Each row keeps today's content: file name, reason line under it (error-coloured when failed), printer name or "Removed printer", badge, `<time>`, Cancel (`x` icon) / Reprint (`rotate-ccw` icon) as `button.secondary.sm`, or muted "file deleted".
- Phones (< 768 px): pure CSS turns rows into cards — `thead` visually hidden, `tr` as a bordered card, cells stacked, printer · when on one muted line, badge and actions on the last line. No duplicate DOM.

- [ ] **Step 1: Update and add tests** in `Jobs.test.ts`:
  - change the row-count assertion `querySelectorAll('li')` to `querySelectorAll('tbody tr')`;
  - `test('table headers')`: non-admin → `th` texts are `File, Printer, Status, When, Actions` (Actions only because the queued job has Cancel);
  - `test('all scope adds a user column')`: admin, click "All" → a `th` "User" exists and the row shows the job's `username`;
  - `test('no actions column without actions')`: one job `{state:'done', file_available:false}` → no `th` "Actions".
- [ ] **Step 2: Run** `cd web && npx vitest run src/pages/Jobs.test.ts` — Expected: FAIL (no table).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd web && npm test` — Expected: all pass (badge tests still find `.badge.done` with text `Done`).
- [ ] **Step 5: Commit** — `feat(web): jobs as a responsive table`

### Task 5: Print, print options, setup and login

**Files:**
- Modify: `web/src/pages/Print.svelte`, `web/src/components/PrintOptions.svelte`, `web/src/pages/Setup.svelte`, `web/src/pages/Login.svelte`, `web/src/app.css`
- Test: `web/src/pages/Print.test.ts`, `web/src/components/PrintOptions.test.ts`

**Interfaces:**
- Consumes: `Icon`, `.page-head`, `.card`, button classes (Task 1).
- Print: `.page-head` (`<h1>Print</h1>`, desc "Upload documents and choose how to print them."). File picker shown as a dashed drop-area `label` (icon `upload`, "Choose files", muted "PDF, JPEG, PNG or text") wrapping the existing `input#files` visually hidden but focusable (focus ring on the area). Each chosen file is a row with `file` icon, name, pages or progress, and a ghost `x` button keeping `aria-label="Remove {name}"`. Printer select and options in one `.card`; on desktop the options lay out in two columns (`grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr))`). The `button.print` is full width on phones, right-aligned on desktop.
- Setup and Login: centred `.card` (max 24 rem) with the brand (printer icon + "OnlinePrinter") above the title; inputs full width; primary button full width.

- [ ] **Step 1: Add the failing test** to `Print.test.ts`: `test('file picker is labelled and focusable')` — `input#files` exists, is not `disabled`, has no `tabindex="-1"`, and its `label[for=files]` text contains "Choose files".
- [ ] **Step 2: Run** `cd web && npx vitest run src/pages/Print.test.ts` — Expected: FAIL (label says "Files").
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd web && npm test` — Expected: all pass.
- [ ] **Step 5: Commit** — `feat(web): restyle print, setup and login`

### Task 6: Build size and visual check

**Files:** none (fixes found here go into the owning file with a `fix(web):` commit).

- [ ] **Step 1: Build** `cd web && npm run build` — Expected: JS ≤ 90 kB, CSS ≤ 15 kB (raw sizes Vite prints).
- [ ] **Step 2: Type check** `cd web && npx svelte-check` — Expected: 0 errors.
- [ ] **Step 3: Visual check** in a running instance (controller: deploy to a test host or run the binary with a stub; record "NOT RUN" with the reason if none is available): at 320 px, 390 px and 1280 px wide, light and dark — Review Focus items 1, 3 and 5 by eye and keyboard (Tab through shell, pages and dialogs). Note results in the ledger.
- [ ] **Step 4: Full checks** `GOARCH=amd64 go test ./...` and `cd web && npm test` — Expected: all pass.

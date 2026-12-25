# Print Preview Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show the sheets that will come out of the printer, updated as the print options change.

**Architecture:** A pure TypeScript function turns page sizes and options into placed pages per sheet side. A Svelte card draws them with pdf.js canvases in CSS boxes. The same cases are checked against the real CUPS filter in Go, so preview and paper can't drift apart. One printing bug is fixed first.

**Tech Stack:** Go 1.26, pdfcpu, CUPS filters 1.28.17 (Debian 13), Svelte 5, pdf.js, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-25-print-preview-design.md`

## Global Constraints

- No new dependencies in Go or npm.
- Works without the `full` image; Office files are PDFs by the time they are previewed.
- Copy is used word for word from spec section 4.
- Local Go commands on this PC need `GOARCH=amd64`. Integration tests run only on GitHub Actions: pushing the branch needs the owner's yes.
- Conventional Commits, no Claude attribution lines. Branch `feat/print-preview`, never `main`.

## Review Focus

- Changing options quickly while a page is still drawing: the last choice is what ends up on screen. (Task 4)
- A long PDF (500 pages): only the sheet on screen is drawn. (Task 4)
- The sheet on screen no longer exists after an option change: go to the last sheet, not an empty one. (Task 4)
- A file is removed while it is previewed: the preview moves to another file or goes away. (Task 5)
- A range typed halfway (`3-`): the last good preview stays and printing is still guarded by the existing check. (Task 5)

---

### Task 1: Print the chosen pages, not the chosen sheets

**Files:**
- Create: `internal/files/trim.go`, `internal/files/trim_test.go`
- Modify: `internal/files/files.go` (share the pdfcpu limits), `internal/jobs/service.go` (`Submit`), `internal/jobs/options.go` (doc comment only)
- Test: `internal/jobs/service_test.go`, `internal/jobs/integration_test.go`

**Interfaces:**
- Produces: `func pdfConf(maxBytes int64) *model.Configuration` (taken out of `pdfPages`); `func (s *Store) Trim(ctx context.Context, f File, ranges string) (path string, err error)`, a temp PDF beside the uploads that the caller removes.

- [ ] **Step 1: Failing test** `TestTrimKeepsOnlyTheChosenPages`: `Trim` of `testdata/three.pdf` with `" 2 - 3 "` gives a file whose `pdfPages` is 2; with `"1,3"` also 2; `truncated.pdf` gives `ErrCorrupt` and leaves no temp file.
- [ ] **Step 2: Run** `GOARCH=amd64 go test ./internal/files/ -run TestTrim`. Expected: build fails, `Trim` undefined.
- [ ] **Step 3: Implement** `Trim` with pdfcpu's `api.Trim`, spaces removed from the range, inside `s.bounded`, with the same panic guard as `count`.
- [ ] **Step 4: Run it again.** Expected: PASS.
- [ ] **Step 5: Failing test** `TestSubmitRangeWithSeveralPagesPerSheet` in `service_test.go`, using its fake CUPS: for `{PageRanges: "2-3", NumberUp: 2}` on a 3-page PDF, the printed path is not `f.PrintPath`, the args hold `number-up=2` and no `page-ranges`, the temp file is gone after `Submit`, the charge is 1 and the stored options still say `2-3`. For `NumberUp: 0`, and for a PNG, path and args are as today. When `Trim` fails, the job is `failed` with a reason and nothing reaches `Print`.
- [ ] **Step 6: Implement** in `Submit`: when `o.NumberUp > 1 && strings.TrimSpace(o.PageRanges) != "" && f.Kind` is not JPEG or PNG, print the trimmed copy with `LpArgs` of a copy of `o` without `PageRanges`. `lp` copies the file while it runs, so remove the temp file right after `Print` returns.
- [ ] **Step 7: Run** `GOARCH=amd64 go test ./internal/...` and `go vet ./...`. Expected: PASS.
- [ ] **Step 8: Commit** `fix(jobs): print the chosen pages when several share a sheet`.

### Task 2: Measure the real filter

**Files:**
- Create: `internal/jobs/testdata/sheets.json`, `internal/jobs/sheets_integration_test.go`
- Modify: `docker/Dockerfile` (`poppler-utils` in the `test` stage only)

**Interfaces:**
- Produces: `sheets.json`, an array of `{ "name", "kind": "pdf"|"png", "pages": [[w,h]…] in points, "options": Options JSON, "sides": [{ "landscape": bool, "words": [[text, x, y]…] }] }`. Page *n* carries the word `A<n>` centred at 25 %, 25 % and `B<n>` at 75 %, 75 % of the page, from the top left. `x`, `y` are fractions of the upright side. A word cut off is left out. PNG cases have no words, only `landscape`.

- [ ] **Step 1: Write `sheets.json`** from the rules in spec section 5, on A4 unless said: A4 page; landscape A4 page; landscape A4 page with orientation 3; A4 page with orientation 4; A5 page; A5 page with fit; A3 page; A4 page on `na_letter_8.5x11in`; five A4 pages 2-up; the same with orientation 4; five A4 pages 4-up; two landscape A4 pages 2-up; six A4 pages 6-up; an A4 and a landscape A4 page 1-up; a wide PNG; a wide PNG with orientation 3.
- [ ] **Step 2: Write `TestSheetsMatchTheFilter`** (build tag `integration`): make each PDF in code; start cupsd and `ippeveprinter` the way `internal/cups/integration_test.go` does; run `cupsfilter -p <the queue's PPD> -i <type> -m application/vnd.cups-pdf` with the `-o` pairs from `LpArgs`; read the result with `pdftotext -bbox` (page size and word boxes). Every side must match within 0.06, allowing the whole side to be turned by a quarter, half or three quarters. Print what was measured for every case, passing or not.
- [ ] **Step 3: Prove the bug of Task 1**: `TestRangeCountsSheetsInTheFilter` runs eight pages with `number-up=2` and `page-ranges=3-4` straight through the filter and expects pages 5 to 8. If it finds pages 3 and 4, Task 1 isn't needed: stop and tell the owner.
- [ ] **Step 4: Commit** `test(jobs): check the sheet rules against the real print filter`, then **ask the owner** before pushing the branch.
- [ ] **Step 5: Read the GitHub run.** Expected: PASS. Where a case differs, correct `sheets.json` to what was measured, correct the rule in spec section 5, commit, and run again until green. Never loosen the 0.06.

### Task 3: The layout function

**Files:**
- Create: `web/src/lib/sheets.ts`, `web/src/lib/sheets.test.ts`
- Modify: `web/src/lib/ranges.ts`

**Interfaces:**
- Consumes: `sheets.json` (Task 2), `Options` and `Capabilities` from `web/src/lib/jobsStream.ts`.
- Produces:

```ts
export type Size = { w: number; h: number } // points
export type Placed = { page: number; x: number; y: number; w: number; h: number; turned: boolean } // fractions of the side; the box after turning
export type Side = { landscape: boolean; w: number; h: number; pages: Placed[] }
export function paperSize(media?: string): Size | null
export function isGray(colorMode?: string): boolean
export function isTooBig(page: Size, paper: Size | null): boolean // spec 5, rule 2: over 2 % bigger both ways round
export function sideCount(pages: number, image: boolean, o: Options): number
export function layoutSide(n: number, chosen: number[], sizes: Map<number, Size>, tooBig: boolean, paper: Size | null, image: boolean, o: Options): Side
export function sheetText(pages: number, sides: number, o: Options): string // "5 pages on 3 sheets, 2 copies: 6 sheets"
// ranges.ts
export function selectedPages(s: string, pages: number): number[] // ascending, distinct; only for a valid s
```

- [ ] **Step 1: Failing tests:** every case of `sheets.json` (imported from `../../../internal/jobs/testdata/sheets.json`) through `layoutSide`, computing where `A` and `B` land, within 0.005 (the file holds the rule's own numbers; 0.06 is only for the printer's margins), allowing a whole-side quarter turn only for "2 per sheet, landscape chosen" if needed. `paperSize('iso_a4_210x297mm')` is 595.3 × 841.9 and `'na_letter_8.5x11in'` is 612 × 792, both ± 0.1; `'custom'` and `undefined` give `null`. `selectedPages('5,1-3,2', 9)` is `[1,2,3,5]` and `('', 3)` is `[1,2,3]`. `isGray` is true for `monochrome`, `auto-monochrome`, `process-monochrome`, `bi-level`, `process-bi-level`, false for `color`, `auto`, `undefined`. `sheetText(5, 3, {})` is `5 pages on 3 sheets`; `sheetText(5, 3, {sides:'two-sided-long-edge', copies: 2})` is `5 pages on 2 sheets, 2 copies: 4 sheets`; `sheetText(1, 1, {})` is `1 page on 1 sheet`.
- [ ] **Step 2: Run** `npx vitest run src/lib/sheets.test.ts` in `web`. Expected: FAIL, module not found.
- [ ] **Step 3: Implement** by spec section 5. `tooBig` is worked out by the caller from all chosen pages with `isTooBig`.
- [ ] **Step 4: Run it again.** Expected: PASS. **Step 5: Commit** `feat(web): work out how pages land on sheets`.

### Task 4: The preview card

**Files:**
- Create: `web/src/components/SheetPreview.svelte`, `web/src/components/SheetPreview.test.ts`
- Modify: `web/src/lib/pdf.ts`, `web/src/app.css`

**Interfaces:**
- Consumes: Task 3.
- Produces: `SheetPreview` with props `{ files: Uploaded[]; options: Options; capabilities: Capabilities | null }`; `PdfDoc.size(page: number): Promise<Size>`, after the page's own rotation.

- [ ] **Step 1: Failing tests**, with `loadPdf` mocked as in `PreviewDialog.test.ts` (`size` gives A4): caption `Sheet 1 of 3` and count for five pages 2-up; `, front` and `, back` when two-sided; Next draws only the pages of side 2 (`render` calls checked, for a 500-page file too); an option change that leaves fewer sides shows the last one; changing options during a slow `render` never renders twice into one canvas and ends on the last choice; monochrome puts class `gray` on the sheet; a PNG uses `<img>` and never `loadPdf`; an 11 MB file shows **Show preview** and loads only after a click; a failing load shows the error text; two files show the **File** list and switching destroys the first document; unmount destroys it; the orientation note shows for an A4 PDF with orientation 4, not without it.
- [ ] **Step 2: Run** `npx vitest run src/components/SheetPreview.test.ts`. Expected: FAIL, component not found.
- [ ] **Step 3: Implement.** The side is a white box with `aspect-ratio` and `overflow: hidden`; each page is a canvas placed in percent, turned with a CSS transform. Sizes are read once per document; for more than 50 chosen pages only the first 50 decide `isTooBig`, with a `shortcut:` comment. Draw one page at a time and drop the rest when the choice changes. `.gray` is `filter: grayscale(1)`. Give the sheet an `aria-label` equal to its caption.
- [ ] **Step 4: Run it again,** then `npx svelte-check`. Expected: PASS, 0 errors. **Step 5: Commit** `feat(web): add a sheet preview card`.

### Task 5: On the Print page

**Files:**
- Modify: `web/src/pages/Print.svelte`, `web/src/pages/Print.test.ts`, `web/src/app.css`, `web/src/layout.test.ts`, `web/e2e/print.e2e.ts`, `docs/guide.md`, `README.md`, `docs/images/phone-print.png`
- Delete: `web/src/components/PreviewDialog.svelte` and its test

**Interfaces:**
- Consumes: `SheetPreview`.

- [ ] **Step 1: Failing tests** in `Print.test.ts`, replacing the "Preview button" one: no preview before an upload; after `good.pdf` it shows `Sheet 1 of 3`; range `2` makes it `Sheet 1 of 1`; range `3-` keeps `Sheet 1 of 1`; removing the only file removes the card. In `layout.test.ts`: two columns only inside `min-width: 1024px`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement:** drop the eye button and dialog, show the card with the ready files, pass the last options whose range was valid. In the e2e test, check the preview caption after uploading and after setting 2 per sheet if the fake printer offers it.
- [ ] **Step 4: Run** the whole web suite, `npx svelte-check` and `npm run build`. Expected: PASS.
- [ ] **Step 5: Look at it** in a browser at 1300 px and 375 px, light and dark, with a PDF and a photo: change each option once and compare with spec section 4.
- [ ] **Step 6: Docs:** a "Preview" paragraph in the guide, the feature in the README's list, a new phone screenshot with made-up data.
- [ ] **Step 7: Commit** `feat(web): show the printed sheets on the Print page`.

### Task 6: Finish

- [ ] **Step 1:** With the owner's yes, push the branch. Expected: all GitHub checks green, including the browser test.
- [ ] **Step 2:** Refresh the knowledge graph.
- [ ] **Step 3: Owner's test on paper** (Pi and HP, with the owner's yes): 2 per sheet with a page range, a photo, and an A5 page with and without fit. The paper matches the preview apart from small margins.

# Print preview that follows the print options

Approved in chat on 2026-12-25: drawn in the browser, always visible, follows every option that changes the paper.

## 1. Intent

Today the eye icon on the Print page shows the uploaded file. It ignores the options, so people find out what
2 pages per sheet or a page range does after the paper is used. The preview should show the sheets that will come out.

## 2. Goals and non-goals

Goals:
- Page range, paper size, orientation, pages per sheet, black and white, fit to page, two-sided and copies all count.
- Works in both images. The normal one previews PDF, JPEG, PNG and text; the `full` one also Office files, which are
  already PDFs by then.
- The paper matches the preview. Where they differ today, printing is fixed, not the preview bent.

Non-goals: ink colours, print quality, collating, the printer's own unprintable margins, a preview for AirPrint jobs,
zoom, the camera's rotation mark in photos when an orientation is chosen by hand.

## 3. Approaches

| Way | Trade-off |
|---|---|
| **In the browser, with pdf.js (chosen)** | Instant, costs the Pi nothing, reuses what is there. Close, not exact |
| The server makes the real print file | Closest, but slow on a Pi at every change, and the printer can still alter it |

## 4. What people see

- A **Preview** card appears once a file is uploaded: beside the options from 1024 px wide, above the Print button below
  that. The eye icon and its dialog go away.
- It shows one side of a sheet at its true shape, upright, with **Previous** and **Next**.
- Caption: `Sheet 1 of 3`, or `Sheet 1 of 3, front` / `, back` when a two-sided option is chosen. The printer's default
  for sides isn't known, so no choice means no front or back.
- Count: `5 pages on 3 sheets`; with copies `5 pages on 3 sheets, 2 copies: 6 sheets`. The same rule as the quota.
- With several files, a **File** list above the sheet chooses one.
- Always: `The printer may shift or scale pages slightly.`
- A page bigger than the paper is shown shrunk to fit, because that is what prints.
- If orientation is chosen but changes nothing for this file: `Pages are turned to fit the paper, so this file prints the same way.`
- Files over 10 MB aren't loaded by themselves (phones, tunnels): a **Show preview** button loads them.
- Unknown or unreadable: `Couldn't show a preview. You can still print.` A bad page range keeps the last good preview.

## 5. Rules for the sheets

Read from cups-filters 1.28.17, the version in Debian 13 (`pdftopdf`, `imagetopdf`), and measured against the real filter
on 2026-12-25 (`internal/jobs/testdata/sheets.json`, 19 cases). The printer's margins are left out: they moved things by
at most 0.016 of a side.

PDF, text, Office:
1. One page per sheet: the sheet is turned to suit each page, whatever orientation is chosen.
2. Size: with "Fit to page" a page grows or shrinks to the paper, keeping its shape, centred. Without it, pages keep their
   real size, centred, unless any page sent to the filter is over 2 % bigger than the paper both ways round; then all are
   fitted. With one page per sheet the whole file is sent, so a big page outside the range counts too; with several per
   sheet only the chosen pages are sent (section 6).
3. Several per sheet: columns × rows are 2: 2×1, 3: 3×1, 4: 2×2, 6: 3×2, 8: 4×2, 9: 3×3, 10: 5×2, 12: 3×4, 15: 5×3,
   16: 4×4. The sheet lies on its side for 2, 3, 6, 8, 10 and 15. Choosing a landscape orientation swaps columns and
   rows and turns the sheet the other way. Fitted pages fill their cell, keeping their shape, centred. Pages at real size
   are first put on a whole sheet, and that sheet is shrunk into the cell: so small pages stay small. Order is left to right, then down. A
   page whose shape doesn't match the chosen orientation (portrait if none) is turned a quarter clockwise.

Photos: always alone on a sheet, fitted to the paper; the sheet is turned to suit the photo unless an orientation is chosen.
A printer that accepts JPEG or PNG itself lays the photo out on its own, so there the preview is a close guess.

Black and white: every colour mode named monochrome or bi-level is shown in grey.

Paper: `media`, else the printer's `media_default`. A size that can't be read from the name takes the page's own shape.

## 6. The fix to printing

Measured: `pdftopdf` applies `page-ranges` after putting pages on sheets. So pages 3-4 with 2 per sheet print sheets 3 and 4, which
are pages 5 to 8. Printery's page check and quota already assume pages of the document, which is also what people mean.

So when more than one page per sheet and a range are both chosen, and the file isn't a photo, the server cuts the chosen
pages out first (pdfcpu, already used to count pages) and prints that copy without `page-ranges`. The stored job keeps the
range, so a reprint does the same. If cutting fails, the job fails with a reason; it never prints the wrong pages.

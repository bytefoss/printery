// How pages land on sheets: spec 2026-12-25-print-preview section 5, checked against the print filter
// by the cases in internal/jobs/testdata/sheets.json. The printer's margins are left out.
import type { Options } from './jobsStream'
import { plural } from './ranges'

export type Size = { w: number; h: number } // points
export type Placed = { page: number; x: number; y: number; w: number; h: number; turned: boolean } // fractions of the side; the box after turning
export type Side = { landscape: boolean; w: number; h: number; pages: Placed[] }

// columns × rows for each number of pages per sheet, and which of those sheets lie on their side
const grids: Record<number, [number, number]> = {
  2: [2, 1], 3: [3, 1], 4: [2, 2], 6: [3, 2], 8: [4, 2], 9: [3, 3], 10: [5, 2], 12: [3, 4], 15: [5, 3], 16: [4, 4],
}
const sideways = [2, 3, 6, 8, 10, 15]

// iso_a4_210x297mm -> 595 × 842 points
export function paperSize(media?: string): Size | null {
  const m = /_([\d.]+)x([\d.]+)(in|mm)$/.exec(media ?? '')
  if (!m) return null
  const unit = m[3] === 'in' ? 72 : 72 / 25.4
  return { w: Number(m[1]) * unit, h: Number(m[2]) * unit }
}

export const isGray = (colorMode?: string) => /monochrome|bi-level/.test(colorMode ?? '')

// over 2 % bigger than the paper whichever way round it goes
export function isTooBig(page: Size, paper: Size | null): boolean {
  if (!paper) return false
  const over = (w: number, h: number) => page.w > w * 1.02 || page.h > h * 1.02
  return over(paper.w, paper.h) && over(paper.h, paper.w)
}

const perSheet = (image: boolean, o: Options) => (!image && grids[o.number_up ?? 1] ? o.number_up! : 1)

export const sideCount = (pages: number, image: boolean, o: Options) => Math.ceil(pages / perSheet(image, o))

// The pages the filter gets, which decide "too big": the whole file at one per sheet, else only the chosen ones.
export const sentPages = (pages: number, chosen: number[], image: boolean, o: Options) =>
  perSheet(image, o) === 1 ? Array.from({ length: pages }, (_, i) => i + 1) : chosen

const orient = (s: Size, landscape: boolean): Size =>
  s.w > s.h === landscape ? { w: s.w, h: s.h } : { w: s.h, h: s.w }

// a page on a whole sheet of its own, centred; in points from the sheet's top left
function onSheet(page: Size, sheet: Size, fit: boolean) {
  const k = fit ? Math.min(sheet.w / page.w, sheet.h / page.h) : 1
  const w = page.w * k
  const h = page.h * k
  return { x: (sheet.w - w) / 2, y: (sheet.h - h) / 2, w, h }
}

export function layoutSide(
  n: number, chosen: number[], sizes: Map<number, Size>, tooBig: boolean, paper: Size | null, image: boolean, o: Options,
): Side {
  const up = perSheet(image, o)
  const onSide = chosen.slice(n * up, (n + 1) * up)
  const media = paper ?? sizes.get(onSide[0])!
  const fit = image || tooBig || !!o.fit_to_page
  const chosenLandscape = o.orientation === 4 || o.orientation === 5

  if (up === 1) {
    const page = sizes.get(onSide[0])!
    // only a photo lets a chosen orientation turn the sheet
    const sheet = orient(media, image && o.orientation ? chosenLandscape : page.w > page.h)
    const b = onSheet(page, sheet, fit)
    const placed = { page: onSide[0], x: b.x / sheet.w, y: b.y / sheet.h, w: b.w / sheet.w, h: b.h / sheet.h, turned: false }
    return { landscape: sheet.w > sheet.h, ...sheet, pages: [placed] }
  }

  let [cols, rows] = grids[up]
  if (chosenLandscape) [cols, rows] = [rows, cols]
  const sheet = orient(media, sideways.includes(up) !== chosenLandscape)
  const cell = { w: sheet.w / cols, h: sheet.h / rows }
  const pages = onSide.map((num, i) => {
    const page = sizes.get(num)!
    // the filter fits a page straight into its cell; only a real-size page goes on a whole sheet first
    const own = fit ? page : orient(media, page.w > page.h)
    let b = onSheet(page, own, fit)
    const turned = own.w > own.h !== chosenLandscape
    if (turned) b = { x: own.h - b.y - b.h, y: b.x, w: b.h, h: b.w }
    const v = turned ? { w: own.h, h: own.w } : own
    const k = Math.min(cell.w / v.w, cell.h / v.h)
    const left = (i % cols) * cell.w + (cell.w - v.w * k) / 2
    const top = Math.floor(i / cols) * cell.h + (cell.h - v.h * k) / 2
    return {
      page: num,
      x: (left + b.x * k) / sheet.w,
      y: (top + b.y * k) / sheet.h,
      w: (b.w * k) / sheet.w,
      h: (b.h * k) / sheet.h,
      turned,
    }
  })
  return { landscape: sheet.w > sheet.h, ...sheet, pages }
}

// "5 pages on 3 sheets, 2 copies: 6 sheets"; sheets are counted like jobs.Charge
export function sheetText(pages: number, sides: number, o: Options): string {
  const sheets = o.sides?.startsWith('two-sided') ? Math.ceil(sides / 2) : sides
  const copies = Math.max(o.copies ?? 1, 1)
  const text = `${plural(pages, 'page')} on ${plural(sheets, 'sheet')}`
  return copies > 1 ? `${text}, ${copies} copies: ${plural(sheets * copies, 'sheet')}` : text
}

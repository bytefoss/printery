import { expect, test } from 'vitest'
// the cases are shared with the Go test
import cases from '../../../internal/jobs/testdata/sheets.json'
import type { Options } from './jobsStream'
import { selectedPages } from './ranges'
import { isGray, isTooBig, layoutSide, paperSize, sentPages, sheetText, sideCount } from './sheets'

type Case = {
  name: string
  kind: string
  pages: [number, number][]
  options: Options
  sides: { landscape: boolean; words?: [string, number, number][] }[]
}

test.each(cases as unknown as Case[])('$name', (c) => {
  const o = c.options
  const image = c.kind === 'png'
  const sizes = new Map(c.pages.map(([w, h], i) => [i + 1, { w, h }]))
  const paper = paperSize(o.media)
  const chosen = selectedPages(o.page_ranges ?? '', c.pages.length)
  const tooBig = sentPages(c.pages.length, chosen, image, o).some((p) => isTooBig(sizes.get(p)!, paper))
  expect(sideCount(chosen.length, image, o)).toBe(c.sides.length)

  c.sides.forEach((want, n) => {
    const side = layoutSide(n, chosen, sizes, tooBig, paper, image, o)
    expect(side.landscape).toBe(want.landscape)
    if (!want.words) return
    const got = new Map<string, [number, number]>()
    for (const p of side.pages) {
      for (const [word, at] of [['A', 0.25], ['B', 0.75]] as const) {
        const [u, v] = p.turned ? [1 - at, at] : [at, at]
        const x = p.x + u * p.w
        const y = p.y + v * p.h
        if (x >= 0 && x <= 1 && y >= 0 && y <= 1) got.set(word + p.page, [x, y])
      }
    }
    expect([...got.keys()].sort()).toEqual(want.words.map((w) => w[0]).sort())
    for (const [word, x, y] of want.words) {
      const [gx, gy] = got.get(word)!
      expect(Math.abs(gx - x), `${word} x=${gx}, want ${x}`).toBeLessThanOrEqual(0.005)
      expect(Math.abs(gy - y), `${word} y=${gy}, want ${y}`).toBeLessThanOrEqual(0.005)
    }
  })
})

test('paper size comes from the media name', () => {
  const a4 = paperSize('iso_a4_210x297mm')!
  expect(a4.w).toBeCloseTo(595.3, 1)
  expect(a4.h).toBeCloseTo(841.9, 1)
  expect(paperSize('na_letter_8.5x11in')).toEqual({ w: 612, h: 792 })
  expect(paperSize('custom')).toBeNull()
  expect(paperSize(undefined)).toBeNull()
})

test('unknown paper takes the shape of the first page on the side', () => {
  const sizes = new Map([[1, { w: 300, h: 200 }]])
  expect(layoutSide(0, [1], sizes, false, null, false, {})).toEqual({
    landscape: true, w: 300, h: 200, pages: [{ page: 1, x: 0, y: 0, w: 1, h: 1, turned: false }],
  })
})

test('too big means it fits neither way round', () => {
  const paper = { w: 100, h: 200 }
  expect(isTooBig({ w: 102, h: 204 }, paper)).toBe(false)
  expect(isTooBig({ w: 200, h: 100 }, paper)).toBe(false)
  expect(isTooBig({ w: 103, h: 200 }, paper)).toBe(true)
  expect(isTooBig({ w: 900, h: 900 }, null)).toBe(false)
})

test('photos and unknown counts per sheet get one side each', () => {
  expect(sideCount(1, true, { number_up: 4 })).toBe(1)
  expect(sideCount(5, false, { number_up: 5 })).toBe(5)
})

test('one per sheet sends the whole file to the filter, several only the chosen pages', () => {
  expect(sentPages(3, [2], false, {})).toEqual([1, 2, 3])
  expect(sentPages(3, [2], false, { number_up: 2 })).toEqual([2])
})

const a4 = { w: 595.276, h: 841.89 }
const full = (up: number, orientation?: number) => {
  const chosen = Array.from({ length: up }, (_, i) => i + 1)
  const sizes = new Map(chosen.map((p) => [p, a4]))
  return layoutSide(0, chosen, sizes, false, a4, false, { number_up: up, orientation })
}

// pages per sheet, whether the sheet lies on its side, columns, rows: the grids sheets.json doesn't cover
test.each([
  [3, true, 3, 1], [8, true, 4, 2], [9, false, 3, 3], [10, true, 5, 2],
  [12, false, 3, 4], [15, true, 5, 3], [16, false, 4, 4],
])('%i per sheet', (up, sideways, cols, rows) => {
  for (const [orientation, landscape, c, r] of [[undefined, sideways, cols, rows], [4, !sideways, rows, cols]] as const) {
    const side = full(up, orientation)
    expect(side.landscape).toBe(landscape)
    const last = side.pages[up - 1]
    expect(last.x + last.w / 2).toBeCloseTo((c - 0.5) / c, 5)
    expect(last.y + last.h / 2).toBeCloseTo((r - 0.5) / r, 5)
  }
  expect(full(up, 5)).toEqual(full(up, 4))
  expect(full(up, 6)).toEqual(full(up, 3))
})

test('chosen pages are distinct and in order', () => {
  expect(selectedPages('5,1-3,2', 9)).toEqual([1, 2, 3, 5])
  expect(selectedPages('', 3)).toEqual([1, 2, 3])
})

test('grey modes', () => {
  for (const m of ['monochrome', 'auto-monochrome', 'process-monochrome', 'bi-level', 'process-bi-level']) {
    expect(isGray(m), m).toBe(true)
  }
  for (const m of ['color', 'auto', undefined]) expect(isGray(m), String(m)).toBe(false)
})

test('sheet count in words', () => {
  expect(sheetText(5, 3, {})).toBe('5 pages on 3 sheets')
  expect(sheetText(5, 3, { sides: 'two-sided-long-edge', copies: 2 })).toBe('5 pages on 2 sheets, 2 copies: 4 sheets')
  expect(sheetText(1, 1, {})).toBe('1 page on 1 sheet')
})

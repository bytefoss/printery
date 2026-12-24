import { beforeEach, expect, test } from 'vitest'
import { loadOpts, saveOpts } from './printPrefs'

const caps = {
  sides: ['one-sided'], color_modes: ['color', 'monochrome'], media: ['iso_a4_210x297mm'], max_copies: 5,
  number_up: [1], qualities: [], orientations: [], fit_to_page: false, collate: false,
} as never

beforeEach(() => localStorage.clear())

test('saved options drop unsupported values', () => {
  saveOpts('p1', {
    sides: 'two-sided-long-edge', color_mode: 'monochrome', media: 'na_letter_8.5x11in', copies: 9,
    fit_to_page: true, page_ranges: '1-2', number_up: 4,
  })
  expect(loadOpts('p1', caps)).toEqual({ color_mode: 'monochrome' })
})

test('keeps supported values, survives broken storage, null caps gives nothing', () => {
  saveOpts('p1', { sides: 'one-sided', copies: 5 })
  expect(loadOpts('p1', caps)).toEqual({ sides: 'one-sided', copies: 5 })
  localStorage.setItem('printery.opts.p2', '{nope')
  expect(loadOpts('p2', caps)).toEqual({})
  expect(loadOpts('p1', null)).toEqual({})
})

test('printer defaults prefill, saved choices win, unsupported dropped', () => {
  const duplex = { ...(caps as object), sides: ['one-sided', 'two-sided-long-edge'] } as never
  const defaults = { sides: 'two-sided-long-edge', color_mode: 'monochrome', copies: 0, page_ranges: '' }
  saveOpts('p1', { color_mode: 'color' })
  expect(loadOpts('p1', duplex, defaults)).toEqual({ sides: 'two-sided-long-edge', color_mode: 'color' })
  expect(loadOpts('p1', caps, defaults)).toEqual({ color_mode: 'color' })
  expect(loadOpts('p9', duplex, defaults)).toEqual({ sides: 'two-sided-long-edge', color_mode: 'monochrome' })
  expect(loadOpts('p9', duplex, null)).toEqual({})
})

test('page ranges are not stored', () => {
  saveOpts('p1', { sides: 'one-sided', page_ranges: '1-2' })
  expect(localStorage.getItem('printery.opts.p1')).not.toContain('page_ranges')
})

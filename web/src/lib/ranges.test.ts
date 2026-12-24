import { expect, test } from 'vitest'
import { checkRanges, rangeCount } from './ranges'

test('counts distinct pages like the server', () => {
  expect(rangeCount('', 5)).toEqual({ count: 5 })
  expect(rangeCount('1-3,2-5', 9)).toEqual({ count: 5 })
  expect(rangeCount(' 1 - 2 , 4 ', 9)).toEqual({ count: 3 })
  expect(rangeCount('7', 0)).toEqual({ count: 1 }) // unknown page count: syntax only
})

test('rejects what ParseRanges rejects', () => {
  for (const bad of ['5-2', '0', 'a', '1,,2', '1 2', '1-2-3', '-3', '1-']) {
    expect(rangeCount(bad, 9), bad).toHaveProperty('error')
  }
})

test('past the end names the file', () => {
  expect(checkRanges('5', [{ name: 'report.pdf', pages: 3 }])).toEqual({
    error: 'Page 5 is past the end of report.pdf (3 pages)',
  })
  expect(checkRanges('5', [{ name: '', pages: 1 }])).toEqual({ error: 'Page 5 is past the end (1 page)' })
})

test('total counts each file and every copy', () => {
  const fs = [{ name: 'a', pages: 3 }, { name: 'b', pages: 2 }]
  expect(checkRanges('', fs, 2)).toEqual({ total: 10 })
  expect(checkRanges('1-2', fs, 0)).toEqual({ total: 4 })
})

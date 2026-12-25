// Mirrors internal/jobs/options.go ParseRanges; the server stays the authority.
export type FileInfo = { name: string; pages: number }

export const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`

const split = (s: string) =>
  s.trim().split(',').map((part) => {
    const [lo, ...rest] = part.split('-')
    const hi = rest.join('-') // Go's Cut splits on the first "-" only
    return { raw: part.trim(), lo: lo.trim(), hi: hi.trim(), isRange: rest.length > 0 }
  })

// The pages a valid s selects out of `pages`, ascending and distinct.
export function selectedPages(s: string, pages: number): number[] {
  if (s.trim() === '') return Array.from({ length: pages }, (_, i) => i + 1)
  const set = new Set<number>()
  for (const p of split(s)) {
    for (let n = Number(p.lo); n <= Number(p.isRange ? p.hi : p.lo); n++) set.add(n)
  }
  return [...set].sort((a, b) => a - b)
}

// Distinct pages selected by s ("" = all of `pages`). pages 0 = unknown: syntax only.
export function rangeCount(s: string, pages: number, name = ''): { count: number } | { error: string } {
  const parts = split(s)
  const bad = (p: string) => ({ error: `"${p}" is not a page or range like 3 or 2-5` })
  for (const p of parts) if (/\s/.test(p.lo + p.hi)) return bad(p.raw) // no spaces between digits
  if (parts.length === 1 && parts[0].lo === '' && !parts[0].isRange) return { count: pages }
  const spans: [number, number][] = []
  for (const p of parts) {
    const hi = p.isRange ? p.hi : p.lo
    if (!/^\d+$/.test(p.lo) || !/^\d+$/.test(hi)) return bad(p.raw)
    const a = Number(p.lo)
    const b = Number(hi)
    if (!Number.isSafeInteger(a) || !Number.isSafeInteger(b)) return bad(p.raw)
    if (a < 1) return { error: `"${p.raw}" starts before page 1` }
    if (a > b) return { error: `"${p.raw}" ends before it starts` }
    if (pages > 0 && b > pages) {
      return { error: `Page ${b} is past the end${name ? ` of ${name}` : ''} (${plural(pages, 'page')})` }
    }
    spans.push([a, b])
  }
  spans.sort((x, y) => x[0] - y[0])
  let n = 0
  let end = 0
  for (const [a, b] of spans) {
    if (b > end) {
      n += b - Math.max(a, end + 1) + 1
      end = b
    }
  }
  return { count: n }
}

// One range applies to every file. total = pages sent to the printer, copies included.
export function checkRanges(s: string, files: FileInfo[], copies = 0): { total: number } | { error: string } {
  let total = 0
  for (const f of files) {
    const r = rangeCount(s, f.pages, f.name)
    if ('error' in r) return r
    total += r.count
  }
  if (files.length === 0) {
    const r = rangeCount(s, 0)
    if ('error' in r) return r
  }
  return { total: total * Math.max(copies, 1) }
}

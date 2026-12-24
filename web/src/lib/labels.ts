// Readable text for IPP keywords. Unknown values are prettified, never dropped.
const sides: Record<string, string> = {
  'one-sided': 'One-sided',
  'two-sided-long-edge': 'Two-sided (long edge)',
  'two-sided-short-edge': 'Two-sided (short edge)',
}
const colors: Record<string, string> = {
  auto: 'Automatic', color: 'Color', monochrome: 'Black & white', 'auto-monochrome': 'Automatic (black & white)',
  'bi-level': 'Black & white (no grey)', 'process-bi-level': 'Black & white (no grey)', 'process-monochrome': 'Black & white',
}
const quality: Record<number, string> = { 3: 'Draft', 4: 'Normal', 5: 'Best' }
const orientation: Record<number, string> = { 3: 'Portrait', 4: 'Landscape', 5: 'Reverse landscape', 6: 'Reverse portrait' }

const words = (s: string) => s.replace(/[-_]+/g, ' ').replace(/^./, (c) => c.toUpperCase())

export const sidesLabel = (v: string) => sides[v] ?? words(v)
export const colorLabel = (v: string) => colors[v] ?? words(v)
export const qualityLabel = (v: number) => quality[v] ?? String(v)
export const orientationLabel = (v: number) => orientation[v] ?? String(v)

// iso_a4_210x297mm -> A4, na_letter_8.5x11in -> Letter, oe_photo-l_3.5x5in -> Photo l (3.5×5 in)
export function mediaLabel(v: string): string {
  const m = /^(?:[a-z]+_)?([^_]+)_([\d.]+x[\d.]+)(in|mm)$/.exec(v)
  if (!m) return words(v)
  const [, name, size, unit] = m
  if (/^[abc]\d+$/.test(name) || /^(letter|legal|ledger|tabloid|executive|statement)$/.test(name)) {
    return name.replace(/^./, (c) => c.toUpperCase())
  }
  return `${words(name)} (${size.replace('x', '×')} ${unit})`
}

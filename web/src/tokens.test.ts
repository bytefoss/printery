import { expect, test } from 'vitest'
import css from './app.css?raw'

// The light tokens are the first :root block; the dark ones the :root inside the dark media query.
function tokens(block: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const m of block.matchAll(/(--[\w-]+)\s*:\s*(#[0-9a-fA-F]{6})/g)) out[m[1]] = m[2].toLowerCase()
  return out
}
const darkAt = css.indexOf('@media (prefers-color-scheme: dark)')
const light = tokens(css.slice(0, darkAt).match(/:root\s*\{[^}]*\}/)?.[0] ?? '')
const dark = tokens(css.slice(darkAt).match(/:root\s*\{[^}]*\}/)?.[0] ?? '')

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

const expected = {
  light: {
    '--bg': '#ffffff', '--fg': '#09090b', '--muted': '#f4f4f5', '--muted-fg': '#52525b', '--border': '#e4e4e7',
    '--primary': '#18181b', '--on-primary': '#fafafa', '--ok': '#15803d', '--info': '#1d4ed8', '--danger': '#dc2626',
  },
  dark: {
    '--bg': '#09090b', '--fg': '#fafafa', '--muted': '#27272a', '--muted-fg': '#a1a1aa', '--border': '#27272a',
    '--primary': '#fafafa', '--on-primary': '#18181b', '--ok': '#4ade80', '--info': '#93c5fd', '--danger': '#f87171',
  },
}

for (const [name, t] of [['light', light], ['dark', dark]] as const) {
  test(`${name} tokens have the design's values`, () => {
    expect(t).toMatchObject(expected[name])
  })

  test(`${name} text pairs meet WCAG AA`, () => {
    const text: [string, string][] = [
      ['--fg', '--bg'], ['--muted-fg', '--bg'], ['--muted-fg', '--muted'], ['--on-primary', '--primary'], ['--danger', '--bg'],
    ]
    for (const [a, b] of text) expect(contrast(t[a], t[b]), `${a} on ${b}`).toBeGreaterThanOrEqual(4.5)
    // input borders are controls: WCAG 1.4.11 asks 3:1 (shadcn's --border alone is ~1.2:1)
    expect(contrast(t['--input'], t['--bg']), '--input border').toBeGreaterThanOrEqual(3)
    for (const dot of ['--ok', '--info', '--danger']) expect(contrast(t[dot], t['--bg']), `${dot} dot`).toBeGreaterThanOrEqual(3)
  })
}

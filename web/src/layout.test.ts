import { expect, test } from 'vitest'
import css from './app.css?raw'

// With the All-jobs User column the table needs ~950px beside the 15rem sidebar: only from 1280px wide.
test('jobs switch from cards to a table at 1280px', () => {
  expect(css).toMatch(/@media \(max-width: 1279\.98px\) \{\s*table\.jobs thead/)
  expect(css).toMatch(/@media \(min-width: 1280px\) \{\s*table\.jobs \{/)
  expect(css).not.toMatch(/767\.98px\) \{\s*table\.jobs/)
})

// The printer page's status line is a flex row; a table cell with that layout no longer fills its row.
test("the jobs table's Status cell keeps its table layout", () => {
  document.head.innerHTML = `<style>${css}</style>`
  document.body.innerHTML = '<div class="status"></div><table class="jobs"><tbody><tr><td class="status"></td></tr></tbody></table>'
  expect(getComputedStyle(document.querySelector('div.status')!).display).toBe('flex')
  expect(getComputedStyle(document.querySelector('td.status')!).display).not.toBe('flex')
})

// Beside the sidebar two columns only fit from 1024px wide. One card alone keeps the full width, hence flex.
test('the preview stands beside the options only from 1024px', () => {
  expect(css).toMatch(/@media \(min-width: 1024px\) \{\s*\.print-cols \{ display: flex/)
  expect(css.match(/\.print-cols \{/g)).toHaveLength(1)
  expect(css).toMatch(/^  \.print-cols \.sheet-preview \{ position: sticky/m) // indented: inside the media query
})

// Long printer names and usernames have no spaces to break at.
test('every jobs cell may break long words', () => {
  expect(css).toMatch(/^table\.jobs td \{[^}]*overflow-wrap: anywhere/m)
})

test('the manifest is fetched with cookies, or a tunnel login would hide it', async () => {
  const html = (await import('../index.html?raw')).default
  expect(html).toMatch(/<link rel="manifest" href="\/manifest\.webmanifest" crossorigin="use-credentials"/)
})

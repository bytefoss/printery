import { expect, test } from 'vitest'
import css from './app.css?raw'

// With the All-jobs User column the table needs ~950px beside the 15rem sidebar: only from 1280px wide.
test('jobs switch from cards to a table at 1280px', () => {
  expect(css).toMatch(/@media \(max-width: 1279\.98px\) \{\s*table\.jobs thead/)
  expect(css).toMatch(/@media \(min-width: 1280px\) \{\s*table\.jobs \{/)
  expect(css).not.toMatch(/767\.98px\) \{\s*table\.jobs/)
})

// Long printer names and usernames have no spaces to break at.
test('every jobs cell may break long words', () => {
  expect(css).toMatch(/^table\.jobs td \{[^}]*overflow-wrap: anywhere/m)
})

test('the manifest is fetched with cookies, or a tunnel login would hide it', async () => {
  const html = (await import('../index.html?raw')).default
  expect(html).toMatch(/<link rel="manifest" href="\/manifest\.webmanifest" crossorigin="use-credentials"/)
})

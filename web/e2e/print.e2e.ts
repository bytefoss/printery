// Needs a fresh app with a fake printer: the smoke image with SERVE_ONLY=1 (see docs/development.md).
import { randomBytes } from 'node:crypto'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'

const pdf = fileURLToPath(new URL('../../internal/files/testdata/one.pdf', import.meta.url))

test('setup, log in, upload and print', async ({ page }) => {
  test.setTimeout(120_000) // printing alone may take 60 s
  const password = randomBytes(16).toString('hex')

  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Welcome to Printery' })).toBeVisible()
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel(/^Password/).fill(password)
  await page.getByLabel('Confirm password').fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()

  await page.getByRole('button', { name: 'Log out' }).click()
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Log in' }).click()
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible() // the session cookie is set

  // the address is the fake printer as the app sees it, inside its container
  const added = await page.request.post('/api/v1/printers', {
    headers: { 'X-Requested-With': 'printery' },
    data: { name: 'Smoke', uri: 'ipp://127.0.0.1:8631/ipp/print' },
  })
  expect(added.status()).toBe(201)

  await page.goto('/#/print')
  await page.locator('#files').setInputFiles(pdf)
  await page.getByRole('button', { name: /^Print 1 file/ }).click()

  await expect(page).toHaveURL(/#\/jobs$/, { timeout: 30_000 })
  await expect(page.getByRole('row', { name: /one\.pdf/ }).getByText('Done', { exact: true })).toBeVisible({ timeout: 60_000 })
})

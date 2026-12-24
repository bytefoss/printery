import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, tick, unmount } from 'svelte'
import InstallHint from './InstallHint.svelte'

let app: ReturnType<typeof mount> | undefined
const show = () => { app = mount(InstallHint, { target: document.body }) }
const hide = () => { if (app) unmount(app); app = undefined; document.body.innerHTML = '' }
const secure = (v: boolean) => vi.stubGlobal('isSecureContext', v)
const standalone = (v: boolean) => vi.stubGlobal('matchMedia', (q: string) => ({ matches: v && q === '(display-mode: standalone)' }))
const button = () => document.body.querySelector('button')
beforeEach(() => { localStorage.clear(); standalone(false) })
afterEach(() => { dispatchEvent(new Event('appinstalled')); hide(); vi.unstubAllGlobals() })
const offer = () => {
  const e = Object.assign(new Event('beforeinstallprompt', { cancelable: true }), { prompt: vi.fn(async () => {}) })
  dispatchEvent(e)
  return e
}

test('plain HTTP says once that installing needs HTTPS', async () => {
  secure(false)
  show()
  expect(document.body.textContent).toContain('To install Printery as an app, open it over HTTPS.')
  expect(button()!.textContent?.trim()).toBe('Dismiss')
  button()!.click()
  await tick()
  expect(document.body.textContent?.trim()).toBe('')
  hide()
  show()
  expect(document.body.textContent?.trim()).toBe('')
})

test('offers to install once the browser allows it', async () => {
  secure(true)
  show()
  expect(button()).toBeNull()
  const e = offer()
  await tick()
  expect(e.defaultPrevented).toBe(true)
  expect(button()!.textContent?.trim()).toBe('Install app')
  button()!.click()
  await tick()
  expect(e.prompt).toHaveBeenCalledOnce()
  expect(button()).toBeNull()
})

test('an offer made before login is not lost', () => {
  secure(true)
  offer()
  show()
  expect(button()!.textContent?.trim()).toBe('Install app')
})

test('shows nothing inside the installed app', async () => {
  standalone(true)
  secure(false)
  show()
  expect(document.body.textContent?.trim()).toBe('')
  hide()
  secure(true)
  offer()
  show()
  expect(button()).toBeNull()
})

import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import App from './App.svelte'

class FakeES {
  onopen = null
  onerror = null
  addEventListener() {}
  close() {}
}
const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200 })
let app: ReturnType<typeof mount> | undefined
type Me = { user: { id: number; username: string; role: string; isGuest: boolean }; bypassed: boolean; quota: { limit: number | null; used: number } }
const admin: Me = { user: { id: 1, username: 'rahul', role: 'admin', isGuest: false }, bypassed: false, quota: { limit: null, used: 0 } }
const stubMe = (me: Me) =>
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/setup/status')) return reply({ needed: false })
    if (url.endsWith('/me')) return reply(me)
    return reply([])
  }))
beforeEach(() => {
  location.hash = '#/printers'
  vi.stubGlobal('EventSource', FakeES)
  stubMe(admin)
})
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

const start = async () => {
  app = mount(App, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('nav[aria-label=Main]')).toBeTruthy())
}
const name = (el: Element) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim()

test('nav marks the current section', async () => {
  await start()
  const links = [...document.body.querySelectorAll('nav[aria-label=Main] a')]
  expect(links.map(name)).toEqual(['Print', 'Scan', 'Jobs', 'Devices', 'Users'])
  expect(links.map((a) => a.getAttribute('aria-current'))).toEqual([null, null, null, 'page', null])
})

test('log out is reachable by name', async () => {
  await start()
  expect([...document.body.querySelectorAll('button')].some((b) => name(b) === 'Log out')).toBe(true)
})

test('shows who is signed in and their role', async () => {
  await start()
  expect(document.body.textContent).toContain('rahul')
  expect(document.body.textContent).toContain('Admin')
})

test('phone top bar shows who is signed in', async () => {
  await start()
  expect(document.body.querySelector('.topbar')?.textContent).toContain('rahul')
})

test('bypassed guest sees Log in, not Log out, and no account link', async () => {
  stubMe({ user: { id: 3, username: 'guest', role: 'user', isGuest: true }, bypassed: true, quota: { limit: null, used: 0 } })
  await start()
  expect(document.body.textContent).toContain('Guest (trusted network)')
  const names = [...document.body.querySelectorAll('button')].map(name)
  expect(names).toContain('Log in')
  expect(names).not.toContain('Log out')
  expect(document.body.querySelector('a[href="#/account"]')).toBeNull()
})

test('bypassed guest can open the login form', async () => {
  stubMe({ user: { id: 3, username: 'guest', role: 'user', isGuest: true }, bypassed: true, quota: { limit: null, used: 0 } })
  await start()
  ;[...document.body.querySelectorAll('button')].find((b) => name(b) === 'Log in')!.click()
  await vi.waitFor(() => expect(document.body.querySelector('input[autocomplete=current-password]')).toBeTruthy())
})

test('admin sees a Users tab, user does not', async () => {
  await start()
  const tabs = () => [...document.body.querySelectorAll('nav[aria-label=Main] a')].map(name)
  expect(tabs()).toEqual(['Print', 'Scan', 'Jobs', 'Devices', 'Users'])
  unmount(app!)
  app = undefined
  document.body.innerHTML = ''
  stubMe({ ...admin, user: { ...admin.user, role: 'user' } })
  await start()
  expect(tabs()).toEqual(['Print', 'Scan', 'Jobs', 'Devices'])
})

test('username links to account', async () => {
  await start()
  const links = [...document.body.querySelectorAll('a[href="#/account"]')]
  expect(links.length).toBeGreaterThan(0)
  expect(links.some((a) => a.textContent?.includes('rahul'))).toBe(true)
})

test('says so when the server cannot be reached', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
  app = mount(App, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('[role=alert]')?.textContent).toBe(
    "Can't reach Printery. Check that you're on its network and that it's running."))
})

test.each([[true, '#/print'], [false, '#/printers']])('after login, a waiting shared file (%s) opens %s', async (waiting, hash) => {
  let session = false
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/setup/status')) return reply({ needed: false })
    if (url.endsWith('/auth/login')) { session = true; return reply({}) }
    if (url.endsWith('/me')) return session ? reply(admin) : new Response('{"error":"login required"}', { status: 401 })
    return reply([])
  }))
  vi.stubGlobal('caches', {
    open: async () => ({
      keys: async () => (waiting ? [{ url: 'https://print.test/share/0' }] : []),
      match: async () => new Response('x', { headers: { 'X-Name': 'a.pdf', 'X-Time': String(Date.now()) } }),
    }),
    delete: async () => true,
  })
  app = mount(App, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('form input[type=password]')).toBeTruthy())
  for (const [q, v] of [['input:not([type=password])', 'rahul'], ['input[type=password]', 'x']]) {
    const el = document.body.querySelector('form ' + q) as HTMLInputElement
    el.value = v
    el.dispatchEvent(new Event('input', { bubbles: true }))
  }
  await new Promise((r) => setTimeout(r))
  document.body.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(location.hash).toBe(hash))
})

test('the Scan page loads on demand', async () => {
  location.hash = '#/scan'
  await start()
  await vi.waitFor(() => expect(document.body.querySelector('h1')?.textContent).toBe('Scan'), { timeout: 5000 })
})

test('so does the Users page', async () => {
  location.hash = '#/users'
  await start()
  await vi.waitFor(() => expect(document.body.querySelector('h1')?.textContent).toBe('Users'), { timeout: 5000 })
})

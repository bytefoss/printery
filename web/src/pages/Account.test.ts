import { afterEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import Account from './Account.svelte'

const reply = (status: number, body?: unknown) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status })
const me = (limit: number | null, used = 0) => ({
  user: { id: 2, username: 'bob', role: 'user', isGuest: false }, bypassed: false, quota: { limit, used },
})
let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

type Over = (url: string, m: string, body: unknown) => Response | undefined
function setup(over: Over = () => undefined, limit: number | null = null, used = 0) {
  let tokens: unknown[] = []
  const f = vi.fn(async (url: string, init: RequestInit) => {
    const m = init.method ?? 'GET'
    const body = init.body ? JSON.parse(init.body as string) : undefined
    const o = over(url, m, body)
    if (o) return o
    if (url.endsWith('/me')) return reply(200, me(limit, used))
    if (url.endsWith('/tokens') && m === 'GET') return reply(200, tokens)
    if (url.endsWith('/tokens') && m === 'POST') {
      tokens = [{ id: 1, name: body.name, created_at: '2026-12-16T10:00:00Z', last_used_at: null }]
      return reply(201, { ...(tokens[0] as object), token: 'printery_abc' })
    }
    return reply(204)
  })
  vi.stubGlobal('fetch', f)
  app = mount(Account, { target: document.body })
  return f
}
const btn = (t: string) =>
  [...document.body.querySelectorAll('button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent)?.trim() === t) as HTMLButtonElement
const type = (id: string, v: string) => {
  const el = document.getElementById(id) as HTMLInputElement
  el.value = v
  el.dispatchEvent(new Event('input', { bubbles: true }))
}
const submitOf = (id: string) => (document.getElementById(id) as HTMLInputElement).form!.requestSubmit()

test('change password posts current and new', async () => {
  const f = setup((url, m) => (url.endsWith('/me/password') && f.mock.calls.filter((c) => c[0].endsWith('/me/password')).length === 1 ? reply(403, { error: 'current password is wrong' }) : undefined))
  await vi.waitFor(() => expect(document.getElementById('cur')).toBeTruthy())
  type('cur', 'wrong-one')
  type('new', 'password2')
  submitOf('cur')
  await vi.waitFor(() => expect(document.body.textContent).toContain('current password is wrong'))
  const call = f.mock.calls.find((c) => c[0] === '/api/v1/me/password')!
  expect(call[1].method).toBe('POST')
  expect(JSON.parse(call[1].body as string)).toEqual({ current_password: 'wrong-one', new_password: 'password2' })
  type('cur', 'password1')
  submitOf('cur')
  await vi.waitFor(() => expect(document.body.textContent).toContain('Password changed'))
})

test('new token is shown once with a copy button', async () => {
  setup()
  await vi.waitFor(() => expect(document.getElementById('token-name')).toBeTruthy())
  type('token-name', 'HA')
  submitOf('token-name')
  await vi.waitFor(() => expect(document.body.textContent).toContain('printery_abc'))
  expect(btn('Copy token')).toBeTruthy()
  btn('Done').click()
  await tick()
  expect(document.body.textContent).not.toContain('printery_abc')
  await vi.waitFor(() => expect(document.body.querySelector('.tokens')?.textContent).toContain('HA'))
})

test('revoke asks for confirmation before DELETE', async () => {
  const f = setup((url, m) =>
    url.endsWith('/tokens') && m === 'GET'
      ? reply(200, [{ id: 7, name: 'HA', created_at: '2026-12-16T10:00:00Z', last_used_at: null }])
      : undefined)
  await vi.waitFor(() => expect(btn('Revoke HA')).toBeTruthy())
  btn('Revoke HA').click()
  await tick()
  expect(f.mock.calls.some((c) => c[1].method === 'DELETE')).toBe(false)
  const confirm = document.body.querySelector('dialog[open] button.danger') as HTMLButtonElement
  expect(confirm.textContent?.trim()).toBe('Revoke')
  confirm.click()
  await vi.waitFor(() => expect(f.mock.calls.some((c) => c[0] === '/api/v1/tokens/7' && c[1].method === 'DELETE')).toBe(true))
})

test('quota line shows when limited', async () => {
  setup(undefined, 50, 12)
  await vi.waitFor(() => expect(document.body.textContent).toContain('12 of 50 pages used this month'))
})

test('no quota line without a limit', async () => {
  setup()
  await vi.waitFor(() => expect(document.getElementById('cur')).toBeTruthy())
  await tick()
  expect(document.body.textContent).not.toContain('pages used this month')
})

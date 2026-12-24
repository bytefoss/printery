import { afterEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import Users from './Users.svelte'

const reply = (status: number, body?: unknown) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status })
const row = (id: number, username: string, role: string, quota: number | null, used: number, isGuest = false) =>
  ({ id, username, role, isGuest, monthly_page_quota: quota, pages_this_month: used, created_at: '2026-12-01T00:00:00Z' })
const users = [
  row(1, 'rahul', 'admin', null, 40),
  row(2, 'alice', 'user', 20, 3),
  row(3, 'guest', 'user', null, 0, true),
]
let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

type Over = (url: string, m: string) => Response | undefined
function setup(over: Over = () => undefined) {
  const f = vi.fn(async (url: string, init: RequestInit) => {
    const m = init.method ?? 'GET'
    const o = over(url, m)
    if (o) return o
    if (url.endsWith('/users') && m === 'GET') return reply(200, users)
    if (url.endsWith('/users') && m === 'POST') return reply(201, row(4, 'bob', 'user', null, 0))
    if (m === 'PATCH') return reply(200, users[1])
    return reply(204)
  })
  vi.stubGlobal('fetch', f)
  app = mount(Users, { target: document.body })
  return f
}
const label = (b: Element) => (b.getAttribute('aria-label') ?? b.textContent ?? '').trim()
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => label(b) === t) as HTMLButtonElement
const type = (id: string, v: string) => {
  const el = document.getElementById(id) as HTMLInputElement | HTMLSelectElement
  el.value = v
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
}
const body = (c: unknown[]) => JSON.parse((c[1] as RequestInit).body as string)
const rows = () => [...document.body.querySelectorAll('.users li')].map((li) => li.textContent!.replace(/\s+/g, ' ').trim())
const loaded = () => vi.waitFor(() => expect(rows().length).toBe(3))

test('lists users with role, quota and usage', async () => {
  setup()
  await loaded()
  expect(rows()[0]).toContain('rahul')
  expect(rows()[0]).toContain('Admin')
  expect(rows()[0]).toContain('No limit')
  expect(rows()[1]).toContain('alice')
  expect(rows()[1]).toContain('User')
  expect(rows()[1]).toContain('3 of 20 pages this month')
  expect(rows()[2]).toContain('Guest (trusted network)')
})

test('add user posts username, password, role and quota', async () => {
  const f = setup()
  await loaded()
  btn('Add user').click()
  await tick()
  type('nu-name', 'bob')
  type('nu-pw', 'password1')
  ;(document.getElementById('nu-name') as HTMLInputElement).form!.requestSubmit()
  await vi.waitFor(() => expect(f.mock.calls.some((c) => c[1].method === 'POST')).toBe(true))
  const post = f.mock.calls.find((c) => c[1].method === 'POST')!
  expect(post[0]).toBe('/api/v1/users')
  expect(body(post)).toEqual({ username: 'bob', password: 'password1', role: 'user', monthly_page_quota: null })
})

test('409 shows username already taken', async () => {
  setup((url, m) => (url.endsWith('/users') && m === 'POST' ? reply(409, { error: 'username already taken' }) : undefined))
  await loaded()
  btn('Add user').click()
  await tick()
  type('nu-name', 'alice')
  type('nu-pw', 'password1')
  ;(document.getElementById('nu-name') as HTMLInputElement).form!.requestSubmit()
  await vi.waitFor(() => expect(document.body.querySelector('dialog [role=alert]')?.textContent).toContain('username already taken'))
})

test('edit sends only changed fields', async () => {
  const f = setup()
  await loaded()
  const patches = () => f.mock.calls.filter((c) => c[1].method === 'PATCH')
  const edit = async () => {
    btn('Edit alice').click()
    await tick()
  }
  const save = () => (document.getElementById('eu-quota') as HTMLInputElement).form!.requestSubmit()

  await edit()
  type('eu-quota', '10')
  save()
  await vi.waitFor(() => expect(patches()).toHaveLength(1))
  expect(patches()[0][0]).toBe('/api/v1/users/2')
  expect(body(patches()[0])).toEqual({ monthly_page_quota: 10 })

  await vi.waitFor(() => expect(document.body.querySelector('dialog[open]')).toBeNull())
  await edit()
  type('eu-quota', '')
  save()
  await vi.waitFor(() => expect(patches()).toHaveLength(2))
  expect(body(patches()[1])).toEqual({ monthly_page_quota: null })

  await vi.waitFor(() => expect(document.body.querySelector('dialog[open]')).toBeNull())
  await edit()
  type('eu-pw', 'password2')
  save()
  await vi.waitFor(() => expect(patches()).toHaveLength(3))
  expect(body(patches()[2])).toEqual({ password: 'password2' })
})

test('delete asks for confirmation, 409 shows server message', async () => {
  const f = setup((url, m) => (m === 'DELETE' ? reply(409, { error: 'at least one admin must remain' }) : undefined))
  await loaded()
  btn('Delete rahul').click()
  await tick()
  expect(f.mock.calls.some((c) => c[1].method === 'DELETE')).toBe(false)
  expect(document.body.querySelector('dialog[open] h2')?.textContent).toContain('rahul')
  ;(document.body.querySelector('dialog[open] button.danger') as HTMLButtonElement).click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog [role=alert]')?.textContent).toContain('at least one admin must remain'))
  expect(f.mock.calls.some((c) => c[0] === '/api/v1/users/1' && c[1].method === 'DELETE')).toBe(true)
})

test('guest row has no delete and no admin role option', async () => {
  setup()
  await loaded()
  expect(btn('Delete guest')).toBeUndefined()
  btn('Edit guest').click()
  await tick()
  expect(document.getElementById('eu-role')).toBeNull()
  expect(document.getElementById('eu-pw')).toBeNull()
})

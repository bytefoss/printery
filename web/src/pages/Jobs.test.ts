import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import Jobs from './Jobs.svelte'

const reply = (status: number, body?: unknown) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status })
const job = (id: number, over = {}) => ({
  id, user_id: 1, username: 'a', printer_id: 'p1', printer_name: 'Office', file_id: 'f', file_name: `doc${id}.pdf`,
  file_available: true, options: {}, state: 'queued', reason: '', created_at: new Date().toISOString(),
  updated_at: new Date().toISOString(), ...over,
})
class FakeES {
  static last: FakeES
  listeners: Record<string, (e: unknown) => void> = {}
  onopen = null
  onerror = null
  closed = false
  constructor(public url: string) { FakeES.last = this }
  addEventListener(n: string, fn: (e: unknown) => void) { this.listeners[n] = fn }
  close() { this.closed = true }
}
let app: ReturnType<typeof mount> | undefined
beforeEach(() => vi.stubGlobal('EventSource', FakeES))
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement

test('cancel 409 says the job already finished', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
    if (url.endsWith('/cancel')) return reply(409, { error: 'job has already finished' })
    return reply(200, [job(2), job(1, { state: 'failed', reason: 'lp failed: no paper', file_available: false })])
  }))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(btn('Cancel')).toBeTruthy())
  expect(document.body.textContent).toContain('lp failed: no paper')
  expect(document.body.textContent).toContain('file deleted')
  btn('Cancel').click()
  await vi.waitFor(() => expect(document.body.querySelector('[role=alert]')?.textContent).toBe('This job has already finished.'))
})

test('live event updates a job in place and unmount closes the stream', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1)])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(btn('Cancel')).toBeTruthy())
  FakeES.last.listeners.job({ data: JSON.stringify(job(1, { state: 'done' })) })
  await vi.waitFor(() => expect(btn('Cancel')).toBeUndefined())
  expect(document.body.querySelectorAll('tbody tr')).toHaveLength(1)
  const es = FakeES.last
  unmount(app)
  app = undefined
  expect(es.closed).toBe(true)
})

test('reprint 410 marks the file deleted', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/reprint')) return reply(410, { error: 'the file for this job has been deleted' })
    return reply(200, [job(1, { state: 'done' })])
  }))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(btn('Reprint')).toBeTruthy())
  btn('Reprint').click()
  await vi.waitFor(() => expect(btn('Reprint')).toBeUndefined())
  expect(document.body.textContent).toContain('file deleted')
})

test('done jobs show the Done label', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1, { state: 'done' })])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(document.body.querySelector('.badge.done')?.textContent).toBe('Done'))
})

test('active jobs show why they are waiting', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1, { state: 'printing', reason: 'Printer is offline' })])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(document.body.textContent).toContain('Printer is offline'))
  expect(document.body.querySelector('.badge')?.textContent).toBe('Printing')
})

test('a removed printer is labelled and cannot be reprinted', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1, { state: 'done', printer_id: null, printer_name: '' })])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(document.body.textContent).toContain('Removed printer'))
  expect(btn('Reprint')).toBeUndefined()
})

const headers = () => [...document.body.querySelectorAll('thead th')].map((th) => th.textContent?.trim())

test('table headers', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1)])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(btn('Cancel')).toBeTruthy())
  expect(headers()).toEqual(['File', 'Printer', 'Status', 'When', 'Actions'])
})

test('all scope adds a user column', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1, { username: 'bob' })])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: true, userId: 1 } })
  await vi.waitFor(() => expect(btn('All')).toBeTruthy())
  expect(headers()).not.toContain('User')
  btn('All').click()
  await vi.waitFor(() => expect(headers()).toContain('User'))
  const cells = [...document.body.querySelectorAll('tbody td')].map((td) => td.textContent?.trim())
  expect(cells).toContain('bob')
})

test('no actions column without actions', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [job(1, { state: 'done', file_available: false })])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: false, userId: 1 } })
  await vi.waitFor(() => expect(document.body.querySelector('.badge.done')).toBeTruthy())
  expect(headers()).not.toContain('Actions')
})

test('a network job shows its title and that there is no file to reprint', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [
    job(1, { user_id: null, username: 'Network (AirPrint)', file_id: null, file_name: 'Holiday.pdf', file_available: false, state: 'done' }),
  ])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: true, userId: 1 } })
  await vi.waitFor(() => expect(document.body.textContent).toContain('Holiday.pdf'))
  expect(document.body.textContent).toContain('Printed over the network')
  expect(document.body.textContent).not.toContain('Original file deleted')
  expect(btn('Reprint')).toBeUndefined()
})

test("a deleted user's job is not called a network job", async () => {
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, [
    job(1, { user_id: null, username: 'gone', file_id: null, file_name: '', file_available: false, state: 'done' }),
  ])))
  app = mount(Jobs, { target: document.body, props: { isAdmin: true, userId: 1 } })
  await vi.waitFor(() => expect(document.body.textContent).toContain('Original file deleted'))
  expect(document.body.textContent).not.toContain('Printed over the network')
})

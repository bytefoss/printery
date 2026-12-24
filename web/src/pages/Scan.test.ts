import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import Scan from './Scan.svelte'
import { route } from '../lib/router'

const reply = (status: number, body?: unknown) => new Response(status === 204 ? null : JSON.stringify(body), { status })
const source = (id: string, over = {}) => ({ id, colors: ['color', 'gray', 'bw'], resolutions: [100, 300, 600], sizes: [{ id: 'a4' }, { id: 'letter' }], ...over })
const full = { make_model: 'Acme', sources: [source('glass'), source('feeder', { resolutions: [100, 200] })] }
const office = { id: 'p1', name: 'Office', host: 'h' }
const page = (id: number, bw = false) => ({ id, width: 100, height: 140, bw })
const S = '/api/v1/scans/s1'

type Reply = [number, unknown?]
let over: Record<string, Reply | (() => Reply)>
let session: { id: string; scanner_id: string; scanner_name: string; state: string; error: string; pages: ReturnType<typeof page>[]; file_name?: string }
let f: ReturnType<typeof vi.fn>
let app: ReturnType<typeof mount> | undefined
let clicked: string[]

beforeEach(() => {
  localStorage.clear()
  route.set({ name: 'scan', params: {} })
  session = { id: 's1', scanner_id: 'p1', scanner_name: 'Office', state: 'ready', error: '', pages: [] }
  over = {}
  clicked = []
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { clicked.push(this.getAttribute('href')!) })
  f = vi.fn(async (url: string, init: RequestInit) => {
    const key = `${init.method} ${url.replace('/api/v1', '')}`
    const o = over[key]
    if (o) return reply(...(typeof o === 'function' ? o() : o))
    if (key === 'GET /scanners') return reply(200, [office])
    if (key.endsWith('/capabilities')) return reply(200, full)
    if (key === 'POST /scans') return reply(201, session)
    if (key === 'POST /scans/s1/pages') { session.state = 'scanning'; return reply(202, session) }
    if (key === 'POST /scans/s1/finish') { session.state = 'saving'; return reply(202, session) }
    if (key === 'GET /scans/s1') return reply(200, session)
    if (init.method === 'DELETE') return reply(204)
    if (key.startsWith('GET /scans?')) return reply(200, [])
    return reply(404, { error: 'nope' })
  })
  vi.stubGlobal('fetch', f)
})
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const q = <T extends Element>(s: string) => document.body.querySelector(s) as T
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement
const calls = (m: string, path: string) => f.mock.calls.filter((c) => c[0] === '/api/v1' + path && c[1].method === m)
const options = (id: string) => [...(q<HTMLSelectElement>(id)?.options ?? [])].map((o) => o.textContent)
const choose = async (id: string, v: string) => {
  const el = q<HTMLSelectElement>(id)
  el.value = v
  el.dispatchEvent(new Event('change', { bubbles: true }))
  await tick()
}
const open = async (isAdmin = false) => {
  app = mount(Scan, { target: document.body, props: { isAdmin } })
  await vi.waitFor(() => expect(btn('Scan page') ?? q('[role=alert]') ?? q('a[href="#/printers"]') ?? q('.sheets')).toBeTruthy())
}
// opens with a session already holding pages, as after a reload
const reopen = async (...pages: ReturnType<typeof page>[]) => {
  session.pages = pages
  localStorage.setItem('printery.scan', 's1')
  await open()
  await vi.waitFor(() => expect(document.body.querySelectorAll('.sheets li')).toHaveLength(pages.length))
}

test('offers only what the scanner can do', async () => {
  over['GET /scanners/p1/capabilities'] = [200, { sources: [source('glass', { colors: ['color', 'gray'], sizes: [{ id: 'letter' }] })] }]
  await open()
  expect(q('#source')).toBeNull()
  expect(q('#size')).toBeNull()
  expect(q('#scanner')).toBeNull()
  expect(options('#color')).toEqual(['Color', 'Grayscale'])
  expect(q<HTMLSelectElement>('#resolution').value).toBe('300')
})

test('choices follow the source and are remembered per scanner', async () => {
  await open()
  await choose('#source', 'feeder')
  expect(options('#resolution')).toEqual(['100 dpi', '200 dpi'])
  expect(q<HTMLSelectElement>('#resolution').value).toBe('200')
  await choose('#color', 'gray')
  btn('Scan all pages').click()
  await vi.waitFor(() => expect(calls('POST', '/scans/s1/pages')).toHaveLength(1))
  unmount(app!)
  localStorage.removeItem('printery.scan')
  app = mount(Scan, { target: document.body, props: { isAdmin: false } })
  await vi.waitFor(() => expect(q<HTMLSelectElement>('#source')?.value).toBe('feeder'))
  expect(q<HTMLSelectElement>('#color').value).toBe('gray')
})

test('the first press starts a session, then scans', async () => {
  await open()
  expect(calls('POST', '/scans')).toHaveLength(0)
  btn('Scan page').click()
  await vi.waitFor(() => expect(calls('POST', '/scans/s1/pages')).toHaveLength(1))
  expect(JSON.parse(calls('POST', '/scans')[0][1].body)).toEqual({ scanner_id: 'p1' })
  expect(JSON.parse(calls('POST', '/scans/s1/pages')[0][1].body)).toEqual({ source: 'glass', color: 'color', resolution: 300, size: 'a4' })
  expect(localStorage.getItem('printery.scan')).toBe('s1')
})

test('polls while the scanner works, then stops', async () => {
  await open()
  vi.useFakeTimers()
  btn('Scan page').click()
  await vi.advanceTimersByTimeAsync(100)
  expect(btn('Scanning…').disabled).toBe(true)
  session.pages = [page(1)]
  await vi.advanceTimersByTimeAsync(1000)
  expect(calls('GET', '/scans/s1')).toHaveLength(1)
  expect(q<HTMLImageElement>('.sheets img').getAttribute('src')).toBe(S + '/pages/1')
  expect(q<HTMLImageElement>('.sheets img').alt).toBe('Page 1')
  over['GET /scans/s1'] = [500, { error: 'x' }] // a hiccup doesn't end it
  await vi.advanceTimersByTimeAsync(1000)
  delete over['GET /scans/s1']
  session.state = 'ready'
  await vi.advanceTimersByTimeAsync(1000)
  expect(btn('Scan another page')).toBeTruthy()
  await vi.advanceTimersByTimeAsync(5000)
  expect(calls('GET', '/scans/s1')).toHaveLength(3)

  btn('Scan another page').click()
  await vi.advanceTimersByTimeAsync(1100)
  unmount(app!)
  app = undefined
  const n = calls('GET', '/scans/s1').length
  await vi.advanceTimersByTimeAsync(5000)
  expect(calls('GET', '/scans/s1')).toHaveLength(n)
})

test('a reload brings the session back', async () => {
  await reopen(page(1), page(3))
  expect([...document.body.querySelectorAll<HTMLImageElement>('.sheets img')].map((i) => i.getAttribute('src'))).toEqual([S + '/pages/1', S + '/pages/3'])
  expect(calls('POST', '/scans')).toHaveLength(0)
})

test('an expired session is forgotten without a fuss', async () => {
  over['GET /scans/s1'] = [404, { error: 'scan not found' }]
  localStorage.setItem('printery.scan', 's1')
  await open()
  await vi.waitFor(() => expect(localStorage.getItem('printery.scan')).toBeFalsy())
  expect(q('[role=alert]')).toBeNull()
})

test('says who is using the scanner', async () => {
  over['POST /scans'] = [409, { error: 'Scanner busy (in use by ann)' }]
  await open()
  btn('Scan page').click()
  await vi.waitFor(() => expect(q('[role=alert]')?.textContent).toBe('Scanner busy (in use by ann)'))
  expect(btn('Scan page').disabled).toBe(false)
})

test('a jam is announced and the pages stay', async () => {
  session.error = 'Paper jam. Clear it, then scan the remaining pages.'
  await reopen(page(1), page(2))
  expect(q('[role=alert]').textContent).toBe(session.error)
  expect(btn('Save')).toBeTruthy()
})

test('a page can be removed', async () => {
  await reopen(page(1), page(2))
  over['DELETE /scans/s1/pages/1'] = () => { session.pages = [page(2)]; return [204] }
  q<HTMLButtonElement>('button[aria-label="Remove page 1"]').click()
  await vi.waitFor(() => expect(document.body.querySelectorAll('.sheets li')).toHaveLength(1))
  expect(calls('DELETE', '/scans/s1/pages/1')).toHaveLength(1)
})

test('a page that is already gone does not end the scan', async () => {
  await reopen(page(1), page(2))
  over['DELETE /scans/s1/pages/1'] = () => { session.pages = [page(2)]; return [404, { error: 'scan not found' }] }
  q<HTMLButtonElement>('button[aria-label="Remove page 1"]').click()
  await vi.waitFor(() => expect(document.body.querySelectorAll('.sheets li')).toHaveLength(1))
  expect(q('[role=alert]')).toBeNull()
})

test('save downloads once and offers a new scan', async () => {
  await reopen(page(1))
  await choose('#format', 'png')
  vi.useFakeTimers()
  btn('Save').click()
  await vi.advanceTimersByTimeAsync(1100)
  expect(clicked).toEqual([])
  expect(JSON.parse(calls('POST', '/scans/s1/finish')[0][1].body)).toEqual({ format: 'png' })
  session.state = 'finished'
  session.file_name = 'scan-Office.png'
  await vi.advanceTimersByTimeAsync(5000)
  expect(clicked).toEqual([S + '/result'])
  expect(document.body.textContent).toContain("Saved. If the download didn't start, press Download within a minute.")
  expect([...document.body.querySelectorAll('a')].find((a) => a.textContent?.trim() === 'Download')?.getAttribute('href')).toBe(S + '/result')
  btn('New scan').click()
  await tick()
  expect(btn('Scan page')).toBeTruthy()
  expect(localStorage.getItem('printery.scan')).toBeFalsy()
})

test('says that black-and-white pages become PNG', async () => {
  const note = 'Black-and-white pages are saved as PNG.'
  await reopen(page(1), page(2, true))
  expect(document.body.textContent).not.toContain(note)
  await choose('#format', 'jpeg')
  expect(document.body.textContent).toContain(note)
})

test('cancel asks first when there are pages', async () => {
  await reopen(page(1))
  btn('Cancel scan').click()
  await vi.waitFor(() => expect(q('dialog[open]')).toBeTruthy())
  expect(calls('DELETE', '/scans/s1')).toHaveLength(0)
  btn('Delete pages').click()
  await vi.waitFor(() => expect(calls('DELETE', '/scans/s1')).toHaveLength(1))
  await vi.waitFor(() => expect(btn('Scan page')).toBeTruthy())
  expect(localStorage.getItem('printery.scan')).toBeFalsy()
})

test('cancel without pages just stops', async () => {
  await open()
  btn('Scan page').click()
  await vi.waitFor(() => expect(btn('Cancel scan')).toBeTruthy())
  btn('Cancel scan').click()
  await vi.waitFor(() => expect(calls('DELETE', '/scans/s1')).toHaveLength(1))
})

test('no scanners', async () => {
  over['GET /scanners'] = [200, []]
  await open()
  expect(document.body.textContent).toContain('No scanners yet.')
  expect(q('a[href="#/printers"]').textContent).toBe('Devices')
})

test('a scanner that is off can be retried', async () => {
  over['GET /scanners/p1/capabilities'] = [502, { error: "couldn't reach the scanner" }]
  await open()
  expect(q('[role=alert]').textContent).toBe("Couldn't reach the scanner. Check it's on.")
  delete over['GET /scanners/p1/capabilities']
  btn('Retry').click()
  await vi.waitFor(() => expect(btn('Scan page')).toBeTruthy())
})

test('a link from Devices picks its scanner', async () => {
  over['GET /scanners'] = [200, [office, { id: 'p2', name: 'Hall', host: 'h2' }]]
  route.set({ name: 'scan', params: { scanner: 'p2' } })
  await open()
  expect(q<HTMLSelectElement>('#scanner').value).toBe('p2')
  expect(calls('GET', '/scanners/p2/capabilities')).toHaveLength(1)
})

test('recent scans, everyone’s for admins', async () => {
  const entry = { id: 4, username: 'zoe', scanner_name: 'Office', pages: 2, format: 'pdf', created_at: '2026-12-22T09:30:00Z' }
  over['GET /scans?scope=mine'] = [200, [entry]]
  over['GET /scans?scope=all'] = [200, [{ ...entry, id: 5, username: 'bob' }]]
  await open(true)
  await vi.waitFor(() => expect(document.body.textContent).toContain('2 pages · PDF'))
  expect(document.body.textContent).not.toContain('zoe')
  btn('All').click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('bob'))
})

// The phone locked: the server got the request, the page never got the answer.
test('a scan goes on when its answer is lost', async () => {
  await reopen(page(1))
  vi.useFakeTimers()
  over['POST /scans/s1/pages'] = () => { session.state = 'scanning'; throw new TypeError('network') }
  btn('Scan another page').click()
  await vi.advanceTimersByTimeAsync(1100)
  expect(btn('Scanning…')).toBeTruthy()
  expect(q('[role=alert]')).toBeNull()
  session.pages = [page(1), page(2)]
  session.state = 'ready'
  await vi.advanceTimersByTimeAsync(1000)
  expect(document.body.querySelectorAll('.sheets li')).toHaveLength(2)
})

test('a save goes on when its answer is lost', async () => {
  await reopen(page(1))
  vi.useFakeTimers()
  over['POST /scans/s1/finish'] = () => { session.state = 'finished'; throw new TypeError('network') }
  btn('Save').click()
  await vi.advanceTimersByTimeAsync(1100)
  expect(clicked).toEqual([S + '/result'])
  await vi.advanceTimersByTimeAsync(5000)
  expect(clicked).toHaveLength(1)
})

test('an error that is real stays', async () => {
  await reopen(page(1))
  vi.useFakeTimers()
  over['POST /scans/s1/pages'] = [502, { error: 'x' }]
  btn('Scan another page').click()
  await vi.advanceTimersByTimeAsync(5000)
  expect(q('[role=alert]').textContent).toBe("Couldn't reach the scanner. Check it's on.")
  expect(calls('GET', '/scans/s1')).toHaveLength(2) // opening, and one look after the error
})

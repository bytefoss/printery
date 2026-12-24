import { beforeEach, expect, test, vi } from 'vitest'
import src from '../public/sw.js?raw'

const origin = 'https://print.test'
type Handler = (e: any) => void

// A minimal CacheStorage: name -> url -> response
class Store {
  all = new Map<string, Map<string, Response>>()
  full = false
  key = (k: string | { url: string }) => new URL(typeof k === 'string' ? k : k.url, origin).href
  open = async (name: string) => {
    if (!this.all.has(name)) this.all.set(name, new Map())
    const m = this.all.get(name)!
    return {
      put: async (k: any, v: Response) => {
        if (this.full) throw new Error('QuotaExceededError')
        m.set(this.key(k), v)
      },
      match: async (k: any) => m.get(this.key(k))?.clone(),
      keys: async () => [...m.keys()].map((url) => ({ url })),
      delete: async (k: any) => m.delete(this.key(k)),
    }
  }
  keys = async () => [...this.all.keys()]
  delete = async (name: string) => this.all.delete(name)
}

let store: Store
let net: ReturnType<typeof vi.fn>
let on: Record<string, Handler>
beforeEach(() => {
  store = new Store()
  net = vi.fn(async () => page('fresh'))
  on = {}
  const self = {
    location: new URL(origin + '/sw.js?v=index-2.js'), skipWaiting: vi.fn(), clients: { claim: vi.fn(async () => {}) },
    addEventListener: (n: string, f: Handler) => { on[n] = f },
  }
  new Function('self', 'caches', 'fetch', src)(self, store, net)
})
const page = (body: string, init: ResponseInit = {}) => new Response(body, { headers: { 'Content-Type': 'text/html; charset=utf-8' }, ...init })
const cached = async (url: string) => (await (await store.open('printery-shell-index-2.js')).match(url))?.text()

// Runs a fetch event; undefined when the worker leaves the request to the browser.
async function request(path: string, over: Record<string, unknown> = {}): Promise<Response | undefined> {
  let answer: Promise<Response> | undefined
  const waits: Promise<unknown>[] = []
  on.fetch({
    request: { url: origin + path, method: 'GET', mode: 'cors', ...over },
    respondWith: (p: Promise<Response>) => { answer = p }, waitUntil: (p: Promise<unknown>) => waits.push(p),
  })
  const r = await answer
  await Promise.all(waits)
  return r
}
const lifecycle = async (name: string) => {
  const waits: Promise<unknown>[] = []
  on[name]({ waitUntil: (p: Promise<unknown>) => waits.push(p) })
  await Promise.all(waits)
}
const nav = (path = '/') => request(path, { mode: 'navigate' })

test('a page comes from the network and is kept for when the network fails', async () => {
  expect(await (await nav())!.text()).toBe('fresh')
  net.mockRejectedValue(new TypeError('offline'))
  expect(await (await nav('/printers/1'))!.text()).toBe('fresh')
})

test('offline without a stored page fails like the network does', async () => {
  net.mockRejectedValue(new TypeError('offline'))
  await expect(nav()).rejects.toThrow('offline')
})

test('error pages, redirected pages and other files are not stored', async () => {
  const login = page('tunnel login')
  Object.defineProperty(login, 'redirected', { value: true })
  for (const r of [page('bad gateway', { status: 502 }), login, new Response('png', { headers: { 'Content-Type': 'image/png' } })]) {
    net.mockResolvedValueOnce(r)
    expect(await nav()).toBe(r)
    expect(await cached('/')).toBeUndefined()
  }
})

test('a full storage does not break loading', async () => {
  store.full = true
  expect(await (await nav())!.text()).toBe('fresh')
  expect(await (await request('/assets/x.js'))!.text()).toBe('fresh')
})

test('assets are fetched once', async () => {
  net.mockResolvedValueOnce(new Response('gone', { status: 404 }))
  expect((await request('/assets/x.js'))!.status).toBe(404)
  net.mockResolvedValue(new Response('code'))
  expect(await (await request('/assets/x.js'))!.text()).toBe('code')
  expect(await (await request('/assets/x.js'))!.text()).toBe('code')
  expect(net).toHaveBeenCalledTimes(2)
})

test('the API and everything but GET are left alone', async () => {
  expect(await request('/api/v1/me')).toBeUndefined()
  expect(await nav('/api/v1/openapi.json')).toBeUndefined()
  expect(await nav('/healthz')).toBeUndefined()
  expect(await request('/', { method: 'POST', mode: 'navigate' })).toBeUndefined()
  expect(await request('/assets/x.js', { method: 'POST' })).toBeUndefined()
  expect(net).not.toHaveBeenCalled()
})

test('install stores the page and its assets, so the next start works offline', async () => {
  net.mockImplementation(async (u: string) =>
    u === '/' ? page('<script src="/assets/index-2.js"></script><link href="/assets/index-2.css">') : new Response('asset ' + u))
  await lifecycle('install')
  expect(await cached('/')).toContain('index-2.js')
  expect(await cached('/assets/index-2.js')).toBe('asset /assets/index-2.js')
  expect(await cached('/assets/index-2.css')).toBe('asset /assets/index-2.css')
})

test('install succeeds when the page cannot be fetched', async () => {
  net.mockRejectedValue(new TypeError('offline'))
  await lifecycle('install')
})

test('activate drops older shells and keeps the current one and shared files', async () => {
  for (const n of ['op-shell-index-1.js', 'op-share', 'printery-shell-index-1.js', 'printery-shell-index-2.js', 'printery-share']) await store.open(n)
  await lifecycle('activate')
  expect(await store.keys()).toEqual(['printery-shell-index-2.js', 'printery-share'])
})

const shared = (name: string, type: string) => Object.assign(new Blob([name], { type }), { name })
const share = async (files: unknown[]) => {
  const r = await request('/share-target', { method: 'POST', mode: 'navigate', formData: async () => ({ getAll: (k: string) => (k === 'files' ? files : []) }) })
  return [r!.status, r!.headers.get('Location')]
}
const stash = async () => (await (await store.open('printery-share')).keys()).map((k) => k.url)

test('shared files replace an older stash and open the Print page', async () => {
  const old = await store.open('printery-share')
  for (const i of [0, 1, 2]) await old.put(`/share/${i}`, new Response('old'))
  expect(await share([shared('Brief é.pdf', 'application/pdf'), shared('b.odd', '')])).toEqual([303, origin + '/#/print'])
  expect(await stash()).toEqual([origin + '/share/0', origin + '/share/1'])
  const first = (await (await store.open('printery-share')).match('/share/0'))!
  expect(first.headers.get('Content-Type')).toBe('application/pdf')
  expect(decodeURIComponent(first.headers.get('X-Name')!)).toBe('Brief é.pdf')
  expect(Date.now() - Number(first.headers.get('X-Time'))).toBeLessThan(10_000)
  expect(net).not.toHaveBeenCalled()
})

test('a share without files, or one that does not fit, says so and leaves nothing behind', async () => {
  const failed = [303, origin + '/#/print?share=failed']
  expect(await share([])).toEqual(failed)
  expect(await share(['just text'])).toEqual(failed)
  expect(await share([shared('', '')])).toEqual(failed) // an empty file field
  store.full = true
  expect(await share([shared('a.pdf', 'application/pdf')])).toEqual(failed)
  expect(await stash()).toEqual([])
})

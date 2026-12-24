import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { get } from 'svelte/store'
import { ApiError, request, unauthorized } from './api'

const reply = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status, headers })

beforeEach(() => {
  location.hash = ''
})
afterEach(() => vi.unstubAllGlobals())

test('sends csrf header', async () => {
  const f = vi.fn().mockResolvedValue(reply(200, { ok: 1 }))
  vi.stubGlobal('fetch', f)
  await request('POST', '/x', { a: 1 })
  const init = f.mock.calls[0][1]
  expect(new Headers(init.headers).get('X-Requested-With')).toBe('printery')
  expect(init.credentials).toBe('same-origin')
  expect(f.mock.calls[0][0]).toBe('/api/v1/x')
  expect(init.body).toBe('{"a":1}')
})

test('409 setup required redirects', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(409, { error: 'setup required' })))
  await expect(request('GET', '/me')).rejects.toBeInstanceOf(ApiError)
  expect(location.hash).toBe('#/setup')
})

test('401 redirects to login', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(401, { error: 'unauthorized' })))
  await expect(request('GET', '/me')).rejects.toBeInstanceOf(ApiError)
  expect(location.hash).toBe('#/login')
})

test('throws ApiError with message', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(400, { error: 'bad' }, { 'Retry-After': '7' })))
  const e = (await request('GET', '/x').catch((e) => e)) as ApiError
  expect(e).toBeInstanceOf(ApiError)
  expect(e.status).toBe(400)
  expect(e.message).toBe('bad')
  expect(e.retryAfter).toBe(7)
})

test('409 with another message does not redirect', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(409, { error: 'printer name already exists' })))
  const e = (await request('POST', '/printers').catch((e) => e)) as ApiError
  expect(e).toBeInstanceOf(ApiError)
  expect(e.status).toBe(409)
  expect(location.hash).toBe('')
})

test('401 signals unauthorized except for /auth/login', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(401, { error: 'nope' })))
  const before = get(unauthorized)
  await request('POST', '/auth/login', {}).catch(() => {})
  expect(get(unauthorized)).toBe(before)
  expect(location.hash).toBe('')
  await request('GET', '/me').catch(() => {})
  expect(get(unauthorized)).toBe(before + 1)
})

test('non-JSON 2xx throws ApiError; 204 resolves', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('<html>', { status: 200 })))
  const e = (await request('GET', '/x').catch((e) => e)) as ApiError
  expect(e).toBeInstanceOf(ApiError)
  expect(e.message).toBe('unexpected response from server')
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(204, null)))
  await expect(request('POST', '/auth/logout')).resolves.toBeUndefined()
})

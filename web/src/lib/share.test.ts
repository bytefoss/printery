import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { hasShared, takeShared } from './share'

let stash: Map<string, Response>
beforeEach(() => {
  stash = new Map()
  vi.stubGlobal('caches', {
    open: async () => ({
      keys: async () => [...stash.keys()].map((url) => ({ url })),
      match: async (k: { url: string }) => stash.get(k.url)?.clone(),
    }),
    delete: async () => { stash.clear(); return true },
  })
})
afterEach(() => vi.unstubAllGlobals())
const put = (i: number, name: string, type: string, age = 0) =>
  stash.set(`https://print.test/share/${i}`, new Response(name, {
    headers: { 'Content-Type': type, 'X-Name': encodeURIComponent(name), 'X-Time': String(Date.now() - age) },
  }))
const hour = 3_600_000

test('shared files come back once, in order, with name and type', async () => {
  put(10, 'last.png', 'image/png')
  put(2, 'Zweite Übung.pdf', 'application/pdf')
  put(0, 'first.txt', 'text/plain')
  expect(await hasShared()).toBe(true)
  expect((await takeShared()).map((f) => [f.name, f.type])).toEqual([
    ['first.txt', 'text/plain'], ['Zweite Übung.pdf', 'application/pdf'], ['last.png', 'image/png'],
  ])
  expect(await hasShared()).toBe(false)
  expect(await takeShared()).toEqual([])
})

test('files shared more than an hour ago are dropped', async () => {
  put(0, 'old.pdf', 'application/pdf', hour + 1000)
  expect(await hasShared()).toBe(false)
  expect(await takeShared()).toEqual([])
  expect(stash.size).toBe(0)
})

test('without a cache (plain HTTP) nothing is waiting', async () => {
  vi.stubGlobal('caches', undefined)
  expect(await hasShared()).toBe(false)
  expect(await takeShared()).toEqual([])
})

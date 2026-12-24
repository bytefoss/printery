import { afterEach, expect, test, vi } from 'vitest'
import { connect, merge, type Job } from './jobsStream'

const j = (id: number, state = 'queued'): Job => ({ id, state }) as Job

test('jobsStream merges updates by id', () => {
  let l = merge([], j(1))
  l = merge(l, j(3))
  l = merge(l, j(2))
  expect(l.map((x) => x.id)).toEqual([3, 2, 1]) // newest first
  l = merge(l, j(2, 'printing'))
  expect(l.map((x) => x.id)).toEqual([3, 2, 1]) // no duplicate
  expect(l[1].state).toBe('printing')
})

class FakeES {
  static last: FakeES
  static count = 0
  listeners: Record<string, (e: unknown) => void> = {}
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  readyState = 0
  constructor(public url: string) { FakeES.last = this; FakeES.count++ }
  addEventListener(n: string, f: (e: unknown) => void) { this.listeners[n] = f }
  close() { this.closed = true }
}
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

test('connect delivers job events and refetches on every open', () => {
  vi.stubGlobal('EventSource', FakeES)
  const onJob = vi.fn()
  const onReconnect = vi.fn()
  const stop = connect(onJob, onReconnect)
  const es = FakeES.last
  expect(es.url).toBe('/api/v1/jobs/events')
  es.onopen!()
  expect(onReconnect).toHaveBeenCalledTimes(1) // closes the gap since the initial fetch
  es.listeners.job({ data: JSON.stringify(j(7)) })
  expect(onJob).toHaveBeenCalledWith(j(7))
  es.onerror!() // still connecting: the browser retries by itself
  es.onopen!()
  expect(onReconnect).toHaveBeenCalledTimes(2)
  stop()
  expect(es.closed).toBe(true)
})

test('a closed stream is reopened with backoff, and unmount cancels the retry', () => {
  vi.useFakeTimers()
  vi.stubGlobal('EventSource', FakeES)
  FakeES.count = 0
  const onReconnect = vi.fn()
  const stop = connect(vi.fn(), onReconnect)
  FakeES.last.readyState = 2
  FakeES.last.onerror!()
  vi.advanceTimersByTime(1999)
  expect(FakeES.count).toBe(1)
  vi.advanceTimersByTime(1)
  expect(FakeES.count).toBe(2)
  expect(onReconnect).toHaveBeenCalledTimes(1)
  FakeES.last.readyState = 2
  FakeES.last.onerror!() // second failure waits 4s
  vi.advanceTimersByTime(3999)
  expect(FakeES.count).toBe(2)
  stop()
  vi.advanceTimersByTime(60000)
  expect(FakeES.count).toBe(2)
})

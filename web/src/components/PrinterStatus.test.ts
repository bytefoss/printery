import { afterEach, expect, test } from 'vitest'
import { mount, unmount } from 'svelte'
import PrinterStatus, { type Status } from './PrinterStatus.svelte'

let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})
const show = (status: Status) => { app = mount(PrinterStatus, { target: document.body, props: { status } }) }

test('shows state, reasons and ink', () => {
  show({ state: 'idle', reasons: [{ code: 'toner-low', label: 'Ink or toner low', severity: 'warning' }], markers: [{ name: 'Black', level: 20, color: '#000000' }] })
  const t = document.body.textContent!
  expect(t).toContain('Idle')
  expect(t).toContain('Ink or toner low')
  const m = document.body.querySelector('meter')!
  expect(m.getAttribute('aria-label')).toBe('Black 20%')
  expect(m.getAttribute('value')).toBe('20')
  expect(t).toContain('Black 20%')
})

test('offline', () => {
  show({ state: 'offline', reasons: [], markers: [] })
  expect(document.body.textContent).toContain('Offline')
  expect(document.body.querySelector('meter')).toBeNull()
})

test('level -1 shows unknown', () => {
  show({ state: 'printing', reasons: [], markers: [{ name: 'Cyan', level: -1, color: '#00ffff' }] })
  expect(document.body.textContent).toContain('Printing')
  expect(document.body.textContent).toContain('Cyan: level unknown')
  expect(document.body.querySelector('meter')).toBeNull()
})

test('errors are marked as errors', () => {
  show({ state: 'stopped', reasons: [{ code: 'media-empty', label: 'Out of paper', severity: 'error' }], markers: [] })
  expect(document.body.querySelector('.reason.error')?.textContent).toContain('Out of paper')
})

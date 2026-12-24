import { afterEach, expect, test } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import PrintOptions from './PrintOptions.svelte'

const caps = {
  make_model: 'Acme', sides: ['one-sided', 'two-sided-long-edge'], color_modes: ['color', 'monochrome'],
  media: ['iso_a4_210x297mm', 'na_letter_8.5x11in'], media_default: 'iso_a4_210x297mm', max_copies: 99,
  number_up: [1], qualities: [], orientations: [], fit_to_page: false, collate: false,
}
let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})
const show = (capabilities: object, pages: number | { name: string; pages: number }[] = 3, value = {}) => {
  app = mount(PrintOptions, { target: document.body, props: { capabilities, pages, value } })
  return document.body
}

test('hides duplex when printer is simplex', () => {
  const b = show({ ...caps, sides: ['one-sided'] })
  expect(b.textContent).not.toContain('Two-sided')
  expect(b.querySelector('select#sides')).toBeNull()
})

test('shows duplex with readable labels, and A4 for media', () => {
  const b = show(caps)
  expect(b.textContent).toContain('Two-sided (long edge)')
  expect(b.textContent).toContain('A4')
  expect(b.textContent).toContain('Letter')
})

test('shows color choice only when both modes', () => {
  expect(show(caps).textContent).toContain('Black & white')
  unmount(app!)
  document.body.innerHTML = ''
  expect(show({ ...caps, color_modes: ['monochrome'] }).textContent).not.toContain('Black & white')
})

test('flags bad page range', async () => {
  const b = show(caps)
  const input = b.querySelector('#page-ranges') as HTMLInputElement
  input.value = '1-999'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(b.querySelector('[role=alert]')?.textContent).toContain('past the end')
})

test('range error names the file when several are chosen', async () => {
  const b = show(caps, [{ name: 'a.pdf', pages: 9 }, { name: 'report.pdf', pages: 3 }])
  const input = b.querySelector('#page-ranges') as HTMLInputElement
  input.value = '5'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(b.querySelector('[role=alert]')?.textContent).toBe('Page 5 is past the end of report.pdf (3 pages)')
})

test('copies only when the printer takes more than one', () => {
  expect(show(caps).querySelector('#copies')).toBeTruthy()
  unmount(app!)
  document.body.innerHTML = ''
  expect(show({ ...caps, max_copies: 1 }).querySelector('#copies')).toBeNull()
})

test('copies field is not rewritten while typing', async () => {
  const b = show(caps)
  const c = b.querySelector('#copies') as HTMLInputElement
  c.value = ''
  c.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(c.value).toBe('') // clearing does not re-insert 1
  c.value = '3'
  c.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(c.value).toBe('3')
})

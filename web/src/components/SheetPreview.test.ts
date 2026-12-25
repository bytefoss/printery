import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'
import { fromStore, writable } from 'svelte/store'
import SheetPreview from './SheetPreview.svelte'
import { loadPdf } from '../lib/pdf'
import type { Uploaded } from '../lib/api'
import type { Capabilities, Options } from '../lib/jobsStream'

vi.mock('../lib/pdf', () => ({ loadPdf: vi.fn() }))

const A4 = { w: 595, h: 842 }
const makeDoc = (pages: number) => ({
  pages,
  size: vi.fn(async (_page: number) => A4),
  render: vi.fn(async (_page: number, _canvas: HTMLCanvasElement, _width: number) => {}),
  destroy: vi.fn(),
})
const pdf = (over: Partial<Uploaded> = {}): Uploaded => ({ id: 'f1', name: 'a.pdf', kind: 'pdf', pages: 5, size: 1000, ...over })
const caps: Capabilities = { media_default: 'iso_a4_210x297mm' }
const errorText = "Couldn't show a preview. You can still print."

let app: ReturnType<typeof mount> | undefined
let set: (patch: { files?: Uploaded[]; options?: Options }) => void
beforeEach(() => { vi.mocked(loadPdf).mockReset() })
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})
function show(files: Uploaded[], options: Options = {}, doc = makeDoc(files[0].pages)) {
  if (!vi.mocked(loadPdf).getMockImplementation()) vi.mocked(loadPdf).mockResolvedValue(doc)
  const store = writable({ files, options })
  const now = fromStore(store)
  set = (patch) => store.update((p) => ({ ...p, ...patch }))
  app = mount(SheetPreview, {
    target: document.body,
    props: { get files() { return now.current.files }, get options() { return now.current.options }, capabilities: caps },
  })
  flushSync()
  return doc
}
const text = () => document.body.textContent!.replace(/\s+/g, ' ')
const sees = (t: string) => vi.waitFor(() => expect(text()).toContain(t))
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement
const sheet = () => document.body.querySelector<HTMLElement>('[role="img"]')!
const drawn = (doc: ReturnType<typeof makeDoc>) => doc.render.mock.calls.map((c) => c[0])
const settle = () => new Promise((r) => setTimeout(r, 30))

test('five pages, two per sheet', async () => {
  const doc = show([pdf()], { number_up: 2 })
  await sees('Sheet 1 of 3')
  expect(loadPdf).toHaveBeenCalledWith('/api/v1/files/f1/content')
  expect(text()).not.toContain('front')
  expect(text()).toContain('5 pages on 3 sheets')
  expect(text()).toContain('The printer may shift or scale pages slightly.')
  expect(sheet().getAttribute('aria-label')).toBe('Sheet 1 of 3')
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 2]))
  expect(btn('Previous').disabled).toBe(true)
})

test('two-sided sheets have a front and a back', async () => {
  show([pdf()], { sides: 'two-sided-long-edge', copies: 2 })
  await sees('Sheet 1 of 3, front')
  expect(text()).toContain('5 pages on 3 sheets, 2 copies: 6 sheets')
  btn('Next').click()
  await sees('Sheet 1 of 3, back')
  for (let i = 0; i < 3; i++) { btn('Next').click(); flushSync() }
  await sees('Sheet 3 of 3, front')
  expect(btn('Next').disabled).toBe(true)
})

test('only the side on screen is drawn, also in a long file', async () => {
  const doc = show([pdf({ pages: 500 })], { number_up: 2 })
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 2]))
  btn('Next').click()
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 2, 3, 4]))
  await settle()
  expect(drawn(doc)).toEqual([1, 2, 3, 4])
  expect(doc.size.mock.calls.length).toBeLessThanOrEqual(52)
})

test('a page past the first 50 is placed by its own size', async () => {
  const doc = makeDoc(60)
  doc.size.mockImplementation(async (n) => (n === 60 ? { w: 842, h: 595 } : A4))
  show([pdf({ pages: 60 })], { page_ranges: '60' }, doc)
  await vi.waitFor(() => expect(drawn(doc)).toEqual([60]))
  expect(Number(sheet().style.getPropertyValue('--ratio'))).toBeGreaterThan(1)
})

test('a page past the first 50 that is too big itself is shrunk to the paper', async () => {
  const doc = makeDoc(60)
  doc.size.mockImplementation(async (n) => (n === 60 ? { w: 842, h: 1191 } : A4))
  show([pdf({ pages: 60 })], { page_ranges: '60' }, doc)
  await vi.waitFor(() => expect(drawn(doc)).toEqual([60]))
  expect(parseFloat(sheet().querySelector('canvas')!.style.width)).toBeCloseTo(100, 0)
})

test.each(['size', 'render'] as const)('a page that fails to %s only spoils its own side', async (step) => {
  const doc = makeDoc(5)
  const bad = async (n: number) => { if (n === 1) throw new Error('bad page') }
  if (step === 'size') doc.size.mockImplementation(async (n) => { await bad(n); return A4 })
  else doc.render.mockImplementation(bad)
  show([pdf()], {}, doc)
  await sees(errorText)
  expect(sheet()).toBeNull()
  btn('Next').click()
  await vi.waitFor(() => expect(drawn(doc).at(-1)).toBe(2))
  expect(text()).toContain('Sheet 2 of 5')
  expect(text()).not.toContain(errorText)
  btn('Previous').click()
  await sees(errorText)
  set({ options: { page_ranges: '3-4' } })
  await vi.waitFor(() => expect(drawn(doc).at(-1)).toBe(3))
  expect(text()).not.toContain(errorText)
  set({ options: { number_up: 4 } })
  await sees(errorText)
  await settle()
  expect(doc[step].mock.calls.filter((c) => c[0] === 1)).toHaveLength(1) // not tried again and again
})

test('fewer sides after an option change shows the last one', async () => {
  const doc = show([pdf()])
  await sees('Sheet 1 of 5')
  for (let i = 0; i < 4; i++) { btn('Next').click(); flushSync() }
  await sees('Sheet 5 of 5')
  set({ options: { number_up: 4 } })
  await sees('Sheet 2 of 2')
  btn('Previous').click()
  await sees('Sheet 1 of 2')
  await vi.waitFor(() => expect(drawn(doc).slice(-4)).toEqual([1, 2, 3, 4]))
})

test('changing options while a page draws never shares a canvas and ends on the last choice', async () => {
  const doc = makeDoc(8)
  const busy = new Set<HTMLCanvasElement>()
  let clash = false
  let most = 0
  doc.render.mockImplementation(async (_, canvas) => {
    clash ||= busy.has(canvas)
    busy.add(canvas)
    most = Math.max(most, busy.size)
    await new Promise((r) => setTimeout(r, 100))
    busy.delete(canvas)
  })
  show([pdf({ pages: 8 })], {}, doc)
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1]))
  set({ options: { number_up: 4 } })
  flushSync()
  set({ options: { page_ranges: '7-8', number_up: 2 } })
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 7, 8]))
  await new Promise((r) => setTimeout(r, 150))
  expect(clash).toBe(false)
  expect(most).toBe(1)
  expect(drawn(doc)).toEqual([1, 7, 8])
  expect([...sheet().querySelectorAll('canvas')]).toEqual(doc.render.mock.calls.slice(-2).map((c) => c[1]))
  expect(text()).not.toContain(errorText)
})

test('pages of a side that was left are not started', async () => {
  const doc = makeDoc(8)
  let finish = () => {}
  doc.render.mockImplementationOnce(() => new Promise((r) => { finish = r }))
  show([pdf({ pages: 8 })], { number_up: 4 }, doc)
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1]))
  btn('Next').click()
  await sees('Sheet 2 of 2')
  finish()
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 5, 6, 7, 8]))
})

test('copies and black and white draw nothing again', async () => {
  const doc = show([pdf()])
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1]))
  expect(sheet().classList.contains('gray')).toBe(false)
  set({ options: { copies: 3, color_mode: 'monochrome' } })
  await sees('3 copies: 15 sheets')
  expect(sheet().classList.contains('gray')).toBe(true)
  await settle()
  expect(drawn(doc)).toEqual([1])
})

test('a turned page keeps its own shape before turning', async () => {
  const doc = makeDoc(2)
  doc.size.mockResolvedValue({ w: 842, h: 595 })
  show([pdf({ pages: 2 })], { number_up: 2 }, doc)
  await vi.waitFor(() => expect(drawn(doc)).toEqual([1, 2]))
  const c = sheet().querySelector('canvas')!
  const ratio = Number(sheet().style.getPropertyValue('--ratio'))
  expect(c.style.transform).toBe('rotate(90deg)')
  expect((parseFloat(c.style.width) / parseFloat(c.style.height)) * ratio).toBeCloseTo(842 / 595, 2)
  // the canvas is drawn as wide as it is shown; jsdom has no layout, so the sheet counts as 560 px
  expect(doc.render.mock.calls[0][2]).toBeCloseTo((parseFloat(c.style.width) / 100) * 560, 1)
})

test('a photo is an img on one sheet, without pdf.js', async () => {
  show([pdf({ kind: 'png', name: 'a.png', pages: 1 })], { number_up: 4, orientation: 4 })
  const img = document.body.querySelector('img')!
  expect(img.getAttribute('src')).toBe('/api/v1/files/f1/content')
  Object.defineProperties(img, { naturalWidth: { value: 400 }, naturalHeight: { value: 300 } })
  img.dispatchEvent(new Event('load'))
  await sees('Sheet 1 of 1')
  expect(text()).toContain('1 page on 1 sheet')
  expect(text()).not.toContain('Pages are turned')
  expect(loadPdf).not.toHaveBeenCalled()
})

test('a photo that does not load shows the error', async () => {
  show([pdf({ kind: 'jpeg', pages: 1 })])
  document.body.querySelector('img')!.dispatchEvent(new Event('error'))
  await sees(errorText)
})

test.each(['pdf', 'png'])('a large %s waits for a click, for that file only', async (kind) => {
  const size = 11 * 1024 * 1024
  show([pdf({ kind, size }), pdf({ id: 'f2', kind, size })])
  await sees('Show preview')
  expect(loadPdf).not.toHaveBeenCalled()
  expect(document.body.querySelector('img')).toBeNull()
  btn('Show preview').click()
  await vi.waitFor(() => expect(btn('Show preview')).toBeUndefined())
  if (kind === 'pdf') await sees('Sheet 1 of 5')
  else expect(document.body.querySelector('img')).not.toBeNull()
  choose('f2')
  await sees('Show preview')
})

const choose = (id: string) => {
  const s = document.body.querySelector('select')!
  s.value = id
  s.dispatchEvent(new Event('change', { bubbles: true }))
}

test('a failing load shows the error, another file still works', async () => {
  vi.mocked(loadPdf).mockRejectedValueOnce(new Error('bad')).mockResolvedValue(makeDoc(5))
  show([pdf(), pdf({ id: 'f2' })])
  await sees(errorText)
  choose('f2')
  await sees('Sheet 1 of 5')
  expect(text()).not.toContain(errorText)
})

test('the File list switches files and lets go of the first', async () => {
  const docs = [makeDoc(5), makeDoc(2)]
  vi.mocked(loadPdf).mockImplementation(async (url) => docs[url.includes('f2') ? 1 : 0])
  show([pdf(), pdf({ id: 'f2', name: 'b.pdf', pages: 2 })])
  await sees('Sheet 1 of 5')
  btn('Next').click()
  await sees('Sheet 2 of 5')
  const label = document.body.querySelector('label')!
  expect(label.textContent).toBe('File')
  expect(label.htmlFor).toBe(document.body.querySelector('select')!.id)
  choose('f2')
  await sees('Sheet 1 of 2')
  expect(docs[0].destroy).toHaveBeenCalledTimes(1)
  expect(docs[1].destroy).not.toHaveBeenCalled()
})

test('switching while a page draws shows no error and draws the new file', async () => {
  const docs = [makeDoc(5), makeDoc(2)]
  let stop = (_: Error) => {}
  docs[0].render.mockImplementation(() => new Promise((_, reject) => { stop = reject }))
  docs[0].destroy.mockImplementation(() => stop(new Error('cancelled')))
  vi.mocked(loadPdf).mockImplementation(async (url) => docs[url.includes('f2') ? 1 : 0])
  show([pdf(), pdf({ id: 'f2', pages: 2 })])
  await vi.waitFor(() => expect(drawn(docs[0])).toEqual([1]))
  choose('f2')
  await vi.waitFor(() => expect(drawn(docs[1])).toEqual([1]))
  expect(text()).not.toContain(errorText)
})

test('files that come and go: the chosen one stays, else the first', async () => {
  const [a, b, c] = ['f1', 'f2', 'f3'].map((id) => pdf({ id }))
  show([a, b])
  await sees('Sheet 1 of 5')
  expect(loadPdf).toHaveBeenCalledTimes(1)
  choose('f2')
  await vi.waitFor(() => expect(loadPdf).toHaveBeenCalledTimes(2))
  set({ files: [b, c] })
  await settle()
  expect(loadPdf).toHaveBeenCalledTimes(2)
  set({ files: [c] })
  await vi.waitFor(() => expect(loadPdf).toHaveBeenLastCalledWith('/api/v1/files/f3/content'))
  expect(document.body.querySelector('select')).toBeNull()
  set({ files: [] })
  await vi.waitFor(() => expect(text().trim()).toBe(''))
})

test('a file that arrives before the shown one does not take its place', async () => {
  show([pdf({ id: 'f2' })])
  await sees('Sheet 1 of 5')
  set({ files: [pdf(), pdf({ id: 'f2' })] })
  await settle()
  expect(document.body.querySelector('select')!.value).toBe('f2')
  expect(loadPdf).toHaveBeenCalledTimes(1)
})

test('leaving destroys the document, also one that is still loading', async () => {
  const doc = show([pdf()])
  await sees('Sheet 1 of 5')
  unmount(app!)
  expect(doc.destroy).toHaveBeenCalledTimes(1)
  const late = makeDoc(5)
  let arrive = (_: typeof late) => {}
  vi.mocked(loadPdf).mockImplementation(() => new Promise((r) => { arrive = r }))
  show([pdf()])
  await vi.waitFor(() => expect(loadPdf).toHaveBeenCalledTimes(2))
  unmount(app!)
  app = undefined
  arrive(late)
  await vi.waitFor(() => expect(late.destroy).toHaveBeenCalledTimes(1))
  expect(late.render).not.toHaveBeenCalled()
})

test('the orientation note shows only when orientation does nothing', async () => {
  const note = 'Pages are turned to fit the paper, so this file prints the same way.'
  show([pdf()], { orientation: 4 })
  await sees(note)
  set({ options: {} })
  await vi.waitFor(() => expect(text()).not.toContain(note))
  set({ options: { orientation: 4, number_up: 2 } })
  await sees('Sheet 1 of 3')
  expect(text()).not.toContain(note)
})

test('a range the file does not have shows what there is, or the error', async () => {
  const doc = show([pdf()], { page_ranges: '4-999999999999' })
  await sees('2 pages on 2 sheets')
  await vi.waitFor(() => expect(drawn(doc)).toEqual([4]))
  for (const bad of ['9', '3-', 'x', '5-2', ',']) {
    set({ options: { page_ranges: bad } })
    await sees(errorText)
    set({ options: { page_ranges: ' 2 - 3 ' } })
    await sees('2 pages on 2 sheets')
    expect(text()).not.toContain(errorText)
  }
})

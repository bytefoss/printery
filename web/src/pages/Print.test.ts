import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import Print from './Print.svelte'
import { route } from '../lib/router'
import { loadPdf } from '../lib/pdf'
import manifest from '../../public/manifest.webmanifest?raw'

vi.mock('../lib/pdf', () => ({ loadPdf: vi.fn(async () => ({
  pages: 3, size: vi.fn(async () => ({ w: 595, h: 842 })), render: vi.fn(async () => {}), destroy: vi.fn(),
})) }))

const reply = (status: number, body?: unknown) => new Response(JSON.stringify(body), { status })
const caps = {
  make_model: 'Acme', sides: ['one-sided'], color_modes: ['color', 'monochrome'], media: ['iso_a4_210x297mm'],
  media_default: 'iso_a4_210x297mm', max_copies: 5, number_up: [1], qualities: [], orientations: [],
  fit_to_page: false, collate: false,
}
const printer = { id: 'p1', name: 'Office', host: 'h', capabilities: caps }

// One XHR per file; the reply depends on the file name.
const replies: Record<string, [number, unknown]> = {
  'good.pdf': [201, [{ id: 'f1', name: 'good.pdf', kind: 'pdf', pages: 3, size: 10 }]],
  'report.pdf': [201, [{ id: 'f2', name: 'report.pdf', kind: 'pdf', pages: 3, size: 10 }]],
  'long.pdf': [201, [{ id: 'f4', name: 'long.pdf', kind: 'pdf', pages: 10, size: 10 }]],
  'bad.pdf': [415, { error: 'bad.pdf: not a PDF, JPEG, PNG or text file' }],
}
class FakeXHR {
  upload: { onprogress: ((e: unknown) => void) | null } = { onprogress: null }
  onload: (() => void) | null = null
  onerror: (() => void) | null = null
  status = 0
  responseText = ''
  headers: Record<string, string> = {}
  withCredentials = false
  open() {}
  setRequestHeader(k: string, v: string) { this.headers[k] = v }
  send(fd: FormData) {
    const [status, body] = replies[(fd.get('file') as File).name]
    this.status = status
    this.responseText = JSON.stringify(body)
    this.upload.onprogress?.({ lengthComputable: true, loaded: 5, total: 10 })
    queueMicrotask(() => this.onload?.())
  }
}

let app: ReturnType<typeof mount> | undefined
let f: ReturnType<typeof vi.fn>
let quota: { limit: number | null; used: number } = { limit: null, used: 0 }
let jobsReply: [number, unknown] = [201, []]
let office = false
let status: unknown = null
beforeEach(() => {
  localStorage.clear()
  vi.mocked(loadPdf).mockClear()
  quota = { limit: null, used: 0 }
  jobsReply = [201, []]
  office = false
  status = null
  location.hash = '#/print'
  vi.stubGlobal('XMLHttpRequest', FakeXHR)
  f = vi.fn(async (url: string, init: RequestInit) => {
    if (url.endsWith('/printers')) return reply(200, [printer])
    if (url.endsWith('/printers/p1')) return reply(200, printer)
    if (url.endsWith('/jobs') && init.method === 'POST') return reply(...jobsReply)
    if (url.endsWith('/printers/p1/status') && status) return reply(200, status)
    if (url.endsWith('/me')) return reply(200, { user: { id: 2, username: 'bob', role: 'user', isGuest: false }, bypassed: false, quota, features: { office } })
    return reply(404, { error: 'nope' })
  })
  vi.stubGlobal('fetch', f)
})
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

async function open(...names: string[]) {
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('select#printer')).toBeTruthy())
  await vi.waitFor(() => expect(document.body.querySelector('select#color_mode')).toBeTruthy())
  add(...names)
}
function add(...names: string[]) {
  const input = document.body.querySelector('input[type=file]') as HTMLInputElement
  Object.defineProperty(input, 'files', { value: names.map((n) => new File(['x'], n)), configurable: true })
  input.dispatchEvent(new Event('change', { bubbles: true }))
}
const printBtn = () => document.body.querySelector('button.print') as HTMLButtonElement

test('upload error is shown per file and the other file can still print', async () => {
  await open('bad.pdf', 'good.pdf')
  await vi.waitFor(() => expect(printBtn().textContent).toContain('Print 1 file · 3 pages'))
  expect(document.body.textContent).toContain('bad.pdf: not a PDF, JPEG, PNG or text file')
  expect(printBtn().disabled).toBe(false)
})

test('range validation names the file and blocks print', async () => {
  await open('report.pdf')
  await vi.waitFor(() => expect(printBtn().textContent).toContain('Print 1 file'))
  const r = document.body.querySelector('#page-ranges') as HTMLInputElement
  r.value = '5'
  r.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(document.body.textContent).toContain('Page 5 is past the end of report.pdf (3 pages)')
  expect(printBtn().disabled).toBe(true)
})

test('print sends saved options minus unsupported ones, then goes to jobs', async () => {
  localStorage.setItem('printery.opts.p1', JSON.stringify({ sides: 'two-sided-long-edge', color_mode: 'monochrome', copies: 9 }))
  await open('good.pdf')
  await vi.waitFor(() => expect(printBtn().disabled).toBe(false))
  expect(printBtn().textContent).toContain('Print 1 file · 3 pages')
  printBtn().click()
  await vi.waitFor(() => expect(location.hash).toBe('#/jobs'))
  const post = f.mock.calls.find((c) => c[1].method === 'POST')!
  expect(post[0]).toBe('/api/v1/jobs')
  expect(JSON.parse(post[1].body)).toEqual({ printer_id: 'p1', file_ids: ['f1'], options: { color_mode: 'monochrome' } })
  expect(localStorage.getItem('printery.printer')).toBe('p1')
})

test('removing a file aborts its upload and shows no error', async () => {
  let aborted = false
  vi.stubGlobal('XMLHttpRequest', class extends FakeXHR {
    send() {} // never finishes
    abort() { aborted = true; this.onabort?.() }
    onabort: (() => void) | null = null
  })
  await open('good.pdf')
  await vi.waitFor(() => expect(document.body.querySelector('progress')).toBeTruthy())
  ;(document.body.querySelector('button[aria-label="Remove good.pdf"]') as HTMLButtonElement).click()
  await tick()
  expect(aborted).toBe(true)
  expect(document.body.querySelector('[role=alert]')).toBeNull()
})

test('file picker is labelled and focusable', async () => {
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('input#files')).toBeTruthy())
  const input = document.body.querySelector('input#files') as HTMLInputElement
  expect(input.disabled).toBe(false)
  expect(input.getAttribute('tabindex')).not.toBe('-1')
  expect(document.body.querySelector('label[for=files]')?.textContent).toContain('Choose files')
})

test('shows pages left when the user has a quota', async () => {
  quota = { limit: 20, used: 5 }
  await open('good.pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain('15 pages left this month'))
})

test('no quota line without a limit', async () => {
  await open('good.pdf')
  await vi.waitFor(() => expect(printBtn().disabled).toBe(false))
  expect(document.body.textContent).not.toContain('left this month')
})

test('quota 403 shows the server message', async () => {
  jobsReply = [403, { error: 'quota exceeded: this would print 3 pages but you have 1 left this month' }]
  await open('good.pdf')
  await vi.waitFor(() => expect(printBtn().disabled).toBe(false))
  printBtn().click()
  await vi.waitFor(() => expect(document.body.querySelector('[role=alert]')?.textContent).toContain('you have 1 left this month'))
  expect(location.hash).toBe('#/print')
})

const preview = () => document.body.querySelector('.sheet-preview')?.textContent?.replace(/\s+/g, ' ')
const previews = (t: string) => vi.waitFor(() => expect(preview()).toContain(t))
const type = (id: string, value: string) => {
  const el = document.body.querySelector('#' + id) as HTMLInputElement
  el.value = value
  el.dispatchEvent(new Event(el.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }))
}

test('the preview follows the options and leaves with the file', async () => {
  await open()
  expect(preview()).toBeUndefined()
  add('good.pdf')
  await previews('Sheet 1 of 3')
  type('page-ranges', '2')
  await previews('Sheet 1 of 1')
  type('page-ranges', '3-')
  type('copies', '2') // the other options still count while a range is half typed
  await previews('1 page on 1 sheet, 2 copies: 2 sheets')
  expect(preview()).toContain('Sheet 1 of 1')
  expect(printBtn().disabled).toBe(true)
  ;(document.body.querySelector('button[aria-label="Remove good.pdf"]') as HTMLButtonElement).click()
  await vi.waitFor(() => expect(preview()).toBeUndefined())
})

test('a second file does not load the preview again, and removing the first moves on', async () => {
  await open('good.pdf')
  await previews('Sheet 1 of 3')
  add('report.pdf')
  await previews('report.pdf')
  await previews('Sheet 1 of 3')
  expect(loadPdf).toHaveBeenCalledTimes(1)
  ;(document.body.querySelector('button[aria-label="Remove good.pdf"]') as HTMLButtonElement).click()
  await vi.waitFor(() => expect(loadPdf).toHaveBeenLastCalledWith('/api/v1/files/f2/content'))
  await previews('Sheet 1 of 3')
})

test('a range typed before the upload that the file does not have shows all pages', async () => {
  await open()
  type('page-ranges', '5-6')
  await tick()
  add('good.pdf')
  await previews('3 pages on 3 sheets')
  expect(preview()).not.toContain('You can still print')
  expect(printBtn().disabled).toBe(true)
})

test('a shorter file added after a good range shows all pages', async () => {
  const doc = await loadPdf('')
  vi.mocked(loadPdf).mockResolvedValueOnce({ ...doc, pages: 10 })
  await open('long.pdf')
  await previews('10 pages on 10 sheets')
  type('page-ranges', '5-6')
  await previews('2 pages on 2 sheets')
  add('good.pdf')
  await previews('10 pages on 10 sheets')
  type('preview-file', 'f1')
  await previews('3 pages on 3 sheets')
  expect(preview()).not.toContain('You can still print')
  expect(printBtn().disabled).toBe(true)
})

test('another printer starts the preview with its own options', async () => {
  const known = f.getMockImplementation()!
  let answer = (_: Response) => {}
  f.mockImplementation(async (url: string, init: RequestInit) => {
    if (url.endsWith('/printers')) return reply(200, [printer, { ...printer, id: 'p2', name: 'Hall' }])
    if (url.endsWith('/printers/p2')) return new Promise((r) => { answer = r })
    return known(url, init)
  })
  localStorage.setItem('printery.opts.p2', JSON.stringify({ copies: 3 }))
  await open('good.pdf')
  await previews('Sheet 1 of 3')
  type('page-ranges', '2')
  await previews('Sheet 1 of 1')
  type('page-ranges', '3-')
  type('printer', 'p2')
  await previews('Sheet 1 of 3') // its options aren't known yet: it would print with its defaults
  answer(reply(200, { ...printer, id: 'p2' }))
  await previews('3 pages on 3 sheets, 3 copies: 9 sheets')
})

test('office files are accepted when the server has the full image', async () => {
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('input[type=file]')).toBeTruthy())
  await vi.waitFor(() => expect(f.mock.calls.some((c) => c[0].endsWith('/me'))).toBe(true))
  await tick()
  expect((document.body.querySelector('input[type=file]') as HTMLInputElement).accept).not.toContain('.docx')
  unmount(app)
  office = true
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect((document.body.querySelector('input[type=file]') as HTMLInputElement).accept).toContain('.docx'))
})

test('warns when the printer has an error', async () => {
  status = { state: 'stopped', reasons: [{ code: 'media-empty', label: 'Out of paper', severity: 'error' }], markers: [] }
  await open('good.pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain('Office: Out of paper'))
  await vi.waitFor(() => expect(printBtn().disabled).toBe(false))
})

test('warns when the printer is offline', async () => {
  status = { state: 'offline', reasons: [], markers: [] }
  await open('good.pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain('Office is offline'))
})

const stashOne = (name: string) => {
  let files = [name]
  vi.stubGlobal('caches', {
    open: async () => ({
      keys: async () => files.map((_, i) => ({ url: `https://print.test/share/${i}` })),
      match: async () => new Response('x', { headers: { 'Content-Type': 'application/pdf', 'X-Name': name, 'X-Time': String(Date.now()) } }),
    }),
    delete: async () => { files = []; return true },
  })
}

test('a file shared from another app is uploaded and listed once', async () => {
  stashOne('good.pdf')
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('.files')?.textContent).toContain('3 pages'))
  expect(document.body.querySelectorAll('.files li')).toHaveLength(1)
  unmount(app)
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('select#color_mode')).toBeTruthy())
  expect(document.body.querySelector('.files')).toBeNull()
})

test('a share that did not arrive is explained', async () => {
  location.hash = '#/print?share=failed'
  dispatchEvent(new Event('hashchange'))
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect(document.body.querySelector('[role=alert]')?.textContent).toBe(
    "The shared file didn't arrive. Try sharing it again, or choose it here."))
  location.hash = '#/print'
  dispatchEvent(new Event('hashchange'))
})

test('a photo taken on the phone is uploaded like a file', async () => {
  replies['good.jpg'] = [201, [{ id: 'f3', name: 'good.jpg', kind: 'image', pages: 1, size: 10 }]]
  await open()
  const label = [...document.body.querySelectorAll('label')].find((l) => l.textContent?.trim() === 'Take photo')!
  const input = document.getElementById(label.htmlFor) as HTMLInputElement
  expect([input.accept, input.getAttribute('capture')]).toEqual(['image/*', 'environment'])
  Object.defineProperty(input, 'files', { value: [new File(['x'], 'good.jpg')], configurable: true })
  input.dispatchEvent(new Event('change', { bubbles: true }))
  await vi.waitFor(() => expect(printBtn().textContent).toContain('Print 1 file · 1 page'))
})

test('the share menu offers the same file types as the Print page', async () => {
  office = true
  await open()
  const input = document.body.querySelector('input#files') as HTMLInputElement
  await vi.waitFor(() => expect(input.accept).toContain('.docx'))
  expect(JSON.parse(manifest).share_target.params.files).toEqual([{ name: 'files', accept: input.accept.split(',') }])
})

test('a link from Devices picks its printer over the last used one', async () => {
  localStorage.setItem('printery.printer', 'p1')
  route.set({ name: 'print', params: { printer: 'p2' } })
  f.mockImplementation(async (url: string) =>
    url.endsWith('/printers') ? reply(200, [printer, { ...printer, id: 'p2', name: 'Hall' }]) : reply(404, { error: 'nope' }))
  app = mount(Print, { target: document.body })
  await vi.waitFor(() => expect((document.body.querySelector('#printer') as HTMLSelectElement)?.value).toBe('p2'))
  route.set({ name: 'print', params: {} })
})

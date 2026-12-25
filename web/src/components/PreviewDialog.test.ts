import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import PreviewDialog from './PreviewDialog.svelte'
import { loadPdf } from '../lib/pdf'

vi.mock('../lib/pdf', () => ({ loadPdf: vi.fn() }))
const doc = { pages: 3, size: vi.fn(async () => ({ w: 595, h: 842 })), render: vi.fn(async () => {}), destroy: vi.fn() }

let app: ReturnType<typeof mount> | undefined
beforeEach(() => {
  vi.mocked(loadPdf).mockReset()
  doc.render.mockClear()
  doc.destroy.mockClear()
})
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})
const show = (kind: string, onclose = () => {}) => {
  app = mount(PreviewDialog, { target: document.body, props: { file: { id: 'f1', name: 'a.pdf', kind, pages: 3 }, onclose } })
}
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement

test('pdf shows page 1 of N and pages through', async () => {
  vi.mocked(loadPdf).mockResolvedValue(doc)
  show('pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain('Page 1 of 3'))
  expect(loadPdf).toHaveBeenCalledWith('/api/v1/files/f1/content')
  expect(doc.render).toHaveBeenLastCalledWith(1, expect.any(HTMLCanvasElement), expect.any(Number))
  expect(btn('Previous').disabled).toBe(true)
  btn('Next').click()
  await vi.waitFor(() => expect(doc.render).toHaveBeenLastCalledWith(2, expect.any(HTMLCanvasElement), expect.any(Number)))
  btn('Next').click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('Page 3 of 3'))
  expect(btn('Next').disabled).toBe(true)
  btn('Previous').click()
  await vi.waitFor(() => expect(doc.render).toHaveBeenLastCalledWith(2, expect.any(HTMLCanvasElement), expect.any(Number)))
})

test('image kinds show an img, no pdf.js', () => {
  show('png')
  expect(document.body.querySelector('img')?.getAttribute('src')).toBe('/api/v1/files/f1/content')
  expect(loadPdf).not.toHaveBeenCalled()
})

test('load error shows a message', async () => {
  vi.mocked(loadPdf).mockRejectedValue(new Error('bad'))
  show('pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain("Couldn't show a preview. You can still print."))
})

test('closing destroys the document', async () => {
  vi.mocked(loadPdf).mockResolvedValue(doc)
  const onclose = vi.fn()
  show('office', onclose)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Page 1 of 3'))
  btn('Close').click()
  await vi.waitFor(() => expect(onclose).toHaveBeenCalled())
  unmount(app!)
  app = undefined
  expect(doc.destroy).toHaveBeenCalled()
})

test('fast paging never renders twice at once', async () => {
  let busy = false
  const slow = {
    pages: 3, size: doc.size, destroy: vi.fn(),
    render: vi.fn(async () => {
      if (busy) throw new Error('Cannot use the same canvas during multiple render() operations')
      busy = true
      await new Promise((r) => setTimeout(r, 20))
      busy = false
    }),
  }
  vi.mocked(loadPdf).mockResolvedValue(slow)
  show('pdf')
  await vi.waitFor(() => expect(document.body.textContent).toContain('Page 1 of 3'))
  btn('Next').click()
  btn('Next').click()
  await vi.waitFor(() => expect(slow.render).toHaveBeenLastCalledWith(3, expect.any(HTMLCanvasElement), expect.any(Number)))
  await new Promise((r) => setTimeout(r, 50))
  expect(document.body.textContent).not.toContain("Couldn't show a preview")
})

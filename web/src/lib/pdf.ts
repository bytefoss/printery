// The only file that touches pdf.js. Both the library and its worker load on the first
// preview, as their own files, so they never weigh on the main bundle.
import type { Size } from './sheets'

export type PdfDoc = {
  pages: number
  size(page: number): Promise<Size> // after the page's own rotation
  render(page: number, canvas: HTMLCanvasElement, cssWidth: number): Promise<void>
  destroy(): void
}

export async function loadPdf(url: string): Promise<PdfDoc> {
  const [pdfjs, worker] = await Promise.all([import('pdfjs-dist'), import('pdfjs-dist/build/pdf.worker.min.mjs?url')])
  pdfjs.GlobalWorkerOptions.workerSrc = worker.default
  const task = pdfjs.getDocument({ url, withCredentials: true })
  const doc = await task.promise
  return {
    pages: doc.numPages,
    async size(n) {
      const v = (await doc.getPage(n)).getViewport({ scale: 1 })
      return { w: v.width, h: v.height }
    },
    async render(n, canvas, cssWidth) {
      const page = await doc.getPage(n)
      const base = page.getViewport({ scale: 1 })
      const ratio = Math.min(window.devicePixelRatio || 1, 2) // sharper on phones, capped to save memory
      const viewport = page.getViewport({ scale: (cssWidth / base.width) * ratio })
      canvas.width = Math.floor(viewport.width)
      canvas.height = Math.floor(viewport.height)
      await page.render({ canvas, viewport }).promise
    },
    destroy: () => void task.destroy(),
  }
}

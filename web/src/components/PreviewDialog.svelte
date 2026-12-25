<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte'
  import { loadPdf, type PdfDoc } from '../lib/pdf'

  let { file, onclose }: { file: { id: string; name: string; kind: string; pages: number }; onclose: () => void } = $props()
  let dlg = $state<HTMLDialogElement>()
  let canvas = $state<HTMLCanvasElement>()
  let doc = $state<PdfDoc | null>(null)
  let page = $state(1)
  let error = $state('')
  let destroyed = false
  const url = $derived(`/api/v1/files/${file.id}/content`)
  const image = $derived(file.kind === 'jpeg' || file.kind === 'png')

  // pdf.js can't render twice into one canvas at once: run one render at a time, always the latest page.
  let drawing = false
  let again = false
  async function draw() {
    if (drawing) { again = true; return }
    drawing = true
    try {
      do {
        again = false
        if (!doc || !canvas) return
        const width = Math.min(canvas.parentElement?.clientWidth || 560, 560)
        canvas.style.width = `${width}px`
        await doc.render(page, canvas, width)
      } while (again)
    } catch {
      error = "Couldn't show a preview. You can still print."
    } finally {
      drawing = false
    }
  }
  onMount(async () => {
    dlg?.showModal()
    if (image) return
    try {
      const d = await loadPdf(url)
      if (destroyed) return d.destroy()
      doc = d
      await tick()
      await draw()
    } catch {
      error = "Couldn't show a preview. You can still print."
    }
  })
  onDestroy(() => {
    destroyed = true
    doc?.destroy()
  })
  const go = async (d: number) => {
    page += d
    await draw()
  }
</script>

<dialog bind:this={dlg} class="preview" aria-labelledby="preview-title" {onclose}>
  <h2 id="preview-title">{file.name}</h2>
  {#if error}
    <p role="alert" class="error">{error}</p>
  {:else if image}
    <img src={url} alt={`Preview of ${file.name}`} />
  {:else}
    <div class="preview-page"><canvas bind:this={canvas} aria-label={`Page ${page} of ${file.name}`}></canvas></div>
    {#if doc}
      <div class="pager">
        <button type="button" class="secondary sm" disabled={page <= 1} onclick={() => go(-1)}>Previous</button>
        <span aria-live="polite">Page {page} of {doc.pages}</span>
        <button type="button" class="secondary sm" disabled={page >= doc.pages} onclick={() => go(1)}>Next</button>
      </div>
    {:else}
      <p class="muted">Loading preview…</p>
    {/if}
  {/if}
  <div class="actions"><button type="button" onclick={() => dlg?.close()}>Close</button></div>
</dialog>

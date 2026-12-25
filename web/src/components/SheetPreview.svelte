<script lang="ts">
  import { tick, untrack } from 'svelte'
  import type { Uploaded } from '../lib/api'
  import type { Capabilities, Options } from '../lib/jobsStream'
  import { loadPdf, type PdfDoc } from '../lib/pdf'
  import { rangeCount } from '../lib/ranges'
  import { isGray, isTooBig, layoutSide, paperSize, sentPages, sheetText, sideCount, type Placed, type Side, type Size } from '../lib/sheets'

  let { files, options, capabilities }: { files: Uploaded[]; options: Options; capabilities: Capabilities | null } = $props()

  let card = $state<HTMLElement>()
  let box = $state<HTMLElement>()
  let chosenId = $state('')
  let approved = $state<string[]>([]) // large files the user asked to see
  let doc = $state.raw<PdfDoc | null>(null)
  let sizes = $state.raw(new Map<number, Size>())
  let failed = $state(false) // the whole file; one page goes in broken
  let broken = $state.raw(new Set<number>()) // pages that can't be read or drawn, not tried again
  let at = $state(0) // the side asked for; an option change can leave fewer
  let ratio = $state(0) // of the last side shown, so the sheet keeps its place while the next one's sizes load

  const file = $derived(files.find((f) => f.id === chosenId) ?? files[0])
  const url = $derived(file && `/api/v1/files/${file.id}/content`)
  const image = $derived(file?.kind === 'jpeg' || file?.kind === 'png')
  const waiting = $derived(file?.size > 10 * 1024 * 1024 && !approved.includes(file.id))

  const pages = $derived(image ? 1 : (doc?.pages ?? 0))
  const chosen = $derived(pagesOf(options.page_ranges ?? '', pages))
  const sides = $derived(sideCount(chosen.length, image, options))
  const n = $derived(Math.max(0, Math.min(at, sides - 1)))
  const shown = $derived(chosen.filter((_, i) => sideCount(i + 1, image, options) === n + 1))
  // shortcut: only the first 50 pages decide "too big", read them all if a big page later in a long file matters
  const deciding = $derived(sentPages(pages, chosen, image, options).slice(0, 50))
  const missing = $derived([...new Set([...deciding, ...shown])].filter((p) => !sizes.has(p) && !broken.has(p)).join())
  const spoiled = $derived(shown.some((p) => broken.has(p)))
  const side = $derived.by(() => {
    if (!shown.length || missing || spoiled) return null
    const paper = paperSize(options.media || capabilities?.media_default)
    const tooBig = [...deciding, ...shown].some((p) => sizes.has(p) && isTooBig(sizes.get(p)!, paper))
    return layoutSide(n, chosen, sizes, tooBig, paper, image, options)
  })

  const error = $derived(failed || spoiled || (pages > 0 && !chosen.length))
  const twoSided = $derived(!!options.sides?.startsWith('two-sided'))
  const caption = $derived(
    twoSided ? `Sheet ${Math.floor(n / 2) + 1} of ${Math.ceil(sides / 2)}, ${n % 2 ? 'back' : 'front'}` : `Sheet ${n + 1} of ${sides}`,
  )
  const orientationIdle = $derived(!image && !!options.orientation && sideCount(2, image, options) === 2)

  // The range is checked against every file elsewhere; this is the part of it that this file has.
  function pagesOf(ranges: string, count: number): number[] {
    const all = Array.from({ length: count }, (_, i) => i + 1)
    if (!ranges.trim()) return all
    const spans = ranges.split(',').filter((r) => 'count' in rangeCount(r, 0)).map((r) => r.split('-').map(Number))
    return all.filter((p) => spans.some(([lo, hi = lo]) => lo <= p && p <= hi))
  }

  // Fractions of the sheet. A turned page is laid out in its own shape, then turned about its centre.
  function ownShape(p: Placed, sheet: Size): Size {
    const r = sheet.w / sheet.h
    return p.turned ? { w: p.h / r, h: p.w * r } : { w: p.w, h: p.h }
  }
  function place(p: Placed, sheet: Size): string {
    const { w, h } = ownShape(p, sheet)
    const pct = (v: number) => `${v * 100}%`
    return `left: ${pct(p.x + (p.w - w) / 2)}; top: ${pct(p.y + (p.h - h) / 2)}; width: ${pct(w)}; height: ${pct(h)};` +
      (p.turned ? ' transform: rotate(90deg)' : '')
  }

  $effect(() => {
    const src = url
    chosenId = untrack(() => file?.id ?? '') // a file that arrives earlier in the list doesn't take over
    at = 0
    ratio = 0
    failed = false
    sizes = new Map()
    broken = new Set()
    if (!src || image || waiting) return
    let gone = false
    loadPdf(src).then(
      (d) => {
        if (gone) d.destroy()
        else doc = d
      },
      () => { if (!gone) failed = true },
    )
    return () => {
      gone = true
      doc?.destroy()
      doc = null
    }
  })

  $effect(() => {
    const d = doc
    if (!d || !missing) return
    const wanted = missing.split(',').map(Number)
    Promise.allSettled(wanted.map((p) => d.size(p))).then((got) => {
      if (doc !== d) return
      const read = new Map(sizes)
      const bad = new Set(broken)
      got.forEach((g, i) => { g.status === 'fulfilled' ? read.set(wanted[i], g.value) : bad.add(wanted[i]) })
      sizes = read
      broken = bad
    })
  })

  let onPage: Side | null = null // what the canvases are for; side itself can be ahead of them
  $effect(() => {
    onPage = side
    if (side) ratio = side.w / side.h
    draw()
  })

  // pdf.js can't render twice into one canvas at once: one page at a time, always of the latest side.
  let drawing = false
  let again = false
  const drawnAt = new WeakMap<HTMLCanvasElement, number>() // so copies or colour don't draw a page again
  async function draw() {
    if (drawing) { again = true; return }
    drawing = true
    do {
      again = false
      await tick()
      const d = doc
      const now = d && onPage
      if (!now || !box) continue
      const canvases = box.querySelectorAll('canvas')
      for (const [i, p] of now.pages.entries()) {
        if (again || doc !== d || !box) break
        const width = ownShape(p, now).w * (box.clientWidth || 560)
        if (drawnAt.get(canvases[i]) === width) continue
        try {
          await d.render(p.page, canvases[i], width)
          drawnAt.set(canvases[i], width)
        } catch {
          if (doc === d) broken = new Set([...broken, p.page]) // otherwise another file was chosen, which cancels the drawing
        }
      }
    } while (again)
    drawing = false
  }

  function showLarge() {
    approved.push(file.id)
    card?.focus() // the button goes away
  }
</script>

<svelte:window onresize={draw} />

{#if file}
  <section class="card sheet-preview" aria-labelledby="sheet-preview-title" tabindex="-1" bind:this={card}>
    <h2 id="sheet-preview-title">Preview</h2>
    {#if files.length > 1}
      <label for="preview-file">File</label>
      <select id="preview-file" value={file.id} onchange={(e) => { chosenId = e.currentTarget.value }}>
        {#each files as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
      </select>
    {/if}
    {#if waiting}
      <button type="button" class="secondary sm" onclick={showLarge}>Show preview</button>
    {:else}
      {#if error}
        <p role="alert" class="error">Couldn't show a preview. You can still print.</p>
      {:else}
        {#if !ratio}<p class="muted" role="status">Loading preview…</p>{/if}
        <div
          class="sheet" class:gray={isGray(options.color_mode)} role="img" aria-label={caption}
          style:--ratio={ratio} hidden={!ratio} bind:this={box}
        >
          {#if image}
            <img
              src={url} alt="" style={side && place(side.pages[0], side)}
              onload={(e) => {
                const img = e.currentTarget as HTMLImageElement
                sizes = new Map([[1, { w: img.naturalWidth, h: img.naturalHeight }]])
              }}
              onerror={() => { failed = true }}
            />
          {:else if side}
            {#each side.pages as p (p.page)}<canvas style={place(p, side)}></canvas>{/each}
          {/if}
        </div>
      {/if}
      {#if !failed && chosen.length && (ratio || broken.size)}
        <div class="pager">
          <button type="button" class="secondary sm" disabled={n <= 0} onclick={() => { at = n - 1 }}>Previous</button>
          <span aria-live="polite">{caption}</span>
          <button type="button" class="secondary sm" disabled={n >= sides - 1} onclick={() => { at = n + 1 }}>Next</button>
        </div>
        <p class="muted">{sheetText(chosen.length, sides, options)}</p>
        {#if orientationIdle}<p class="muted">Pages are turned to fit the paper, so this file prints the same way.</p>{/if}
        <p class="muted">The printer may shift or scale pages slightly.</p>
      {/if}
    {/if}
  </section>
{/if}

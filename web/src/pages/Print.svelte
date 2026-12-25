<script lang="ts">
  import { onMount } from 'svelte'
  import { ApiError, request, upload, type Uploaded } from '../lib/api'
  import { go, route } from '../lib/router'
  import { takeShared } from '../lib/share'
  import { checkRanges } from '../lib/ranges'
  import { lastPrinter, loadOpts, saveLastPrinter, saveOpts } from '../lib/printPrefs'
  import type { Capabilities, Options } from '../lib/jobsStream'
  import PrintOptions from '../components/PrintOptions.svelte'
  import SheetPreview from '../components/SheetPreview.svelte'
  import Icon from '../components/Icon.svelte'
  import type { Status } from '../components/PrinterStatus.svelte'
  import { loadMe, type Me } from '../lib/me'

  // web/public/manifest.webmanifest lists the same types for the share menu
  const baseAccept = 'application/pdf,image/jpeg,image/png,text/plain,.pdf,.jpg,.jpeg,.png,.txt'
  const officeAccept = ',.doc,.docx,.xls,.xlsx,.ppt,.pptx,.odt,.ods,.odp,.rtf,application/msword,application/rtf,' +
    'application/vnd.ms-excel,application/vnd.ms-powerpoint,application/vnd.oasis.opendocument.text,' +
    'application/vnd.oasis.opendocument.spreadsheet,application/vnd.oasis.opendocument.presentation,' +
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document,' +
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,' +
    'application/vnd.openxmlformats-officedocument.presentationml.presentation'

  type Printer = { id: string; name: string }
  type Item = { key: number; name: string; progress: number; file?: Uploaded; error?: string }

  let printers = $state<Printer[]>([])
  let loaded = $state(false)
  let listError = $state('')
  let printerId = $state('')
  let caps = $state<Capabilities | null>(null)
  let capsError = $state('')
  let capsLoading = $state(false)
  let opts = $state<Options>({})
  let items = $state<Item[]>([])
  let busy = $state(false)
  let submitError = $state('')
  let quota = $state<Me['quota'] | null>(null)
  let office = $state(false)
  let warning = $state('')
  const left = $derived(quota?.limit == null ? null : Math.max(0, quota.limit - quota.used))
  let nextKey = 0
  const uploads = new Map<number, AbortController>() // in-flight uploads, aborted on Remove and unmount
  let capsSeq = 0

  async function loadCaps(id: string) {
    const n = ++capsSeq
    caps = null
    capsError = ''
    capsLoading = true
    opts = {}
    warning = ''
    request<Status>('GET', `/printers/${id}/status`).then((s) => {
      if (n !== capsSeq || !s) return
      const name = printers.find((p) => p.id === id)?.name ?? 'This printer'
      const errs = s.reasons.filter((r) => r.severity === 'error').map((r) => r.label)
      warning = s.state === 'offline' ? `${name} is offline` : errs.length ? `${name}: ${errs.join(', ')}` : ''
    }, () => {}) // a hint only: printing is still allowed
    try {
      const p = await request<{ capabilities: Capabilities | null; defaults?: Options | null }>('GET', `/printers/${id}`)
      if (n !== capsSeq) return
      caps = p.capabilities
      opts = loadOpts(id, caps, p.defaults)
    } catch {
      if (n === capsSeq) capsError = "Couldn't load this printer's options. It will print with its defaults."
    } finally {
      if (n === capsSeq) capsLoading = false
    }
  }
  const pickPrinter = (id: string) => {
    printerId = id
    loadCaps(id)
  }
  async function loadPrinters() {
    listError = ''
    try {
      printers = await request<Printer[]>('GET', '/printers')
      const wanted = $route.params.printer, last = lastPrinter()
      const first = printers.find((p) => p.id === wanted) ?? printers.find((p) => p.id === last) ?? printers[0]
      if (first) pickPrinter(first.id)
    } catch {
      listError = "Couldn't load printers."
    } finally {
      loaded = true
    }
  }
  onMount(() => {
    loadPrinters()
    loadMe().then((m) => {
      quota = m.quota // the line is a hint; the server enforces
      office = !!m.features?.office
    }).catch(() => {})
    takeShared().then(addFileList)
    return () => uploads.forEach((c) => c.abort())
  })

  function addFiles(e: Event) {
    const input = e.currentTarget as HTMLInputElement
    addFileList(Array.from(input.files ?? []))
    input.value = '' // choosing the same file again must fire change
  }
  function addFileList(files: File[]) {
    for (const f of files) {
      items.push({ key: nextKey++, name: f.name, progress: 0 })
      const it = items[items.length - 1] // the reactive proxy
      const ctl = new AbortController()
      uploads.set(it.key, ctl)
      upload(f, (p) => { it.progress = p }, ctl.signal).then(
        (u) => { it.file = u },
        (err) => {
          if (err?.name === 'AbortError') return // removed by the user: not an error
          it.error = err instanceof ApiError ? err.message : "Couldn't upload this file."
        },
      ).finally(() => uploads.delete(it.key))
    }
  }

  function removeItem(key: number) {
    uploads.get(key)?.abort()
    items = items.filter((x) => x.key !== key)
  }

  const ready = $derived(items.filter((i) => i.file))
  const uploading = $derived(items.some((i) => !i.file && !i.error))
  const lengths = $derived(ready.map((i) => ({ name: i.file!.name, pages: i.file!.pages })))
  const checked = $derived(checkRanges(opts.page_ranges ?? '', lengths, opts.copies))
  const rangeBad = $derived('error' in checked)
  let goodRange = $state<string>() // the last valid one: the preview keeps it while another is half typed
  $effect(() => { if (!rangeBad) goodRange = opts.page_ranges })
  // files that came later may not have those pages: then the preview shows them all
  const previewRange = $derived('error' in checkRanges(goodRange ?? '', lengths) ? undefined : goodRange)
  const total = $derived('total' in checked ? checked.total : 0)
  const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`
  const label = $derived(
    uploading ? 'Uploading…'
      : busy ? 'Printing…'
      : ready.length === 0 ? 'Print'
      : `Print ${plural(ready.length, 'file')} · ${plural(total, 'page')}`,
  )

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    submitError = ''
    const options: Options = caps ? { ...opts } : {}
    if (!options.page_ranges?.trim()) delete options.page_ranges
    try {
      await request('POST', '/jobs', { printer_id: printerId, file_ids: ready.map((i) => i.file!.id), options })
      saveLastPrinter(printerId)
      saveOpts(printerId, opts)
      go('jobs') // per-job lp failures arrive there as failed jobs
    } catch (err) {
      const s = err instanceof ApiError ? err.status : 0
      submitError = s === 502 ? "Couldn't reach the printer. Check it's on and on the same network."
        : err instanceof ApiError && s >= 400 && s < 500 ? err.message
        : 'Something went wrong. Try again.'
    } finally {
      busy = false
    }
  }
</script>

<div class="page-head">
  <div>
    <h1>Print</h1>
    <p class="desc">Upload documents and choose how to print them.</p>
  </div>
</div>

{#if listError}
  <p role="alert" class="error">{listError}</p>
  <button onclick={loadPrinters}>Retry</button>
{:else if loaded && printers.length === 0}
  <p>No printers yet. Add one on the <a href="#/printers">Devices</a> tab.</p>
{:else}
  <form onsubmit={submit}>
    {#if $route.params.share === 'failed' && !items.length}
      <p role="alert" class="error">The shared file didn't arrive. Try sharing it again, or choose it here.</p>
    {/if}
    <label for="files" class="drop">
      <span class="icon-box"><Icon name="upload" size={18} /></span>
      <span><strong>Choose files</strong><span class="muted drop-hint">PDF, JPEG, PNG or text{office ? ', or Office documents' : ''}</span></span>
    </label>
    <input
      id="files" class="sr-only" type="file" multiple onchange={addFiles}
      accept={office ? baseAccept + officeAccept : baseAccept}
    />
    <!-- shown on touch screens only: elsewhere it would be a second file picker -->
    <div class="camera">
      <input id="photo" class="sr-only" type="file" accept="image/*" capture="environment" onchange={addFiles} />
      <label for="photo"><Icon name="camera" />Take photo</label>
    </div>
    {#if items.length}
      <ul class="rows files">
        {#each items as it (it.key)}
          <li>
            <Icon name="file" size={18} />
            <div class="grow">
              <strong>{it.file?.name ?? it.name}</strong>
              {#if it.file}
                <div class="muted">{plural(it.file.pages, 'page')}</div>
              {:else if it.error}
                <p role="alert" class="error">{it.error}</p>
              {:else}
                <progress aria-label={`Uploading ${it.name}`} max="1" value={it.progress}></progress>
              {/if}
            </div>
            <button type="button" class="ghost" aria-label={`Remove ${it.name}`} onclick={() => removeItem(it.key)}><Icon name="x" size={18} /></button>
          </li>
        {/each}
      </ul>
    {/if}

    <div class="print-cols">
    <div class="card settings">
    <label for="printer">Printer</label>
    <select id="printer" value={printerId} onchange={(e) => pickPrinter(e.currentTarget.value)}>
      {#each printers as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
    </select>
    {#if warning}<p class="error printer-warning" role="status"><Icon name="alert" size={14} /> {warning}</p>{/if}

    {#if capsError}
      <p class="muted" role="status">{capsError}</p>
    {:else if capsLoading}
      <p class="muted">Loading options…</p>
    {:else if caps}
      <PrintOptions capabilities={caps} pages={lengths} bind:value={opts} />
    {:else if printerId}
      <p class="muted" role="status">Couldn't read this printer's options. It will print with its defaults.</p>
    {/if}

    </div>
    <!-- without known options it prints with the printer's defaults, see submit -->
    <SheetPreview files={ready.map((i) => i.file!)} options={caps ? { ...opts, page_ranges: previewRange } : {}} capabilities={caps} />
    </div>

    {#if submitError}<p role="alert" class="error">{submitError}</p>{/if}
    <button class="print" disabled={busy || uploading || ready.length === 0 || rangeBad || !printerId}>{label}</button>
    {#if left != null}<p class="muted quota-left">{left === 1 ? "1 page" : `${left} pages`} left this month</p>{/if}
  </form>
{/if}

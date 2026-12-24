<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { ApiError, request } from '../lib/api'
  import { get, set } from '../lib/printPrefs'
  import { route } from '../lib/router'
  import Icon from '../components/Icon.svelte'

  type Scanner = { id: string; name: string }
  type Settings = { source: string; color: string; resolution: number; size: string }
  type Source = { id: string; colors: string[]; resolutions: number[]; sizes: { id: string }[] }
  type Page = { id: number; width: number; height: number; bw: boolean }
  type Session = {
    id: string; scanner_id: string; scanner_name: string; state: 'ready' | 'scanning' | 'saving' | 'finished'
    error: string; pages: Page[]; file_name?: string
  }
  type Entry = { id: number; username: string; scanner_name: string; pages: number; format: string; created_at: string }

  const sourceText: Record<string, string> = { glass: 'Glass', feeder: 'Feeder', 'feeder-duplex': 'Feeder, both sides' }
  const colorText: Record<string, string> = { color: 'Color', gray: 'Grayscale', bw: 'Black & white' }
  const sizeText: Record<string, string> = { a4: 'A4', letter: 'Letter', legal: 'Legal', a5: 'A5', max: 'Largest' }
  const KEY = 'printery.scan' // the open session, so a reload, a new tab or a restarted app finds its pages again
  const EXPIRED = 'This scan has expired. Start a new one.'

  let { isAdmin }: { isAdmin: boolean } = $props()
  let scanners = $state<Scanner[]>([])
  let loaded = $state(false)
  let listError = $state('')
  let scannerId = $state('')
  let sources = $state<Source[]>([])
  let capsError = $state('')
  let settings = $state<Settings | null>(null)
  let session = $state<Session | null>(null)
  let format = $state('pdf')
  let busy = $state(false)
  let error = $state('')
  let scope = $state<'mine' | 'all'>('mine')
  let recent = $state<Entry[]>([])
  let recentError = $state('')
  let asking = $state(false)
  let dlg = $state<HTMLDialogElement>()
  let link = $state<HTMLAnchorElement>()
  let heading = $state<HTMLElement>()

  const source = $derived(sources.find((s) => s.id === settings?.source))
  const pages = $derived(session?.pages ?? [])
  const working = $derived(session?.state === 'scanning' || session?.state === 'saving')
  const plural = (n: number) => `${n} page${n === 1 ? '' : 's'}`
  const path = $derived(`/scans/${session?.id}`)
  const scanLabel = $derived(
    session?.state === 'scanning' ? 'Scanning…'
      : settings?.source === 'glass' ? (pages.length ? 'Scan another page' : 'Scan page')
      : pages.length ? 'Scan more pages' : 'Scan all pages')

  const message = (e: unknown) =>
    e instanceof ApiError && e.status === 502 ? "Couldn't reach the scanner. Check it's on."
    : e instanceof ApiError && e.status >= 400 && e.status < 500 ? e.message : 'Something went wrong. Try again.'

  // Keeps what was wanted where this source offers it; otherwise the usual choice, else the nearest.
  function settle(want: Partial<Settings>): Settings | null {
    const s = sources.find((x) => x.id === want.source) ?? sources[0]
    if (!s) return null
    const one = <T,>(have: T[], ...wanted: (T | undefined)[]) => wanted.find((w) => w !== undefined && have.includes(w)) ?? have[0]
    return {
      source: s.id,
      color: one(s.colors, want.color, 'color'),
      resolution: one(s.resolutions, want.resolution, Math.max(...s.resolutions.filter((r) => r <= 300))),
      size: one(s.sizes.map((z) => z.id), want.size, 'a4', 'letter'),
    }
  }
  const change = (patch: Partial<Settings>) => { settings = settle({ ...settings, ...patch }) }

  let capsSeq = 0
  async function pick(id: string) {
    const n = ++capsSeq
    scannerId = id
    sources = []
    settings = null
    capsError = ''
    try {
      const c = await request<{ sources: Source[] }>('GET', `/scanners/${id}/capabilities`)
      if (n !== capsSeq) return
      sources = c.sources
      let saved: Partial<Settings> = {}
      try { saved = JSON.parse(get('printery.scan.' + id) ?? '{}') ?? {} } catch { /* unreadable: use the defaults */ }
      settings = settle(saved)
    } catch (e) {
      if (n === capsSeq) capsError = message(e)
    }
  }

  function remember(s: Session | null) {
    session = s
    set(KEY, s?.id ?? '')
  }

  // Watch the session while the scanner or the save is running.
  let timer: ReturnType<typeof setTimeout> | undefined
  let gone = false
  let unsure = false // a request failed, but the server may have got it: look before trusting our state
  function watch() {
    clearTimeout(timer)
    if (!gone && (working || unsure)) timer = setTimeout(poll, 1000)
  }
  async function poll() {
    const was = session
    if (!was) return
    try {
      const next = await request<Session>('GET', `/scans/${was.id}`)
      if (gone) return
      if (session !== was) return watch() // an action changed it meanwhile: this answer is old
      session = next
      if (unsure && next.state !== 'ready') error = '' // it did get through
      unsure = false
      if (next.state === 'finished') {
        loadRecent()
        await tick()
        link?.click()
      }
    } catch (e) {
      if (gone || session !== was) return
      const status = e instanceof ApiError ? e.status : 0
      if (status === 401) return
      if (status === 404) {
        unsure = false
        remember(null)
        error = EXPIRED
      } // anything else is a hiccup: ask again
    }
    watch()
  }

  let recentSeq = 0
  async function loadRecent() {
    const n = ++recentSeq
    try {
      const r = await request<Entry[]>('GET', `/scans?scope=${scope}`)
      if (n !== recentSeq) return
      recent = r
      recentError = ''
    } catch {
      if (n === recentSeq) recentError = "Couldn't load recent scans."
    }
  }
  const setScope = (s: 'mine' | 'all') => {
    scope = s
    loadRecent()
  }

  async function load() {
    listError = ''
    const id = get(KEY)
    const open = id ? request<Session>('GET', `/scans/${id}`).catch((e) => {
      if (e instanceof ApiError && e.status === 404) remember(null)
      return null
    }) : null
    try {
      scanners = await request<Scanner[]>('GET', '/scanners')
      const s = await open
      if (gone) return
      if (s) remember(s)
      watch()
      const wanted = [session?.scanner_id, $route.params.scanner, get('printery.scanner')]
      const first = wanted.map((w) => scanners.find((x) => x.id === w)).find(Boolean) ?? scanners[0]
      if (first) pick(first.id)
    } catch {
      listError = "Couldn't load scanners."
    } finally {
      loaded = true
    }
  }
  onMount(() => {
    load()
    loadRecent()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  // Runs one request at a time; a session that is gone is forgotten.
  async function act(what: () => Promise<void>) {
    busy = true
    error = ''
    try {
      await what()
    } catch (e) {
      if (session && e instanceof ApiError && e.status === 404) {
        remember(null)
        error = EXPIRED
      } else {
        error = message(e)
        unsure = !!session
      }
    } finally {
      busy = false
      watch()
    }
  }

  const scan = () => act(async () => {
    if (!settings) return
    if (!session) {
      const s = await request<Session>('POST', '/scans', { scanner_id: scannerId })
      if (gone) return
      remember(s)
      if (s.state !== 'ready') return // ours from another tab, still at work
    }
    set('printery.scanner', scannerId)
    set('printery.scan.' + scannerId, JSON.stringify(settings))
    session = await request<Session>('POST', path + '/pages', settings)
  })
  const save = () => act(async () => { session = await request<Session>('POST', path + '/finish', { format }) })
  const removePage = (id: number) => act(async () => {
    await request('DELETE', `${path}/pages/${id}`).catch((e) => { if (!(e instanceof ApiError && e.status === 404)) throw e })
    session = await request<Session>('GET', path)
    heading?.focus() // the pressed button is gone
  })
  const cancel = () => act(async () => {
    await request('DELETE', path)
    startOver()
  })
  function startOver() {
    remember(null)
    error = ''
    heading?.focus()
  }
  function askCancel() {
    if (!pages.length) return cancel()
    asking = true
    tick().then(() => dlg?.showModal())
  }
</script>

{#snippet choice(id: string, label: string, items: [string | number, string][], value: string | number, onpick: (v: string) => void)}
  {#if items.length > 1}
    <div class="field">
      <label for={id}>{label}</label>
      <select {id} {value} disabled={working} onchange={(e) => onpick(e.currentTarget.value)}>
        {#each items as [v, t] (v)}<option value={v}>{t}</option>{/each}
      </select>
    </div>
  {/if}
{/snippet}

<div class="page-head">
  <div>
    <h1 tabindex="-1" bind:this={heading}>Scan</h1>
    <p class="desc">Scan paper into a PDF or images on this device.</p>
  </div>
</div>

{#if !loaded}
  <p class="muted">Loading…</p>
{:else if listError}
  <p role="alert" class="error">{listError}</p>
  <button onclick={load}>Retry</button>
{:else if !scanners.length && !session}
  <p>No scanners yet. {isAdmin ? 'Add one' : 'An admin can add one'} on the <a href="#/printers">Devices</a> tab.</p>
{:else if session?.state === 'finished'}
  <div class="card">
    <p role="status">Saved. If the download didn't start, press Download within a minute.</p>
    <p class="muted wrap">{session.file_name}</p>
    <div class="actions">
      <a class="btn" bind:this={link} href={`/api/v1${path}/result`} download={session.file_name}><Icon name="file-check" />Download</a>
      <button onclick={startOver}><Icon name="scan" />New scan</button>
    </div>
  </div>
{:else}
  <div class="card scan-form">
    {#if scanners.length > 1}
      <label for="scanner">Scanner</label>
      <select id="scanner" value={scannerId} disabled={!!session} onchange={(e) => pick(e.currentTarget.value)}>
        {#each scanners as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
      </select>
    {:else}
      <p class="muted">Scanner: <strong>{session?.scanner_name ?? scanners[0].name}</strong></p>
    {/if}
    {#if capsError}
      <p role="alert" class="error">{capsError}</p>
      <button class="secondary" onclick={() => pick(scannerId)}>Retry</button>
    {:else if settings && source}
      <div class="options">
        {@render choice('source', 'Scan from', sources.map((s) => [s.id, sourceText[s.id] ?? s.id]), settings.source, (v) => change({ source: v }))}
        {@render choice('color', 'Color mode', source.colors.map((c) => [c, colorText[c] ?? c]), settings.color, (v) => change({ color: v }))}
        {@render choice('resolution', 'Resolution', source.resolutions.map((r) => [r, `${r} dpi`]), settings.resolution, (v) => change({ resolution: Number(v) }))}
        {@render choice('size', 'Paper size', source.sizes.map((z) => [z.id, sizeText[z.id] ?? z.id]), settings.size, (v) => change({ size: v }))}
      </div>
      <button class={['print', pages.length && 'secondary']} disabled={busy || working} onclick={scan}><Icon name="scan" />{scanLabel}</button>
    {:else}
      <p class="muted">Asking the scanner what it can do…</p>
    {/if}
  </div>

  {#if error || session?.error}<p role="alert" class="error">{error || session?.error}</p>{/if}
  <p class="sr-only" role="status">{session?.state === 'scanning' ? `Scanning, ${plural(pages.length)} so far` : session?.state === 'saving' ? 'Saving…' : ''}</p>

  {#if session}
    {#if pages.length}
      <h2>{plural(pages.length)}</h2>
      <!-- shortcut: full-size pages as thumbnails, make small ones on the server if phones struggle with long scans -->
      <ul class="sheets">
        {#each pages as p, i (p.id)}
          <li>
            <img src={`/api/v1${path}/pages/${p.id}`} alt={`Page ${i + 1}`} width={p.width} height={p.height} loading="lazy" decoding="async" />
            <div><span>Page {i + 1}</span>
              <button class="ghost" aria-label={`Remove page ${i + 1}`} disabled={busy || session.state === 'saving'} onclick={() => removePage(p.id)}><Icon name="x" size={18} /></button>
            </div>
          </li>
        {/each}
      </ul>
      <label for="format">Save as</label>
      <select id="format" class="narrow" bind:value={format} disabled={working}>
        <option value="pdf">PDF</option>
        <option value="jpeg">JPEG images</option>
        <option value="png">PNG images</option>
      </select>
      {#if format === 'jpeg' && pages.some((p) => p.bw)}<p class="muted">Black-and-white pages are saved as PNG.</p>{/if}
    {/if}
    <div class="actions">
      <button class="secondary" disabled={busy} onclick={askCancel}>Cancel scan</button>
      {#if pages.length}<button disabled={busy || working} onclick={save}>{session.state === 'saving' ? 'Saving…' : 'Save'}</button>{/if}
    </div>
  {/if}
{/if}

{#if recent.length || recentError || isAdmin}
  <section aria-labelledby="recent">
    <div class="section-head">
      <h2 id="recent">Recent scans</h2>
      {#if isAdmin}
        <div class="seg" role="group" aria-label="Which scans">
          <button type="button" aria-pressed={scope === 'mine'} onclick={() => setScope('mine')}>Mine</button>
          <button type="button" aria-pressed={scope === 'all'} onclick={() => setScope('all')}>All</button>
        </div>
      {/if}
    </div>
    {#if recentError}<p role="alert" class="error">{recentError}</p>{:else if !recent.length}<p class="muted">No scans yet.</p>{/if}
    <ul class="rows">
      {#each recent as r (r.id)}
        <li>
          <Icon name="file" size={18} />
          <div class="grow">
            <strong>{r.scanner_name}</strong>
            <div class="muted">{plural(r.pages)} · {r.format.toUpperCase()}{#if scope === 'all'}{' · '}{r.username}{/if}{' · '}<time datetime={r.created_at}>{new Date(r.created_at).toLocaleString()}</time></div>
          </div>
        </li>
      {/each}
    </ul>
  </section>
{/if}

{#if asking}
  <dialog bind:this={dlg} aria-labelledby="cancel-title" onclose={() => { asking = false }}>
    <h2 id="cancel-title">Cancel this scan?</h2>
    <p>{plural(pages.length)} will be deleted.</p>
    <div class="actions">
      <button class="secondary" onclick={() => dlg?.close()}>Keep scanning</button>
      <button class="danger" onclick={() => { dlg?.close(); cancel() }}>Delete pages</button>
    </div>
  </dialog>
{/if}

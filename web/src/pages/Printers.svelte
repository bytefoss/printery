<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { ApiError, request } from '../lib/api'
  import AddPrinterDialog, { printerError } from '../components/AddPrinterDialog.svelte'
  import Icon from '../components/Icon.svelte'
  import PrinterStatus, { type Status } from '../components/PrinterStatus.svelte'
  import PrintOptions from '../components/PrintOptions.svelte'
  import type { Capabilities, Options } from '../lib/jobsStream'

  type Printer = {
    id: string; name: string; host: string; capabilities?: (Capabilities & { make_model?: string }) | null
    driver?: string; defaults?: Options | null; airprint?: boolean; airprint_problem?: string
  }
  type Scanner = { id: string; name: string; host: string }
  // a multifunction device has one id for both
  type Device = Printer & { prints: boolean; scans: boolean }
  type Found = { name: string; host: string; uri: string; scan_uri?: string; added_as: string } // no uri: it only scans

  let { isAdmin }: { isAdmin: boolean } = $props()
  let printers = $state<Printer[]>([])
  let scanners = $state<Scanner[]>([])
  const devices: Device[] = $derived([
    ...printers.map((p) => ({ ...p, prints: true, scans: scanners.some((s) => s.id === p.id) })),
    ...scanners.filter((s) => !printers.some((p) => p.id === s.id)).map((s) => ({ ...s, prints: false, scans: true })),
  ].sort((a, b) => a.name.localeCompare(b.name)))
  let found = $state<Found[]>([])
  let scanning = $state(false)
  let listError = $state('')
  let scannersError = $state('')
  let scanError = $state('')
  let host = $state('')
  let probing = $state(false)
  let probeError = $state('')
  let adding = $state<{ uri: string; scanUri?: string; host: string; name: string } | null>(null)
  // one dialog for rename and remove-confirm
  let editing = $state<{ kind: 'rename' | 'remove'; p: Device } | null>(null)
  let newName = $state('')
  let editError = $state('')
  let editBusy = $state(false)
  let editDlg = $state<HTMLDialogElement>()
  let opener: Element | null = null
  let heading = $state<HTMLElement>()
  let addedFromScan = false
  let statuses = $state<Record<string, Status>>({})
  // admin settings dialog: default options, driver or AirPrint sharing
  type SettingsKind = 'defaults' | 'driver' | 'airprint'
  let settings = $state<{ kind: SettingsKind; p: Printer } | null>(null)
  let setDlg = $state<HTMLDialogElement>()
  let defaultsValue = $state<Options>({})
  let ppdFile = $state<File | null>(null)
  let setError = $state('')
  let setBusy = $state(false)
  let notice = $state<{ id: string; text: string; error?: boolean } | null>(null)

  const loadStatus = (id: string) =>
    request<Status>('GET', `/printers/${id}/status`).then((s) => { if (s) statuses[id] = s }, () => {})
  const loadPrinters = async () => {
    try {
      printers = await request<Printer[]>('GET', '/printers')
      listError = ''
      printers.forEach((p) => loadStatus(p.id))
    } catch {
      listError = "Couldn't load printers."
    }
  }
  const loadScanners = async () => {
    try {
      scanners = (await request<Scanner[]>('GET', '/scanners')) ?? []
      scannersError = ''
    } catch {
      scannersError = "Couldn't load scanners."
    }
  }
  const load = () => Promise.all([loadPrinters(), loadScanners()])
  const errText = (err: unknown) =>
    err instanceof ApiError && err.status === 502 ? "Couldn't reach the printer. Check it's on."
    : err instanceof ApiError && err.status < 500 ? err.message : 'Something went wrong. Try again.'
  // saved defaults carry zero values for unset options; drop them
  const setOnly = (o: Options): Options =>
    Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== '' && v !== 0 && v !== false && v !== null))

  function openSettings(kind: SettingsKind, p: Printer) {
    opener = document.activeElement
    settings = { kind, p }
    defaultsValue = setOnly(p.defaults ?? {})
    ppdFile = null
    setError = ''
    tick().then(() => setDlg?.showModal())
  }
  function closeSettings() {
    settings = null
    ;(opener as HTMLElement | null)?.focus()
  }
  async function saveSettings(e: SubmitEvent, act?: 'clear') {
    e.preventDefault()
    if (!settings) return
    const { kind, p } = settings
    setBusy = true
    setError = ''
    try {
      if (kind === 'defaults') {
        const body = act === 'clear' ? null : setOnly(defaultsValue)
        await request('PUT', `/printers/${p.id}/defaults`, body && Object.keys(body).length ? body : null)
      } else if (kind === 'airprint') {
        await request('PUT', `/printers/${p.id}/airprint`, { enabled: !p.airprint })
      } else if (act === 'clear') {
        await request('DELETE', `/printers/${p.id}/ppd`)
      } else {
        if (!ppdFile) return
        const fd = new FormData()
        fd.append('ppd', ppdFile)
        await request('POST', `/printers/${p.id}/ppd`, fd)
      }
      setDlg?.close()
      await loadPrinters()
      refocus()
    } catch (err) {
      setError = errText(err)
    } finally {
      setBusy = false
    }
  }
  async function testPage(p: Printer) {
    notice = { id: p.id, text: 'Sending test page…' }
    try {
      await request('POST', `/printers/${p.id}/test-page`)
      notice = { id: p.id, text: 'Test page sent. Check Jobs for its progress.' }
    } catch (err) {
      notice = { id: p.id, text: errText(err), error: true }
    }
  }
  let scanSeq = 0
  async function scan() {
    const n = ++scanSeq
    scanning = true
    scanError = ''
    try {
      const r = await request<Found[]>('GET', '/discovery')
      if (n !== scanSeq) return
      found = r
      loadScanners() // the search may have linked a scanner to an added printer
    } catch {
      if (n === scanSeq) scanError = "Couldn't look for devices."
    } finally {
      if (n === scanSeq) scanning = false
    }
  }
  // added_as is the device's id
  const addedName = (id: string) => devices.find((p) => p.id === id)?.name
  // opener may be gone after a reload; fall back to the heading
  const refocus = () => { if (!opener?.isConnected) heading?.focus() }
  onMount(() => {
    load()
    scan()
  })

  async function probe(e: SubmitEvent) {
    e.preventDefault()
    const h = host.trim()
    if (!h) return
    probing = true
    probeError = ''
    opener = document.activeElement
    try {
      type Probed = { uri: string; capabilities?: { make_model?: string } }
      let scanner = false
      const r = await request<Probed>('POST', '/printers/probe', { host: h }).catch(async (err) => {
        scanner = true
        return request<Probed>('POST', '/scanners/probe', { host: h }).catch(() => { throw err })
      })
      addedFromScan = false
      adding = { uri: scanner ? '' : r.uri, scanUri: scanner ? r.uri : undefined, host: h, name: r.capabilities?.make_model ?? '' }
    } catch (err) {
      probeError = err instanceof ApiError && err.status === 502
        ? `No printer or scanner answered at ${h}. Check it's on and on the same network.` : printerError(err, h)
    } finally {
      probing = false
    }
  }

  function addFound(f: Found) {
    opener = document.activeElement
    addedFromScan = true
    adding = { uri: f.uri, scanUri: f.scan_uri, host: f.host, name: f.name }
  }
  async function added() {
    adding = null
    host = ''
    await load()
    if (addedFromScan) await scan()
    refocus()
  }
  function closeAdd() {
    adding = null
    ;(opener as HTMLElement | null)?.focus()
  }

  function edit(kind: 'rename' | 'remove', p: Device) {
    opener = document.activeElement
    editing = { kind, p }
    newName = p.name
    editError = ''
    tick().then(() => editDlg?.showModal())
  }
  function closeEdit() {
    editing = null
    ;(opener as HTMLElement | null)?.focus()
  }
  async function confirmEdit(e: SubmitEvent) {
    e.preventDefault()
    if (!editing) return
    const { kind, p } = editing
    editBusy = true
    const url = `/${p.prints ? 'printers' : 'scanners'}/${p.id}`
    editError = ''
    try {
      if (kind === 'rename') await request('PATCH', url, { name: newName.trim() })
      else await request('DELETE', url)
      editDlg?.close()
      await load()
      if (kind === 'remove') await scan() // a removed device can be added again
      refocus()
    } catch (err) {
      editError = err instanceof ApiError && err.status < 500 && err.status !== 502 ? err.message : 'Something went wrong. Try again.'
    } finally {
      editBusy = false
    }
  }
</script>

<div class="page-head">
  <div>
    <h1 tabindex="-1" bind:this={heading}>Devices</h1>
    <p class="desc">Printers and scanners on your network.</p>
  </div>
</div>

<section aria-labelledby="mine">
  <h2 id="mine">Your devices</h2>
  {#if listError}<p role="alert" class="error">{listError}</p>{/if}
  {#if scannersError}<p role="alert" class="error">{scannersError}</p>{/if}
  {#if !listError && !scannersError && devices.length === 0}<p class="muted">No devices yet.</p>{/if}
  <ul class="card-grid">
    {#each devices as p (p.id)}
      <li class="card">
        <span class="icon-box"><Icon name={p.prints ? 'printer' : 'scan'} /></span>
        <div class="grow">
          <strong>{p.name}</strong>
          <div class="muted">{#if p.capabilities?.make_model}{p.capabilities.make_model}{' · '}{/if}{p.host}{#if p.driver === 'ppd'}{' · '}Vendor driver (PPD){/if}{#if p.airprint}{' · '}Shared with AirPrint{/if}</div>
          {#if isAdmin && p.airprint_problem}<p class="error">AirPrint isn't working: {p.airprint_problem}</p>{/if}
          {#if statuses[p.id]}<PrinterStatus status={statuses[p.id]} />{/if}
          {#if notice?.id === p.id}<p class={notice.error ? 'error' : 'muted'} role="status">{notice.text}</p>{/if}
        </div>
        <div class="card-actions">
          {#if p.prints}<a class="btn" href={'#/print?printer=' + p.id} aria-label={`Print on ${p.name}`}><Icon name="upload" />Print</a>{/if}
          {#if p.scans}<a class="btn" href={'#/scan?scanner=' + p.id} aria-label={`Scan on ${p.name}`}><Icon name="scan" />Scan</a>{/if}
          {#if isAdmin && p.prints}
            <button class="secondary sm" onclick={() => openSettings('defaults', p)}><Icon name="sliders" />Defaults</button>
            <button class="secondary sm" onclick={() => testPage(p)}><Icon name="file-check" />Test page</button>
            <button class="secondary sm" onclick={() => openSettings('driver', p)}><Icon name="file" />Driver</button>
            <button class="secondary sm" onclick={() => openSettings('airprint', p)}><Icon name="share-2" />AirPrint</button>
          {/if}
          {#if isAdmin}
            <button class="secondary sm" onclick={() => edit('rename', p)}><Icon name="pencil" />Rename</button>
            <button class="secondary sm" onclick={() => edit('remove', p)}><Icon name="trash" />Remove</button>
          {/if}
        </div>
      </li>
    {/each}
  </ul>
</section>

<section aria-labelledby="net">
  <div class="section-head">
    <h2 id="net">Found on your network</h2>
    <button class="secondary sm" onclick={scan} disabled={scanning}><Icon name="search" />Scan again</button>
  </div>
  <p class="muted" aria-live="polite">{scanning ? 'Looking for devices…' : ''}</p>
  {#if scanError}<p role="alert" class="error">{scanError}</p>{/if}
  {#if !scanning && !scanError && found.length === 0}<p class="muted">No devices found.</p>{/if}
  <ul class="card-grid">
    {#each found as f (f.uri || f.scan_uri)}
      <li class="card">
        <span class="icon-box"><Icon name={f.uri ? 'printer' : 'scan'} /></span>
        <div class="grow">
          <strong>{f.name}</strong>
          <div class="muted">{f.host}{#if f.added_as}{' · '}{addedName(f.added_as) ? `Added as ${addedName(f.added_as)}` : 'Already added'}{/if}</div>
        </div>
        {#if isAdmin && !f.added_as}<button class="sm" onclick={() => addFound(f)} aria-label={`Add ${f.name}`}><Icon name="plus" />Add</button>{/if}
      </li>
    {/each}
  </ul>
</section>

{#if isAdmin}
  <section aria-labelledby="ip">
    <h2 id="ip">Add by IP address</h2>
    <form class="card ip-form" onsubmit={probe}>
      <label for="host">IP address or host name</label>
      <input id="host" bind:value={host} autocapitalize="none" autocomplete="off" inputmode="url" />
      {#if probeError}<p role="alert" class="error">{probeError}</p>{/if}
      <button disabled={probing || host.trim() === ''}>{probing ? 'Checking…' : 'Find device'}</button>
    </form>
  </section>
{/if}

{#if adding}
  <AddPrinterDialog uri={adding.uri} scanUri={adding.scanUri} host={adding.host} name={adding.name} onadded={added} onclose={closeAdd} />
{/if}

{#if settings}
  <dialog bind:this={setDlg} aria-labelledby="set-title" onclose={closeSettings}>
    <form onsubmit={(e) => saveSettings(e)}>
      {#if settings.kind === 'defaults'}
        <h2 id="set-title">Defaults for {settings.p.name}</h2>
        <p class="muted">The Print page starts with these. People's own last choices still win.</p>
        {#if settings.p.capabilities}
          <PrintOptions capabilities={settings.p.capabilities} pages={1} ranges={false} bind:value={defaultsValue} />
        {:else}
          <p>This printer's options aren't known yet. Try again when it's on.</p>
        {/if}
      {:else if settings.kind === 'airprint'}
        <h2 id="set-title">AirPrint for {settings.p.name}</h2>
        <p>iPhones, iPads and Macs on your network will see this printer and can print to it without logging in. Their jobs don't count toward page quotas.</p>
      {:else}
        <h2 id="set-title">Driver for {settings.p.name}</h2>
        <p>Now using: {settings.p.driver === 'ppd' ? 'Vendor driver (PPD)' : 'Driverless (IPP Everywhere)'}</p>
        <label for="ppd">Vendor PPD file, for printers without driverless printing</label>
        <input id="ppd" type="file" accept=".ppd" onchange={(e) => (ppdFile = e.currentTarget.files?.[0] ?? null)} />
      {/if}
      {#if setError}<p role="alert" class="error">{setError}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => setDlg?.close()}>Cancel</button>
        {#if settings.kind === 'defaults'}
          <button type="button" class="secondary" disabled={setBusy} onclick={(e) => saveSettings(e as unknown as SubmitEvent, 'clear')}>Clear</button>
          <button type="submit" disabled={setBusy || !settings.p.capabilities}>Save</button>
        {:else if settings.kind === 'airprint'}
          <button type="submit" disabled={setBusy}>{settings.p.airprint ? 'Stop sharing' : 'Share on this network'}</button>
        {:else}
          {#if settings.p.driver === 'ppd'}
            <button type="button" class="secondary" disabled={setBusy} onclick={(e) => saveSettings(e as unknown as SubmitEvent, 'clear')}>Remove driver</button>
          {/if}
          <button type="submit" disabled={setBusy || !ppdFile}>Upload</button>
        {/if}
      </div>
    </form>
  </dialog>
{/if}

{#if editing}
  <dialog bind:this={editDlg} aria-labelledby="edit-title" onclose={closeEdit}>
    <form onsubmit={confirmEdit}>
      {#if editing.kind === 'rename'}
        <h2 id="edit-title">Rename device</h2>
        <label for="rename">Name</label>
        <input id="rename" bind:value={newName} maxlength="64" autocomplete="off" required />
      {:else}
        <h2 id="edit-title">Remove {editing.p.name}?</h2>
        <p>You won't be able to {[editing.p.prints && 'print', editing.p.scans && 'scan'].filter(Boolean).join(' or ')} with it. You can add it again later.</p>
      {/if}
      {#if editError}<p role="alert" class="error">{editError}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => editDlg?.close()}>Cancel</button>
        {#if editing.kind === 'rename'}
          <button type="submit" disabled={editBusy || newName.trim() === ''}>Save</button>
        {:else}
          <button type="submit" class="danger" disabled={editBusy}>Remove</button>
        {/if}
      </div>
    </form>
  </dialog>
{/if}

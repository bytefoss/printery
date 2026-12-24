<script lang="ts" module>
  import { ApiError } from '../lib/api'

  // Shared by the probe and add flows; `host` is what the user would recognise.
  export function printerError(e: unknown, host: string, what = 'printer'): string {
    if (!(e instanceof ApiError)) return 'Something went wrong. Try again.'
    if (e.status === 502) return `Couldn't reach the ${what} at ${host}. Check it's on and on the same network.`
    if (e.status === 409) return what === 'scanner' ? 'That scanner is already added.' : 'A printer with that address is already added.'
    if (e.status === 400) return e.message
    return 'Something went wrong. Try again.'
  }
</script>

<script lang="ts">
  import { onMount } from 'svelte'
  import { request } from '../lib/api'

  // no uri: the device only scans
  let { uri, scanUri, host, name = '', onadded, onclose }: {
    uri: string; scanUri?: string; host: string; name?: string; onadded: () => void; onclose: () => void
  } = $props()
  // svelte-ignore state_referenced_locally -- name only seeds the field
  let value = $state(name)
  let error = $state('')
  let busy = $state(false)
  let ppd = $state<File | null>(null)
  let dlg: HTMLDialogElement

  onMount(() => dlg.showModal())

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      let body: unknown = { name: value.trim(), uri: uri || scanUri, ...(uri && scanUri && { scan_uri: scanUri }) }
      if (uri && ppd) {
        const fd = new FormData()
        fd.append('name', value.trim())
        fd.append('uri', uri)
        if (scanUri) fd.append('scan_uri', scanUri)
        fd.append('ppd', ppd)
        body = fd
      }
      await request('POST', uri ? '/printers' : '/scanners', body)
      dlg.close() // runs the opener focus-return before the parent reloads
      onadded()
    } catch (err) {
      error = printerError(err, host, uri ? 'printer' : 'scanner')
    } finally {
      busy = false
    }
  }
</script>

<dialog bind:this={dlg} aria-labelledby="add-title" onclose={onclose}>
  <form onsubmit={submit}>
    <h2 id="add-title">Add {uri ? 'printer' : 'scanner'}</h2>
    <p class="muted">{host}</p>
    <label for="add-name">Name</label>
    <input id="add-name" bind:value maxlength="64" autocomplete="off" required />
    {#if uri}
    <label for="add-ppd">Vendor driver (PPD), optional</label>
    <input id="add-ppd" type="file" accept=".ppd" aria-describedby="add-ppd-hint"
      onchange={(e) => (ppd = e.currentTarget.files?.[0] ?? null)} />
    <p id="add-ppd-hint" class="muted">Only for older printers that can't print driverless.</p>
    {/if}
    {#if error}<p role="alert" class="error">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={() => dlg.close()}>Cancel</button>
      <button type="submit" disabled={busy || value.trim() === ''}>Add</button>
    </div>
  </form>
</dialog>

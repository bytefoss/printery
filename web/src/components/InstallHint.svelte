<script lang="ts" module>
  type InstallEvent = Event & { prompt: () => Promise<unknown> }
  // The browser may offer before anyone has logged in, so listen from the start.
  let offer = $state.raw<InstallEvent | null>(null)
  addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault()
    offer = e as InstallEvent
  })
  addEventListener('appinstalled', () => { offer = null })
</script>

<script lang="ts">
  import Icon from './Icon.svelte'

  const KEY = 'printery.install-hint'
  const read = () => { try { return localStorage.getItem(KEY) } catch { return null } }
  const installed = window.matchMedia?.('(display-mode: standalone)').matches
  let hint = $state(!installed && !window.isSecureContext && !read())

  function dismiss() {
    hint = false
    try { localStorage.setItem(KEY, '1') } catch { /* private mode: it shows again next time */ }
  }
  function install() {
    offer?.prompt().catch(() => {})
    offer = null // an offer works only once
  }
</script>

{#if hint}
  <div class="card install-hint">
    <p>To install Printery as an app, open it over HTTPS.</p>
    <button class="secondary sm" onclick={dismiss}>Dismiss</button>
  </div>
{:else if offer && !installed}
  <div class="card install-hint">
    <p>Keep Printery on your home screen.</p>
    <button class="sm" onclick={install}><Icon name="plus" />Install app</button>
  </div>
{/if}

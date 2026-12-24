<script lang="ts">
  import Brand from '../components/Brand.svelte'
  import { request } from '../lib/api'

  let { signedIn }: { signedIn: (u: { username: string }) => void } = $props()
  let username = $state('')
  let password = $state('')
  let confirm = $state('')
  let error = $state('')
  let busy = $state(false)

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    if (password !== confirm) return (error = 'Passwords do not match')
    error = ''
    busy = true
    try {
      signedIn((await request<{ user: { username: string } }>('POST', '/setup', { username, password })).user)
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<form class="card auth" onsubmit={submit}>
  <Brand />
  <h1>Welcome to Printery</h1>
  <p>Create the admin account.</p>
  <label for="u">Username</label>
  <input id="u" bind:value={username} autocomplete="username" autocapitalize="none" required maxlength="64" pattern="[A-Za-z0-9._\-]+" />
  <label for="p">Password (at least 8 characters)</label>
  <input id="p" type="password" bind:value={password} autocomplete="new-password" required minlength="8" />
  <label for="c">Confirm password</label>
  <input id="c" type="password" bind:value={confirm} autocomplete="new-password" required />
  {#if error}<p role="alert" class="error">{error}</p>{/if}
  <button disabled={busy}>Create account</button>
</form>

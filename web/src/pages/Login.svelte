<script lang="ts">
  import Brand from '../components/Brand.svelte'
  import { ApiError, request } from '../lib/api'

  let { signedIn }: { signedIn: (u: { username: string }) => void } = $props()
  let username = $state('')
  let password = $state('')
  let error = $state('')
  let busy = $state(false)

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      signedIn((await request<{ user: { username: string } }>('POST', '/auth/login', { username, password })).user)
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) {
        error = err.retryAfter
          ? `Too many attempts. Try again in ${err.retryAfter} ${err.retryAfter === 1 ? "second" : "seconds"}`
          : 'Too many attempts. Try again in a minute'
      } else error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<form class="card auth" onsubmit={submit}>
  <Brand />
  <h1>Log in</h1>
  <label for="u">Username</label>
  <input id="u" bind:value={username} autocomplete="username" autocapitalize="none" required />
  <label for="p">Password</label>
  <input id="p" type="password" bind:value={password} autocomplete="current-password" required />
  {#if error}<p role="alert" class="error">{error}</p>{/if}
  <button disabled={busy}>Log in</button>
</form>

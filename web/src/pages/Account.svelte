<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { ApiError, request } from '../lib/api'
  import { loadMe, type Me } from '../lib/me'
  import Icon from '../components/Icon.svelte'

  type Token = { id: number; name: string; created_at: string; last_used_at: string | null }

  let me = $state<Me | null>(null)
  let current = $state('')
  let next = $state('')
  let pwBusy = $state(false)
  let pwMsg = $state('')
  let pwError = $state('')

  let tokens = $state<Token[]>([])
  let tokensError = $state('')
  let tokenName = $state('')
  let creating = $state(false)
  let createError = $state('')
  let created = $state<string | null>(null) // the new secret, shown once
  let copied = $state('')

  let revoking = $state<Token | null>(null)
  let revokeBusy = $state(false)
  let revokeError = $state('')
  let revokeDlg = $state<HTMLDialogElement>()
  let opener: Element | null = null

  const date = (s: string) => new Date(s).toLocaleDateString()
  const message = (err: unknown) =>
    err instanceof ApiError && err.status < 500 ? err.message : 'Something went wrong. Try again.'

  async function loadTokens() {
    try {
      tokens = await request<Token[]>('GET', '/tokens')
      tokensError = ''
    } catch {
      tokensError = "Couldn't load your tokens."
    }
  }
  onMount(() => {
    loadMe().then((m) => (me = m)).catch(() => {})
    loadTokens()
  })

  async function changePassword(e: SubmitEvent) {
    e.preventDefault()
    pwBusy = true
    pwMsg = pwError = ''
    try {
      await request('POST', '/me/password', { current_password: current, new_password: next })
      current = next = ''
      pwMsg = 'Password changed. Your other devices are signed out.'
    } catch (err) {
      pwError = message(err)
    } finally {
      pwBusy = false
    }
  }

  async function createToken(e: SubmitEvent) {
    e.preventDefault()
    creating = true
    createError = copied = ''
    try {
      created = (await request<{ token: string }>('POST', '/tokens', { name: tokenName.trim() })).token
      tokenName = ''
      await loadTokens()
    } catch (err) {
      createError = message(err)
    } finally {
      creating = false
    }
  }
  async function copy() {
    try {
      await navigator.clipboard.writeText(created ?? '')
      copied = 'Copied'
    } catch {
      copied = 'Copy failed: select the token and copy it yourself.'
    }
  }

  function askRevoke(t: Token) {
    opener = document.activeElement
    revoking = t
    revokeError = ''
    tick().then(() => revokeDlg?.showModal())
  }
  function closeRevoke() {
    revoking = null
    ;(opener as HTMLElement | null)?.focus()
  }
  async function revoke(e: SubmitEvent) {
    e.preventDefault()
    if (!revoking) return
    revokeBusy = true
    revokeError = ''
    try {
      await request('DELETE', `/tokens/${revoking.id}`)
      revokeDlg?.close()
      await loadTokens()
    } catch (err) {
      revokeError = message(err)
    } finally {
      revokeBusy = false
    }
  }
</script>

<div class="page-head">
  <div>
    <h1>Account</h1>
    <p class="desc">{me ? me.user.username : ''}</p>
  </div>
</div>

{#if me?.quota.limit != null}
  <p class="card quota">{me.quota.used} of {me.quota.limit} pages used this month</p>
{/if}

<section aria-labelledby="pw">
  <h2 id="pw">Password</h2>
  <form class="card narrow" onsubmit={changePassword}>
    <label for="cur">Current password</label>
    <input id="cur" type="password" bind:value={current} autocomplete="current-password" required />
    <label for="new">New password</label>
    <input id="new" type="password" bind:value={next} autocomplete="new-password" minlength="8" required />
    {#if pwError}<p role="alert" class="error">{pwError}</p>{/if}
    {#if pwMsg}<p role="status">{pwMsg}</p>{/if}
    <button disabled={pwBusy}>Save password</button>
  </form>
</section>

<section aria-labelledby="tok">
  <h2 id="tok">API tokens</h2>
  <p class="muted">For Home Assistant or scripts: send <code>Authorization: Bearer &lt;token&gt;</code>. A token can do everything you can.</p>
  {#if created}
    <div class="card narrow new-token" role="status">
      <strong>Copy this token now. It won't be shown again.</strong>
      <code class="secret">{created}</code>
      <div class="actions">
        <button class="secondary" aria-label="Copy token" onclick={copy}><Icon name="copy" />Copy</button>
        <button onclick={() => (created = null)}>Done</button>
      </div>
      {#if copied}<p class="muted">{copied}</p>{/if}
    </div>
  {/if}
  {#if tokensError}<p role="alert" class="error">{tokensError}</p>{/if}
  {#if !tokensError && tokens.length === 0}<p class="muted">No tokens yet.</p>{/if}
  <ul class="card-grid tokens">
    {#each tokens as t (t.id)}
      <li class="card">
        <span class="icon-box"><Icon name="key" /></span>
        <div class="grow">
          <strong>{t.name}</strong>
          <div class="muted">Created {date(t.created_at)}{' · '}{t.last_used_at ? `last used ${date(t.last_used_at)}` : 'never used'}</div>
        </div>
        <button class="secondary sm" aria-label={`Revoke ${t.name}`} onclick={() => askRevoke(t)}><Icon name="trash" />Revoke</button>
      </li>
    {/each}
  </ul>
  <form class="card narrow" onsubmit={createToken}>
    <label for="token-name">Token name</label>
    <input id="token-name" bind:value={tokenName} maxlength="64" autocomplete="off" placeholder="Home Assistant" required />
    {#if createError}<p role="alert" class="error">{createError}</p>{/if}
    <button disabled={creating || tokenName.trim() === ''}><Icon name="plus" />Create token</button>
  </form>
</section>

{#if revoking}
  <dialog bind:this={revokeDlg} aria-labelledby="revoke-title" onclose={closeRevoke}>
    <form onsubmit={revoke}>
      <h2 id="revoke-title">Revoke {revoking.name}?</h2>
      <p>Anything using this token stops working.</p>
      {#if revokeError}<p role="alert" class="error">{revokeError}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => revokeDlg?.close()}>Cancel</button>
        <button type="submit" class="danger" disabled={revokeBusy}>Revoke</button>
      </div>
    </form>
  </dialog>
{/if}

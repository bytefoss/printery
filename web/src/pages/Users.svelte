<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { ApiError, request } from '../lib/api'
  import { displayName } from '../lib/me'
  import Icon from '../components/Icon.svelte'

  type Role = 'admin' | 'user'
  type Row = {
    id: number; username: string; role: Role; isGuest: boolean
    monthly_page_quota: number | null; pages_this_month: number; created_at: string
  }
  // dialog state: add, edit or delete one user
  type Mode = { kind: 'add' } | { kind: 'edit'; u: Row } | { kind: 'delete'; u: Row }

  let users = $state<Row[]>([])
  let listError = $state('')
  let mode = $state<Mode | null>(null)
  let name = $state('')
  let pw = $state('')
  let role = $state<Role>('user')
  let quota = $state<number | string | null>('') // empty ('' or null from the number binding) = no limit
  let error = $state('')
  let busy = $state(false)
  let dlg = $state<HTMLDialogElement>()
  let opener: Element | null = null

  const usage = (u: Row) =>
    u.role === 'admin' ? 'No limit'
      : u.monthly_page_quota == null ? `No limit · ${u.pages_this_month} pages this month`
      : `${u.pages_this_month} of ${u.monthly_page_quota} pages this month`
  const quotaValue = () => (quota == null || String(quota).trim() === '' ? null : Number(quota))

  async function load() {
    try {
      users = await request<Row[]>('GET', '/users')
      listError = ''
    } catch {
      listError = "Couldn't load users."
    }
  }
  onMount(load)

  function open(m: Mode) {
    opener = document.activeElement
    mode = m
    error = ''
    pw = ''
    name = ''
    role = m.kind === 'add' ? 'user' : m.u.role
    quota = m.kind === 'add' || m.u.monthly_page_quota == null ? '' : String(m.u.monthly_page_quota)
    tick().then(() => dlg?.showModal())
  }
  function close() {
    mode = null
    ;(opener as HTMLElement | null)?.focus()
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    if (!mode) return
    busy = true
    error = ''
    try {
      if (mode.kind === 'add') {
        await request('POST', '/users', { username: name.trim(), password: pw, role, monthly_page_quota: quotaValue() })
      } else if (mode.kind === 'edit') {
        const u = mode.u
        const patch: Record<string, unknown> = {}
        if (role !== u.role) patch.role = role
        if (quotaValue() !== u.monthly_page_quota) patch.monthly_page_quota = quotaValue()
        if (pw) patch.password = pw
        if (Object.keys(patch).length) await request('PATCH', `/users/${u.id}`, patch)
      } else {
        await request('DELETE', `/users/${mode.u.id}`)
      }
      dlg?.close()
      await load()
    } catch (err) {
      error = err instanceof ApiError && err.status < 500 ? err.message : 'Something went wrong. Try again.'
    } finally {
      busy = false
    }
  }
</script>

<div class="page-head">
  <div>
    <h1>Users</h1>
    <p class="desc">People who can print, and how many pages they get each month.</p>
  </div>
  <button onclick={() => open({ kind: 'add' })}><Icon name="plus" />Add user</button>
</div>

{#if listError}<p role="alert" class="error">{listError}</p>{/if}
<ul class="card-grid users">
  {#each users as u (u.id)}
    <li class="card">
      <span class="icon-box"><Icon name="user" /></span>
      <div class="grow">
        <strong>{displayName(u)}</strong>
        <span class="badge">{u.role === 'admin' ? 'Admin' : 'User'}</span>
        <div class="muted">{usage(u)}</div>
      </div>
      <div class="card-actions">
        <button class="secondary sm" aria-label={`Edit ${u.username}`} onclick={() => open({ kind: 'edit', u })}><Icon name="pencil" />Edit</button>
        {#if !u.isGuest}
          <button class="secondary sm" aria-label={`Delete ${u.username}`} onclick={() => open({ kind: 'delete', u })}><Icon name="trash" />Delete</button>
        {/if}
      </div>
    </li>
  {/each}
</ul>

{#snippet roleField(id: string)}
  <label for={id}>Role</label>
  <select {id} bind:value={role}><option value="user">User</option><option value="admin">Admin</option></select>
{/snippet}

{#snippet quotaField(id: string)}
  <label for={id}>Monthly page limit</label>
  <input {id} type="number" min="0" max="1000000" step="1" inputmode="numeric" bind:value={quota} placeholder="No limit" />
  <p class="muted hint">Empty means no limit. Admins never have a limit.</p>
{/snippet}

{#if mode}
  <dialog bind:this={dlg} aria-labelledby="u-title" onclose={close}>
    <form onsubmit={submit}>
      {#if mode.kind === 'add'}
        <h2 id="u-title">Add user</h2>
        <label for="nu-name">Username</label>
        <input id="nu-name" bind:value={name} maxlength="64" pattern="[A-Za-z0-9._\-]+" autocapitalize="none" autocomplete="off" required />
        <label for="nu-pw">Password</label>
        <input id="nu-pw" type="password" bind:value={pw} minlength="8" autocomplete="new-password" required />
        {@render roleField("nu-role")}
        {@render quotaField('nu-quota')}
      {:else if mode.kind === 'edit'}
        <h2 id="u-title">Edit {displayName(mode.u)}</h2>
        {#if !mode.u.isGuest}
          {@render roleField("eu-role")}
        {/if}
        {@render quotaField('eu-quota')}
        {#if !mode.u.isGuest}
          <label for="eu-pw">New password</label>
          <input id="eu-pw" type="password" bind:value={pw} minlength="8" autocomplete="new-password" placeholder="Leave empty to keep" />
          <p class="muted hint">Setting a password signs them out everywhere and revokes their API tokens.</p>
        {/if}
      {:else}
        <h2 id="u-title">Delete {mode.u.username}?</h2>
        <p>They can't log in any more. Their past jobs stay in the history; their uploaded files are deleted.</p>
      {/if}
      {#if error}<p role="alert" class="error">{error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => dlg?.close()}>Cancel</button>
        {#if mode.kind === 'delete'}
          <button type="submit" class="danger" disabled={busy}>Delete</button>
        {:else}
          <button type="submit" disabled={busy}>{mode.kind === 'add' ? 'Add user' : 'Save'}</button>
        {/if}
      </div>
    </form>
  </dialog>
{/if}

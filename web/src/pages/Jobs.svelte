<script lang="ts">
  import { onMount } from 'svelte'
  import { ApiError, request } from '../lib/api'
  import { connect, merge, type Job } from '../lib/jobsStream'
  import Icon from '../components/Icon.svelte'

  let { isAdmin, userId }: { isAdmin: boolean; userId?: number } = $props()

  const PAGE = 50 // internal/jobs defaultLimit: a shorter page is the last one
  const NETWORK_OWNER = 'Network (AirPrint)' // internal/jobs NetworkOwner; not a valid username
  const stateText = { queued: 'Queued', printing: 'Printing', done: 'Done', failed: 'Failed', cancelled: 'Cancelled' }

  let scope = $state<'mine' | 'all'>('mine')
  let jobs = $state<Job[]>([])
  let more = $state(false)
  let loading = $state(true)
  let listError = $state('')
  let actionError = $state('')
  let busy = $state<Record<number, boolean>>({})
  let gone = $state<Record<number, boolean>>({}) // reprint said 410: the file is deleted

  const reprintable = (j: Job) => j.printer_id !== null && j.file_available && !gone[j.id]
  const hasActions = $derived(jobs.some((j) => j.state === 'queued' || j.state === 'printing' || reprintable(j)))

  let seq = 0
  let gotFirst = false // after the first page, loads merge so a newer SSE update isn't overwritten
  async function load(before?: number, mergeIn = false) {
    const n = ++seq
    loading = true
    listError = ''
    try {
      const page = await request<Job[]>('GET', `/jobs?scope=${scope}${before ? `&before=${before}` : ''}`)
      if (n !== seq) return
      jobs = before || mergeIn ? page.reduce(merge, jobs) : page
      if (!before && (!mergeIn || !gotFirst)) more = page.length >= PAGE
      gotFirst = true
    } catch {
      if (n === seq) listError = "Couldn't load jobs."
    } finally {
      if (n === seq) loading = false
    }
  }
  const setScope = (s: 'mine' | 'all') => {
    scope = s
    load()
  }

  onMount(() => {
    load(undefined, true)
    // SSE sends admins everything, so "Mine" is filtered here.
    return connect(
      (j) => { if (scope === 'all' || j.user_id === userId) jobs = merge(jobs, j) },
      () => load(undefined, true), // events may have been missed while disconnected
    )
  })

  async function act(j: Job, what: 'cancel' | 'reprint') {
    busy[j.id] = true
    actionError = ''
    try {
      const r = await request<Job[] | undefined>('POST', `/jobs/${j.id}/${what}`)
      if (what === 'reprint') jobs = (r ?? []).reduce(merge, jobs)
    } catch (e) {
      const s = e instanceof ApiError ? e.status : 0
      if (what === 'cancel' && s === 409) {
        actionError = 'This job has already finished.'
        load(undefined, true)
      } else if (what === 'reprint' && s === 410) gone[j.id] = true
      else if (s === 404) actionError = 'This job no longer exists.'
      else actionError = e instanceof ApiError && s >= 400 && s < 500 ? e.message : 'Something went wrong. Try again.'
    } finally {
      busy[j.id] = false
    }
  }
</script>

<div class="page-head">
  <div>
    <h1>Jobs</h1>
    <p class="desc">{scope === 'all' ? "Everyone's print jobs, newest first." : 'Your print jobs, newest first.'}</p>
  </div>
  {#if isAdmin}
    <div class="seg" role="group" aria-label="Which jobs">
      <button type="button" aria-pressed={scope === 'mine'} onclick={() => setScope('mine')}>Mine</button>
      <button type="button" aria-pressed={scope === 'all'} onclick={() => setScope('all')}>All</button>
    </div>
  {/if}
</div>

{#if actionError}<p role="alert" class="error">{actionError}</p>{/if}
{#if listError}
  <p role="alert" class="error">{listError}</p>
  <button onclick={() => load()}>Retry</button>
{:else if !loading && jobs.length === 0}
  <p class="muted">No jobs yet.</p>
{/if}

{#if jobs.length}
  <table class="jobs">
    <thead>
      <tr>
        <th>File</th><th>Printer</th>{#if scope === 'all'}<th>User</th>{/if}<th>Status</th><th>When</th>
        {#if hasActions}<th><span class="sr-only">Actions</span></th>{/if}
      </tr>
    </thead>
    <tbody>
      {#each jobs as j (j.id)}
        <tr>
          <td class="file">
            <strong>{j.file_name}</strong>
            {#if j.reason}<div class={j.state === 'failed' ? 'error' : 'muted'}>{j.reason}</div>{/if}
            {#if j.username === NETWORK_OWNER}<div class="muted">Printed over the network</div>
            {:else if j.printer_id !== null && !reprintable(j)}<div class="muted">Original file deleted</div>{/if}
          </td>
          <td class="meta">{j.printer_id === null ? 'Removed printer' : j.printer_name}</td>
          {#if scope === 'all'}<td class="meta user">{j.username}</td>{/if}
          <td class="status"><span class="badge {j.state}">{stateText[j.state] ?? j.state}</span></td>
          <td class="meta when"><time datetime={j.created_at}>{new Date(j.created_at).toLocaleString()}</time></td>
          {#if hasActions}
            <td class="acts">
              {#if j.state === 'queued' || j.state === 'printing'}
                <button class="secondary sm" disabled={busy[j.id]} aria-label={`Cancel ${j.file_name}`} onclick={() => act(j, 'cancel')}><Icon name="x" />Cancel</button>
              {/if}
              {#if reprintable(j)}
                <button class="secondary sm" disabled={busy[j.id]} aria-label={`Reprint ${j.file_name}`} onclick={() => act(j, 'reprint')}><Icon name="rotate-ccw" />Reprint</button>
              {/if}
            </td>
          {/if}
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
{#if more && !listError}
  <button class="secondary load-more" disabled={loading} onclick={() => load(jobs[jobs.length - 1].id)}>Load more</button>
{/if}

<script lang="ts">
  import { onMount, type Component } from 'svelte'
  import { request, unauthorized } from './lib/api'
  import { go, route, type RouteName } from './lib/router'
  import Setup from './pages/Setup.svelte'
  import Login from './pages/Login.svelte'
  import Print from './pages/Print.svelte'
  import Jobs from './pages/Jobs.svelte'
  import Printers from './pages/Printers.svelte'
  import Account from './pages/Account.svelte'
  import Brand from './components/Brand.svelte'
  import InstallHint from './components/InstallHint.svelte'
  import Icon, { type IconName } from './components/Icon.svelte'
  import { displayName, loadMe, type Me } from './lib/me'
  import { hasShared } from './lib/share'

  // on demand: keeps the first load small
  const loadScan = () => import('./pages/Scan.svelte')
  const loadUsers = () => import('./pages/Users.svelte')

  let me = $state<Me | null>(null)
  const user = $derived(me?.user ?? null)
  const isAdmin = $derived(user?.role === 'admin' && !me?.bypassed)
  let ready = $state(false)
  let failed = $state('')

  // Decide the first route: setup needed -> #/setup, no session -> #/login, else stay.
  async function boot() {
    failed = ''
    try {
      const s = await request<{ needed: boolean }>('GET', '/setup/status')
      if (s.needed) return go('setup')
      me = await loadMe()
      // a trusted-network guest may open #/login on purpose; everyone else leaves setup/login
      if ($route.name === 'setup' || ($route.name === 'login' && !me.bypassed)) go('printers')
    } catch (e) {
      // 401/409 already redirected; anything else is a real failure
      const status = (e as { status?: number }).status
      if (status !== 401) failed = status ? (e as Error).message : "Can't reach Printery. Check that you're on its network and that it's running."
    } finally {
      ready = true
    }
  }
  onMount(() => {
    boot()
    // a 401 after boot: api.ts already set #/login; drop the session so Login shows
    return unauthorized.subscribe((n) => { if (n) me = null })
  })

  async function signedIn() {
    const next = (await hasShared()) ? 'print' : 'printers'
    me = await loadMe().catch(() => null)
    go(next)
  }

  async function logout() {
    await request('POST', '/auth/logout').catch(() => {})
    me = null
    go('login')
    boot() // on a trusted network the guest takes over again
  }

  type Tab = { name: RouteName; label: string; icon: IconName }
  const tabs: Tab[] = $derived([
    { name: 'print', label: 'Print', icon: 'upload' },
    { name: 'scan', label: 'Scan', icon: 'scan' },
    { name: 'jobs', label: 'Jobs', icon: 'list' },
    { name: 'printers', label: 'Devices', icon: 'printer' },
    ...(isAdmin ? [{ name: 'users', label: 'Users', icon: 'users' } as Tab] : []),
  ])
</script>

{#snippet lazy(load: () => Promise<{ default: Component<{ isAdmin: boolean }> | Component }>)}
  {#await load()}
    <p class="muted">Loading…</p>
  {:then m}
    {@const Page = m.default as Component<{ isAdmin: boolean }>}
    <Page {isAdmin} />
  {:catch}
    <!-- the server was updated while this page was open, or it can't be reached -->
    <p role="alert" class="error">Couldn't load this page.</p>
    <button onclick={() => location.reload()}>Reload</button>
  {/await}
{/snippet}

{#if !ready}
  <div class="center"><Brand /><p class="muted">Loading…</p></div>
{:else if failed}
  <div class="center">
    <Brand />
    <p role="alert" class="error">{failed}</p>
    <button onclick={boot}>Retry</button>
  </div>
{:else if !user}
  <!-- Tasks 15-16: signed-out pages only -->
  {#if $route.name === 'setup'}
    <Setup {signedIn} />
  {:else}
    <Login {signedIn} />
  {/if}
{:else}
  <div class="shell">
    <!-- phones: top bar; desktop: the sidebar carries brand and user instead -->
    <header class="topbar">
      <Brand />
      {#if me?.bypassed}
        <span class="top-user muted">{displayName(user)}</span>
        <button class="ghost" aria-label="Log in" onclick={() => go('login')}><Icon name="log-in" size={18} /></button>
      {:else}
        <a class="top-user muted" href="#/account">{user.username}</a>
        <button class="ghost" aria-label="Log out" onclick={logout}><Icon name="log-out" size={18} /></button>
      {/if}
    </header>
    <aside class="sidebar">
      <div class="side-brand"><Brand /></div>
      <nav class="tabs" aria-label="Main">
        {#each tabs as t}
          <a href={'#/' + t.name} aria-current={$route.name === t.name ? 'page' : undefined}><Icon name={t.icon} size={18} /><span>{t.label}</span></a>
        {/each}
      </nav>
      <div class="side-user">
        {#if me?.bypassed}
          <div class="grow"><strong>{displayName(user)}</strong><div class="muted">Not logged in</div></div>
          <button class="ghost sm" onclick={() => go('login')}><Icon name="log-in" />Log in</button>
        {:else}
          <div class="grow">
            <a class="side-name" href="#/account" aria-current={$route.name === 'account' ? 'page' : undefined}><strong>{user.username}</strong></a>
            <div class="muted">{isAdmin ? 'Admin' : 'User'}</div>
          </div>
          <button class="ghost sm" onclick={logout}><Icon name="log-out" />Log out</button>
        {/if}
      </div>
    </aside>
    <main>
      <InstallHint />
      {#if $route.name === 'login' && me?.bypassed}
        <Login {signedIn} />
      {:else if $route.name === 'print'}
        <Print />
      {:else if $route.name === 'scan'}
        {@render lazy(loadScan)}
      {:else if $route.name === 'jobs'}
        <Jobs {isAdmin} userId={user.id} />
      {:else if $route.name === 'users' && isAdmin}
        {@render lazy(loadUsers)}
      {:else if $route.name === 'account' && !me?.bypassed}
        <Account />
      {:else}
        <Printers {isAdmin} />
      {/if}
    </main>
  </div>
{/if}

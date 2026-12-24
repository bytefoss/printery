// Service worker: keeps the app shell (page, scripts, styles) so an installed app starts without
// the server. It never stores API data, and documents only when another app shares them: those
// wait in printery-share until the Print page takes them (web/src/lib/share.ts).
// Registered as /sw.js?v=<main script>, so every new build installs a new worker and a new cache.
const SHELL = 'printery-shell-' + new URL(self.location).searchParams.get('v')
const SHARE = 'printery-share'

self.addEventListener('install', (e) => {
  self.skipWaiting()
  // Best effort: without this the first offline start fails, nothing else.
  e.waitUntil(precache().catch(() => {}))
})

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const name of await caches.keys()) {
      if (name !== SHELL && name !== SHARE) await caches.delete(name)
    }
    await self.clients.claim()
  })())
})

self.addEventListener('fetch', (e) => {
  const req = e.request
  const url = new URL(req.url)
  if (url.origin !== self.location.origin) return
  if (req.method === 'POST' && url.pathname === '/share-target') return e.respondWith(share(req))
  if (req.method !== 'GET') return
  if (url.pathname.startsWith('/assets/')) e.respondWith(asset(e))
  else if (req.mode === 'navigate' && !url.pathname.startsWith('/api/') && url.pathname !== '/healthz') e.respondWith(page(e))
})

// A tunnel's login page or an error page must not be kept as the app.
const isApp = (res) => res.ok && !res.redirected && (res.headers.get('Content-Type') ?? '').startsWith('text/html')

async function precache() {
  const res = await fetch('/')
  if (!isApp(res)) return
  const cache = await caches.open(SHELL)
  const html = await res.clone().text()
  await cache.put('/', res)
  await Promise.all([...html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map(async ([, path]) => {
    const file = await fetch(path)
    if (file.ok) await cache.put(path, file)
  }))
}

// Every page is the same single-page app, so it is stored once, as /.
async function page(e) {
  const cache = await caches.open(SHELL)
  try {
    const res = await fetch(e.request)
    if (isApp(res)) keep(e, cache, '/', res)
    return res
  } catch (err) {
    const stored = await cache.match('/')
    if (stored) return stored
    throw err
  }
}

// Asset names carry a hash of their content, so a stored one never goes stale.
async function asset(e) {
  const cache = await caches.open(SHELL)
  const stored = await cache.match(e.request)
  if (stored) return stored
  const res = await fetch(e.request)
  if (res.ok) keep(e, cache, e.request, res)
  return res
}

// Android's share menu posts the files here. Keeping them in the browser lets them survive a login.
async function share(req) {
  const answer = (path) => Response.redirect(new URL(path, self.location).href, 303)
  await caches.delete(SHARE)
  try {
    const files = (await req.formData()).getAll('files').filter((f) => typeof f !== 'string' && (f.name || f.size))
    if (!files.length) throw new Error('no files')
    const cache = await caches.open(SHARE)
    await Promise.all(files.map((f, i) => cache.put('/share/' + i, new Response(f, {
      headers: {
        'Content-Type': f.type || 'application/octet-stream',
        'X-Name': encodeURIComponent(f.name), 'X-Time': String(Date.now()),
      },
    }))))
    return answer('/#/print')
  } catch { // nothing usable shared, or the storage is full
    await caches.delete(SHARE)
    return answer('/#/print?share=failed')
  }
}

const keep = (e, cache, key, res) => e.waitUntil(cache.put(key, res.clone()).catch(() => {}))

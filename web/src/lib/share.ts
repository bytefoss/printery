// Files that Android's share menu handed to the service worker (web/public/sw.js), kept in the
// browser until the Print page takes them. They survive a login in between.
const CACHE = 'printery-share'
const MAX_AGE = 3_600_000 // a forgotten share must not turn up days later

async function waiting(): Promise<Response[]> {
  if (!globalThis.caches) return [] // plain HTTP
  try {
    const cache = await caches.open(CACHE)
    const index = (r: Request) => Number(r.url.split('/').pop())
    const keys = [...(await cache.keys())].sort((a, b) => index(a) - index(b))
    const found = await Promise.all(keys.map((k) => cache.match(k)))
    return found.filter((r) => r !== undefined).filter((r) => Date.now() - Number(r.headers.get('X-Time')) < MAX_AGE)
  } catch {
    return [] // storage blocked: the same as nothing shared
  }
}

export const hasShared = async (): Promise<boolean> => (await waiting()).length > 0

/** Empties the stash; [] when there is none. */
export async function takeShared(): Promise<File[]> {
  const files = await Promise.all((await waiting()).map(async (r) =>
    new File([await r.blob()], decodeURIComponent(r.headers.get('X-Name') ?? 'file'), { type: r.headers.get('Content-Type') ?? '' })))
  if (globalThis.caches) await caches.delete(CACHE).catch(() => {})
  return files
}

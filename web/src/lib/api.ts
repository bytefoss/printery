import { writable } from 'svelte/store'

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public retryAfter?: number, // seconds, from the Retry-After header (429)
  ) {
    super(message)
  }
}

// Bumps on every 401 outside /auth/login, so the app can drop its signed-in state.
export const unauthorized = writable(0)

// Exact text of the backend's "setup required" 409 (internal/auth/middleware.go).
const SETUP_REQUIRED = 'setup required'

export async function request<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const headers = new Headers({ 'X-Requested-With': 'printery' })
  const form = body instanceof FormData // the browser sets the multipart boundary itself
  if (body !== undefined && !form) headers.set('Content-Type', 'application/json')
  const res = await fetch('/api/v1' + path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : form ? body : JSON.stringify(body),
  })
  if (res.ok) {
    if (res.status === 204) return undefined as T
    try {
      return (await res.json()) as T
    } catch {
      throw new ApiError(res.status, 'unexpected response from server') // e.g. a tunnel's HTML page
    }
  }

  const data = await res.json().catch(() => null)
  const message = typeof data?.error === 'string' ? data.error : res.statusText || 'request failed'
  if (res.status === 409 && message === SETUP_REQUIRED) location.hash = '#/setup'
  else if (res.status === 401 && path !== '/auth/login') {
    location.hash = '#/login'
    unauthorized.update((n) => n + 1)
  }
  const ra = Number(res.headers.get('Retry-After'))
  throw new ApiError(res.status, message, ra > 0 ? ra : undefined)
}

export type Uploaded = { id: string; name: string; kind: string; pages: number; size: number }

// One file per request, so progress and errors are per file (fetch has no upload progress).
export function upload(file: File, onProgress: (fraction: number) => void, signal?: AbortSignal): Promise<Uploaded> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/v1/files')
    xhr.setRequestHeader('X-Requested-With', 'printery')
    xhr.withCredentials = true
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total) }
    xhr.onerror = () => reject(new ApiError(0, "Couldn't reach the server."))
    xhr.onabort = () => reject(new DOMException("Upload cancelled", "AbortError"))
    signal?.addEventListener("abort", () => xhr.abort())
    xhr.onload = () => {
      let data: unknown = null
      try { data = JSON.parse(xhr.responseText) } catch { /* not JSON, e.g. a tunnel's HTML page */ }
      if (xhr.status >= 200 && xhr.status < 300 && Array.isArray(data) && data[0]) return resolve(data[0] as Uploaded)
      const msg = (data as { error?: unknown } | null)?.error
      if (xhr.status === 401) {
        location.hash = '#/login'
        unauthorized.update((n) => n + 1)
      }
      reject(new ApiError(xhr.status, typeof msg === 'string' ? msg : 'unexpected response from server'))
    }
    const fd = new FormData()
    fd.append('file', file)
    xhr.send(fd)
  })
}

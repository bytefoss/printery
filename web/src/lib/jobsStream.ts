// Field names match internal/ipp.Capabilities, internal/jobs.Options and internal/jobs.Job JSON tags.
export type Capabilities = {
  make_model?: string
  sides?: string[]
  color_modes?: string[]
  media?: string[]
  media_default?: string
  max_copies?: number
  number_up?: number[]
  qualities?: number[]
  orientations?: number[]
  fit_to_page?: boolean
  collate?: boolean
}
export type Options = {
  copies?: number
  page_ranges?: string
  sides?: string
  color_mode?: string
  media?: string
  orientation?: number
  number_up?: number
  fit_to_page?: boolean
  collate?: boolean
  quality?: number
}
export type Job = {
  id: number
  user_id: number | null
  username: string
  printer_id: string | null // null once the printer is removed
  printer_name: string
  file_id: string | null
  file_name: string
  file_available: boolean
  options: Options
  state: 'queued' | 'printing' | 'done' | 'failed' | 'cancelled'
  reason: string
  created_at: string
  updated_at: string
}

// Replace by id, else insert; the list stays newest first (ids grow with time).
export function merge(list: Job[], job: Job): Job[] {
  const i = list.findIndex((j) => j.id === job.id)
  if (i >= 0) return list.map((j, k) => (k === i ? job : j))
  return [...list, job].sort((a, b) => b.id - a.id)
}

// EventSource retries network drops itself, but gives up for good after a non-200 (expired session,
// a proxy answering 502/503 during a restart). Then we reconnect ourselves with backoff.
// onReconnect runs on every open (also the first, to close the gap since the initial fetch) and before each retry.
export function connect(onJob: (j: Job) => void, onReconnect: () => void): () => void {
  let es: EventSource
  let timer: ReturnType<typeof setTimeout> | undefined
  let delay = 2000
  let stopped = false
  const open = () => {
    const s = new EventSource('/api/v1/jobs/events')
    es = s
    s.addEventListener('job', (e) => onJob(JSON.parse((e as MessageEvent).data)))
    s.onopen = () => {
      delay = 2000
      onReconnect()
    }
    s.onerror = () => {
      if (s.readyState !== 2 /* CLOSED */ || stopped) return // still CONNECTING: the browser retries
      timer = setTimeout(() => {
        if (stopped) return
        onReconnect() // goes through request(), so a 401 sends the user to login
        open()
      }, delay)
      delay = Math.min(delay * 2, 30000)
    }
  }
  open()
  return () => {
    stopped = true
    clearTimeout(timer)
    es.close()
  }
}

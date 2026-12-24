import type { Capabilities, Options } from './jobsStream'

export const get = (k: string) => {
  try { return localStorage.getItem(k) } catch { return null } // private mode
}
export const set = (k: string, v: string) => {
  try { localStorage.setItem(k, v) } catch { /* private mode: nothing to remember */ }
}

export const lastPrinter = () => get('printery.printer')
export const saveLastPrinter = (id: string) => set('printery.printer', id)
export const saveOpts = (printerId: string, o: Options) => {
  const { page_ranges: _, ...rest } = o // ranges are per document
  set('printery.opts.' + printerId, JSON.stringify(rest))
}

// The printer's defaults, then this person's saved choices on top, minus whatever the printer no
// longer offers. Page ranges are per document, never saved and never a default.
export function loadOpts(printerId: string, caps: Capabilities | null, defaults?: Options | null): Options {
  if (!caps) return {}
  let saved: Options
  try { saved = JSON.parse(get('printery.opts.' + printerId) ?? '{}') ?? {} } catch { saved = {} }
  const s: Options = { ...(defaults ?? {}), ...saved }
  const o: Options = {}
  if (s.sides && caps.sides?.includes(s.sides)) o.sides = s.sides
  if (s.color_mode && caps.color_modes?.includes(s.color_mode)) o.color_mode = s.color_mode
  if (s.media && caps.media?.includes(s.media)) o.media = s.media
  if (s.orientation && caps.orientations?.includes(s.orientation)) o.orientation = s.orientation
  if (s.number_up && caps.number_up?.includes(s.number_up)) o.number_up = s.number_up
  if (s.quality && caps.qualities?.includes(s.quality)) o.quality = s.quality
  if (s.copies && s.copies >= 1 && s.copies <= (caps.max_copies || 1)) o.copies = s.copies
  if (s.fit_to_page && caps.fit_to_page) o.fit_to_page = true
  if (s.collate && caps.collate) o.collate = true
  return o
}

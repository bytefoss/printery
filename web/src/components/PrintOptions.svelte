<script lang="ts">
  import { checkRanges, type FileInfo } from '../lib/ranges'
  import { colorLabel, mediaLabel, orientationLabel, qualityLabel, sidesLabel } from '../lib/labels'
  import type { Capabilities, Options } from '../lib/jobsStream'

  type Choice = { v: string | number; t: string }
  let { capabilities, pages, value = $bindable({}), ranges = true }: {
    capabilities: Capabilities
    pages: number | FileInfo[] // page count, or each chosen file so an error can name it
    value?: Options
    ranges?: boolean // false for printer defaults: page ranges belong to a document
  } = $props()

  const files = $derived(typeof pages === 'number' ? [{ name: '', pages }] : pages)
  const rangeError = $derived.by(() => {
    const r = checkRanges(value.page_ranges ?? '', files)
    return 'error' in r ? r.error : ''
  })
  const set = (patch: Options) => { value = { ...value, ...patch } }
  // A control only helps when there is a choice to make.
  const many = <T,>(l?: T[]) => (l && l.length > 1 ? l : null)
  // svelte-ignore state_referenced_locally -- only seeds the field; typing owns it afterwards
  let copiesText = $state(String(value.copies || 1))
  const maxCopies = $derived(capabilities.max_copies ?? 1)
</script>

{#snippet pick(key: keyof Options, label: string, items: Choice[], def = 'Printer default')}
  <div class="field">
  <label for={key}>{label}</label>
  <select
    id={key}
    value={value[key] ?? ''}
    onchange={(e) => {
      const raw = e.currentTarget.value
      set({ [key]: raw === '' ? undefined : typeof items[0].v === 'number' ? Number(raw) : raw })
    }}
  >
    <option value="">{def}</option>
    {#each items as c}<option value={c.v}>{c.t}</option>{/each}
  </select>
  </div>
{/snippet}

<div class="options">
  {#if maxCopies > 1}
    <div class="field">
    <label for="copies">Copies</label>
    <input
      id="copies" type="number" inputmode="numeric" min="1" max={maxCopies}
      value={copiesText}
      oninput={(e) => {
        copiesText = e.currentTarget.value // never rewrite what the user is typing
        const n = Math.floor(Number(copiesText))
        set({ copies: copiesText !== '' && n >= 1 ? Math.min(n, maxCopies) : undefined })
      }}
    />
    </div>
  {/if}

  {#if ranges}
  <div class="field">
  <label for="page-ranges">Pages</label>
  <input
    id="page-ranges" value={value.page_ranges ?? ''} placeholder="All pages, or like 1-3,5"
    autocomplete="off" autocapitalize="none" aria-invalid={rangeError ? 'true' : undefined}
    aria-describedby={rangeError ? 'page-ranges-err' : undefined}
    oninput={(e) => set({ page_ranges: e.currentTarget.value })}
  />
  {#if rangeError}<p id="page-ranges-err" role="alert" class="error">{rangeError}</p>{/if}
  </div>
  {/if}

  {#if many(capabilities.sides)}
    {@render pick('sides', 'Sides', capabilities.sides!.map((v) => ({ v, t: sidesLabel(v) })))}
  {/if}
  {#if many(capabilities.color_modes)}
    {@render pick('color_mode', 'Color', capabilities.color_modes!.map((v) => ({ v, t: colorLabel(v) })))}
  {/if}
  {#if many(capabilities.media)}
    {@render pick(
      'media', 'Paper size', capabilities.media!.map((v) => ({ v, t: mediaLabel(v) })),
      capabilities.media_default ? `Default (${mediaLabel(capabilities.media_default)})` : 'Printer default',
    )}
  {/if}
  {#if many(capabilities.orientations)}
    {@render pick('orientation', 'Orientation', capabilities.orientations!.map((v) => ({ v, t: orientationLabel(v) })))}
  {/if}
  {#if many(capabilities.number_up)}
    {@render pick('number_up', 'Pages per sheet', capabilities.number_up!.map((v) => ({ v, t: String(v) })))}
  {/if}
  {#if many(capabilities.qualities)}
    {@render pick('quality', 'Quality', capabilities.qualities!.map((v) => ({ v, t: qualityLabel(v) })))}
  {/if}

  {#if capabilities.fit_to_page}
    <label class="check"><input type="checkbox" checked={!!value.fit_to_page} onchange={(e) => set({ fit_to_page: e.currentTarget.checked })} /> Fit to page</label>
  {/if}
  {#if capabilities.collate}
    <label class="check"><input type="checkbox" checked={!!value.collate} onchange={(e) => set({ collate: e.currentTarget.checked })} /> Collate copies</label>
  {/if}
</div>

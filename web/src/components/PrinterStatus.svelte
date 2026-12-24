<script lang="ts" module>
  export type Status = {
    state: string
    reasons: { code: string; label: string; severity: 'error' | 'warning' }[]
    markers: { name: string; level: number; color: string }[]
  }
  const stateLabel: Record<string, string> = { idle: 'Idle', printing: 'Printing', stopped: 'Stopped', offline: 'Offline' }
</script>

<script lang="ts">
  import Icon from './Icon.svelte'
  let { status }: { status: Status } = $props()
</script>

<div class="status">
  <span class="badge {status.state}">{stateLabel[status.state] ?? 'Unknown'}</span>
  {#each status.reasons as r (r.code)}
    <span class="reason {r.severity}"><Icon name="alert" size={14} />{r.label}</span>
  {/each}
  {#if status.markers.length}
    <ul class="ink">
      {#each status.markers as m, i (i)}
        <li>
          {#if m.level >= 0}
            <!-- the colour is decoration; the label carries the meaning -->
            <meter min="0" max="100" value={m.level} aria-label={`${m.name} ${m.level}%`} style:--ink={m.color || 'currentColor'}></meter>
            <span>{m.name} {m.level}%</span>
          {:else}
            <span>{m.name}: level unknown</span>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</div>

<script>
  import { t } from '../../stores/i18n.svelte.js';
  import { themeStore } from '../../stores/theme.svelte.js';
  import { p3m as p3mApi } from '../../api/p3m.js';
  import MermaidBlockView from '../../editors/MermaidBlockView.svelte';
  import IconChevronRight from '@lucide/svelte/icons/chevron-right';

  /** 'project' | 'programme' — selects which endpoint to query. */
  let { entityType = 'project', id = null, defaultOpen = false } = $props();

  let open = $state(defaultOpen);
  /** @type {any} */
  let data = $state(null);
  let loading = $state(false);
  /** @type {{message: string, itemIds: number[]}} */
  let error = $state(null);

  async function load() {
    if (id === null || id === undefined) return;
    loading = true;
    error = null;
    try {
      data =
        entityType === 'programme'
          ? await p3mApi.getProgrammeCriticalPath(id)
          : await p3mApi.getProjectCriticalPath(id);
    } catch (e) {
      // Cycle errors arrive as API error strings; display them verbatim.
      const ids = e?.body?.item_ids;
      data = null;
      error = { message: e?.message || String(e), itemIds: Array.isArray(ids) ? ids : [] };
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    // Reload whenever the target entity changes.
    const targetId = id;
    if (targetId !== null && targetId !== undefined) load();
  });

  const tasks = $derived(data?.tasks ?? []);
  const deps = $derived(data?.dependencies ?? []);
  const taskById = $derived(new Map(tasks.map((task) => [task.item_id, task])));
  const crossProjectCount = $derived(
    deps.filter((d) => {
      const s = taskById.get(d.source_item_id);
      const g = taskById.get(d.target_item_id);
      return (
        s?.project_id != null &&
        g?.project_id != null &&
        s.project_id !== g.project_id
      );
    }).length,
  );

  /** Escape a label for a quoted mermaid flowchart node label. */
  function escapeLabel(text) {
    return String(text ?? '')
      .replace(/[\r\n]+/g, ' ')
      .replace(/"/g, '#quot;')
      .replace(/</g, '#lt;')
      .replace(/>/g, '#gt;');
  }

  /** Compact day label for node windows (e.g. "Dec 1"). */
  function shortDate(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  }

  /**
   * Mermaid flowchart source for the schedule network. Nodes are the dated
   * work items (label: title + scheduled window ES→EF); edges are the
   * "blocks" dependencies. Critical tasks (zero float) and the edges between
   * them are highlighted; cross-project edges are dashed.
   *
   * Colors are literal hex per theme: mermaid's classDef/linkStyle grammar
   * rejects CSS functions like var(), so the palettes mirror the app's
   * light/dark design tokens (see design-system/tokens/themes/*.css).
   */
  const palette = $derived.by(() => {
    const dark = themeStore.resolvedTheme === 'dark';
    return dark
      ? {
          crit: 'fill:#5d1f1a,stroke:#ef4444,color:#fecaca',
          norm: 'fill:#1d2125,stroke:#a1bdd9,color:#b6c2cf',
          edge: 'stroke:#ef4444,stroke-width:2px',
        }
      : {
          crit: 'fill:#fef2f2,stroke:#dc2626,color:#b91c1c',
          norm: 'fill:#ffffff,stroke:#d1d5db,color:#1f2937',
          edge: 'stroke:#dc2626,stroke-width:2px',
        };
  });

  const flowSource = $derived.by(() => {
    if (!data || tasks.length === 0) return '';
    const crit = new Set(data.critical_task_ids ?? []);
    const lines = ['flowchart LR'];
    lines.push(`classDef crit ${palette.crit}`);
    lines.push(`classDef norm ${palette.norm}`);
    for (const task of tasks) {
      const window = `${shortDate(task.earliest_start)} – ${shortDate(task.earliest_finish)}`;
      lines.push(`N${task.item_id}["${escapeLabel(task.title)}<br/>${window}"]`);
    }
    const critEdgeIndexes = [];
    let emitted = 0;
    for (const d of deps) {
      const s = taskById.get(d.source_item_id);
      const g = taskById.get(d.target_item_id);
      if (!s || !g) continue; // defensive: edge outside the dated network
      const cross = s.project_id != null && g.project_id != null && s.project_id !== g.project_id;
      if (cross) {
        lines.push(`N${s.item_id} -. ${t('p3m.cpmFlowCrossProject')} .-> N${g.item_id}`);
      } else {
        lines.push(`N${s.item_id} --> N${g.item_id}`);
      }
      if (crit.has(s.item_id) && crit.has(g.item_id)) critEdgeIndexes.push(emitted);
      emitted += 1;
    }
    const critNodes = tasks.filter((task) => crit.has(task.item_id)).map((task) => `N${task.item_id}`);
    const normNodes = tasks.filter((task) => !crit.has(task.item_id)).map((task) => `N${task.item_id}`);
    if (critNodes.length) lines.push(`class ${critNodes.join(',')} crit`);
    if (normNodes.length) lines.push(`class ${normNodes.join(',')} norm`);
    if (critEdgeIndexes.length) {
      lines.push(`linkStyle ${critEdgeIndexes.join(',')} ${palette.edge}`);
    }
    return lines.join('\n');
  });
</script>

{#if id !== null && id !== undefined}
  <div class="mt-2 overflow-hidden rounded-md border border-[var(--color-ds-border,#e5e7eb)]">
    <button
      type="button"
      class="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-ds-surface-hovered"
      aria-expanded={open}
      onclick={() => (open = !open)}
    >
      <IconChevronRight
        class={'shrink-0 transition-transform duration-150 ease-out' + (open ? ' rotate-90' : '')}
        size={14}
      />
      <span class="text-xs font-semibold">{t('p3m.cpmFlowTitle')}</span>
      {#if data}
        <span class="ml-auto whitespace-nowrap text-[11px] text-[var(--color-ds-text-muted,#6b7280)]">
          {tasks.length} {t('p3m.cpmItems')} · {deps.length} {t('p3m.cpmDeps')}
        </span>
      {/if}
    </button>

    {#if open}
      <div class="border-t border-[var(--color-ds-border,#e5e7eb)]">
        {#if loading && !data}
          <div class="p-3 text-xs text-[var(--color-ds-text-muted,#6b7280)]">{t('p3m.loading')}</div>
        {:else if error}
          <div class="p-3 text-xs text-red-700">
            {error.message}
            {#if error.itemIds.length > 0}
              <span class="mt-1 block font-mono">{t('p3m.cpmCycleItems')}: {error.itemIds.join(', ')}</span>
            {/if}
          </div>
        {:else if data && (data.item_count ?? 0) === 0}
          <div class="p-3 text-xs text-[var(--color-ds-text-muted,#6b7280)]">
            {t('p3m.cpmNoDatedItems')}
          </div>
        {:else if data}
          <div class="px-2 pt-2">
            <MermaidBlockView source={flowSource} />
          </div>
          {#if crossProjectCount > 0}
            <div class="px-3 pb-2 text-[11px] text-[var(--color-ds-text-muted,#6b7280)]">
              {t('p3m.cpmFlowLegend')}
            </div>
          {/if}
        {/if}
      </div>
    {/if}
  </div>
{/if}

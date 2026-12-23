<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { t } from '../../stores/i18n.svelte.js';
  import { PRIORITY_META, STATUS_META } from './utils.js';

  let loading = $state(true);
  let error = $state('');
  /** @type {{ total_tickets?: number, unassigned_open?: number, by_status?: Array<{key: string, name: string, count: number}>, by_type?: Array<{key: string, name: string, count: number}>, by_priority?: Array<{key: string, name: string, count: number}> }} */
  let summary = $state({});

  async function load() {
    loading = true;
    error = '';
    try {
      summary = (await itsmApi.summary()) ?? {};
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  onMount(load);
</script>

<div class="px-6 py-4" data-testid="itsm-overview">
  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else}
    <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
        <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.summaryTotal')}</div>
        <div class="text-2xl font-semibold" data-testid="itsm-summary-total">
          {summary.total_tickets ?? 0}
        </div>
      </div>
      <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
        <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.summaryUnassigned')}</div>
        <div class="text-2xl font-semibold" data-testid="itsm-summary-unassigned">
          {summary.unassigned_open ?? 0}
        </div>
      </div>
    </div>

    <div class="mt-6 grid gap-6 lg:grid-cols-3">
      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byStatus')}</h3>
        <ul class="space-y-2">
          {#each summary.by_status ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <Badge variant={STATUS_META[row.key]?.variant ?? 'neutral'}>
                {STATUS_META[row.key] ? t(STATUS_META[row.key].labelKey) : row.name}
              </Badge>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>

      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byType')}</h3>
        <ul class="space-y-2">
          {#each summary.by_type ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <span class="truncate">{row.name}</span>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>

      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byPriority')}</h3>
        <ul class="space-y-2">
          {#each summary.by_priority ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <Badge variant={PRIORITY_META[row.key]?.variant ?? 'neutral'}>
                {PRIORITY_META[row.key] ? t(PRIORITY_META[row.key].labelKey) : row.name}
              </Badge>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>
    </div>
  {/if}
</div>
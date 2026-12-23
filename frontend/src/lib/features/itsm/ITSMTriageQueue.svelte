<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import ITSMTicketDetail from './ITSMTicketDetail.svelte';
  import { TRIAGE_STATE_META, formatTicketNumber, triageStateLabel } from './utils.js';

  let {
    /** @type {Array<Record<string, any>>} */
    types = [],
  } = $props();

  /** State filter chips: '' = all, otherwise a triage_state value. */
  const filters = [
    { value: '', labelKey: 'itsm.triageFilterAll' },
    { value: 'pending', labelKey: 'itsm.triageStatePending' },
    { value: 'triaged', labelKey: 'itsm.triageStateTriaged' },
    { value: 'failed', labelKey: 'itsm.triageStateFailed' },
  ];

  let stateFilter = $state('');
  /** @type {Array<Record<string, any>>} */
  let items = $state([]);
  let loading = $state(true);
  let error = $state('');
  /** Ticket id currently being triaged, for the per-row loading state. */
  let triagingId = $state(null);
  let detailTicketId = $state(null);

  async function load() {
    loading = true;
    error = '';
    try {
      items = (await itsmApi.triageQueue(stateFilter)) ?? [];
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  onMount(load);

  function setFilter(value) {
    if (stateFilter === value) return;
    stateFilter = value;
    load();
  }

  async function runTriage(item) {
    if (triagingId != null) return;
    triagingId = item.id;
    try {
      await itsmApi.runTriage(item.id);
      successToast(t('itsm.triageDone'));
      await load();
    } catch (e) {
      // 503 (AI disabled / no LLM configured) and 400 carry a server message.
      errorToast(e?.message || 'error');
    } finally {
      triagingId = null;
    }
  }
</script>

<div class="px-6 py-4" data-testid="itsm-triage-queue">
  <div class="mb-4 flex flex-wrap gap-2">
    {#each filters as filter (filter.value)}
      <button
        type="button"
        class="itsm-chip"
        class:active={stateFilter === filter.value}
        onclick={() => setFilter(filter.value)}
        data-testid="itsm-triage-filter"
      >
        {t(filter.labelKey)}
      </button>
    {/each}
  </div>

  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else if items.length === 0}
    <EmptyState title={t('itsm.noTriageTickets')} description={t('itsm.noTriageTicketsHint')} />
  {:else}
    <div class="overflow-x-auto rounded-md border border-[var(--ds-border,#e5e7eb)]">
      <table class="w-full text-left text-sm">
        <thead>
          <tr
            class="border-b border-[var(--ds-border,#e5e7eb)] text-xs text-[var(--ds-text-subtle,#6b778c)]"
          >
            <th class="px-3 py-2 font-medium">{t('itsm.colNumber')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colTitle')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colType')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colSource')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colTriage')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colSummary')}</th>
            <th class="px-3 py-2 font-medium">StepFlow</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colCreated')}</th>
            <th class="px-3 py-2"></th>
          </tr>
        </thead>
        <tbody>
          {#each items as item (item.id)}
            <tr
              class="cursor-pointer border-b border-[var(--ds-border,#e5e7eb)] last:border-b-0 hover:bg-[var(--ds-background-neutral-hovered,#f3f4f6)]"
              data-testid="itsm-triage-row"
              onclick={() => (detailTicketId = item.id)}
            >
              <td class="whitespace-nowrap px-3 py-2 font-mono text-xs">
                {item.reference || formatTicketNumber(item.id)}
              </td>
              <td class="max-w-64 truncate px-3 py-2 font-medium" title={item.title}>
                {item.title}
              </td>
              <td class="px-3 py-2">{item.type_name ?? '—'}</td>
              <td class="px-3 py-2">
                <Badge variant={item.source === 'public' ? 'info' : 'neutral'}>
                  {item.source === 'public' ? t('itsm.sourcePublic') : t('itsm.sourceInternal')}
                </Badge>
              </td>
              <td class="px-3 py-2">
                <Badge
                  variant={TRIAGE_STATE_META[item.triage_state]?.variant ?? 'neutral'}
                  title={item.triage_error || undefined}
                >
                  {triageStateLabel(item.triage_state)}
                </Badge>
              </td>
              <td
                class="max-w-72 truncate px-3 py-2 text-[var(--ds-text-subtle,#6b778c)]"
                title={item.triage_summary || ''}
              >
                {item.triage_summary || '—'}
              </td>
              <td class="px-3 py-2">
                {#if item.triage_stepflow_status === 'sent'}
                  <Badge variant="success">{t('itsm.stepflowSent')}</Badge>
                {:else if item.triage_stepflow_status === 'failed'}
                  <Badge variant="danger">{t('itsm.stepflowFailed')}</Badge>
                {:else}
                  <span class="text-[var(--ds-text-subtle,#6b778c)]">—</span>
                {/if}
              </td>
              <td
                class="whitespace-nowrap px-3 py-2 text-xs text-[var(--ds-text-subtle,#6b778c)]"
              >
                {item.created_at ? new Date(item.created_at).toLocaleDateString() : '—'}
              </td>
              <td class="px-3 py-2 text-right">
                <Button
                  loading={triagingId === item.id}
                  onclick={(e) => {
                    e.stopPropagation();
                    runTriage(item);
                  }}
                  dataTestid="itsm-run-triage"
                >
                  {t('itsm.runTriage')}
                </Button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if detailTicketId != null}
  <ITSMTicketDetail
    ticketId={detailTicketId}
    canManage={true}
    {types}
    onclose={() => (detailTicketId = null)}
    onUpdated={load}
  />
{/if}

<style>
  .itsm-chip {
    border-radius: 9999px;
    border: 1px solid var(--ds-border, #e5e7eb);
    padding: 0.25rem 0.75rem;
    font-size: 0.75rem;
    color: var(--ds-text-subtle, #6b778c);
    background-color: transparent;
    cursor: pointer;
    transition:
      border-color 0.15s ease,
      color 0.15s ease,
      background-color 0.15s ease;
  }

  .itsm-chip:hover {
    border-color: var(--ds-accent-blue, #2563eb);
    color: var(--ds-text, #111827);
  }

  .itsm-chip.active {
    border-color: var(--ds-accent-blue, #2563eb);
    background-color: var(--ds-accent-blue-subtle);
    color: var(--ds-text-accent-blue);
  }
</style>
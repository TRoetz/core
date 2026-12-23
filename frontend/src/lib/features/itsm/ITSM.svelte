<script>
  import { onMount } from 'svelte';
  import IconTicket from '@tabler/icons-svelte-runes/icons/ticket';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import PageHeader from '../../layout/PageHeader.svelte';
  import { permissionStore } from '../../stores/permissions.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import ITSMConfigTab from './ITSMConfigTab.svelte';
  import ITSMOverview from './ITSMOverview.svelte';
  import ITSMTicketTypes from './ITSMTicketTypes.svelte';
  import ITSMTickets from './ITSMTickets.svelte';
  import ITSMTriageQueue from './ITSMTriageQueue.svelte';

  let activeTab = $state('overview');
  let loading = $state(true);
  let error = $state('');
  /** @type {Array<Record<string, any>>} */
  let types = $state([]);

  const canManage = $derived($permissionStore.canManageITSM);

  // The manage-only tabs are hidden when access is revoked while one is
  // open; fall back to the overview instead of rendering a dead tab.
  const MANAGE_TABS = new Set(['triage', 'types', 'config']);
  $effect(() => {
    if (!canManage && MANAGE_TABS.has(activeTab)) {
      activeTab = 'overview';
    }
  });

  const tabs = $derived([
    { id: 'overview', labelKey: 'itsm.overviewTab' },
    { id: 'tickets', labelKey: 'itsm.ticketsTab' },
    ...(canManage
      ? [
          { id: 'triage', labelKey: 'itsm.triageTab' },
          { id: 'types', labelKey: 'itsm.typesTab' },
          { id: 'config', labelKey: 'itsm.configTab' },
        ]
      : []),
  ]);

  async function loadTypes() {
    try {
      types = (await itsmApi.ticketTypes.getAll()) ?? [];
    } catch (e) {
      error = e?.message || 'error';
    }
  }

  async function load() {
    loading = true;
    error = '';
    await loadTypes();
    loading = false;
  }

  onMount(load);
</script>

<div class="px-6">
  <PageHeader
    icon={IconTicket}
    title={t('itsm.title')}
    subtitle={t('itsm.subtitle')}
    marginClass="mt-4 mb-8"
  />
</div>

<div class="flex gap-1 border-b border-[var(--color-ds-border,#e5e7eb)] px-6 pt-2">
  {#each tabs as tab (tab.id)}
    <button
      type="button"
      class="itsm-tab"
      class:active={activeTab === tab.id}
      onclick={() => (activeTab = tab.id)}
    >
      {t(tab.labelKey)}
    </button>
  {/each}
</div>

{#if loading}
  <StateDisplay type="loading" message={t('common.loading')} />
{:else if error}
  <StateDisplay
    type="error"
    message={error}
    onRetry={load}
    retryLabel={t('common.retry')}
  />
{:else}
  {#if activeTab === 'overview'}
    <ITSMOverview />
  {:else if activeTab === 'tickets'}
    <ITSMTickets {types} {canManage} onRefreshed={loadTypes} />
  {:else if canManage && activeTab === 'triage'}
    <ITSMTriageQueue {types} />
  {:else if canManage && activeTab === 'types'}
    <ITSMTicketTypes {types} onRefreshed={loadTypes} />
  {:else if canManage && activeTab === 'config'}
    <ITSMConfigTab />
  {/if}
{/if}

<style>
  .itsm-tab {
    padding: 0.5rem 0.875rem;
    font-size: 0.8125rem;
    font-weight: 500;
    color: var(--ds-text-subtle, #6b7280);
    border-bottom: 2px solid transparent;
    background: none;
    cursor: pointer;
    margin-bottom: -1px;
  }
  .itsm-tab:hover {
    color: var(--ds-text, #111827);
  }
  .itsm-tab.active {
    color: var(--ds-accent-blue, #2563eb);
    border-bottom-color: var(--ds-accent-blue, #2563eb);
  }
</style>
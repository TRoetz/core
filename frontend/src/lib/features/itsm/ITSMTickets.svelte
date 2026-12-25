<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import Input from '../../components/Input.svelte';
  import Select from '../../components/Select.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { authStore } from '../../stores/auth.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import ITSMTicketDetail from './ITSMTicketDetail.svelte';
  import ITSMTicketForm from './ITSMTicketForm.svelte';
  import {
    PRIORITY_META,
    PRIORITIES,
    STATUSES,
    STATUS_META,
    formatTicketNumber,
    priorityLabel,
    statusLabel,
  } from './utils.js';

  let {
    /** @type {Array<Record<string, any>>} */
    types = [],
    canManage = false,
    onRefreshed = () => {},
  } = $props();

  let filterStatus = $state('');
  let filterType = $state('');
  let filterPriority = $state('');
  /** 'all' | 'unassigned' | 'mine' */
  let filterAssignee = $state('all');
  let filterMine = $state(false);
  let search = $state('');

  /** @type {Array<Record<string, any>>} */
  let tickets = $state([]);
  let loading = $state(true);
  let error = $state('');

  let detailTicketId = $state(null);
  let createOpen = $state(false);

  const statusOptions = $derived([
    { value: '', label: t('itsm.allStatuses') },
    ...STATUSES.map((value) => ({ value, label: statusLabel(value) })),
  ]);

  const typeOptions = $derived([
    { value: '', label: t('itsm.allTypes') },
    ...types.map((type) => ({ value: type.id, label: type.name })),
  ]);

  const priorityOptions = $derived([
    { value: '', label: t('itsm.allPriorities') },
    ...PRIORITIES.map((value) => ({ value, label: priorityLabel(value) })),
  ]);

  const assigneeOptions = $derived([
    { value: 'all', label: t('itsm.assigneeAll') },
    { value: 'unassigned', label: t('itsm.assigneeUnassigned') },
    { value: 'mine', label: t('itsm.assigneeMine') },
  ]);

  async function load() {
    loading = true;
    error = '';
    try {
      const params = {
        status: filterStatus,
        ticket_type_id: filterType,
        priority: filterPriority,
        q: search.trim(),
      };
      if (filterAssignee === 'unassigned') {
        params.unassigned = 1;
      } else if (filterAssignee === 'mine' && authStore.currentUser?.id != null) {
        params.assignee_id = authStore.currentUser.id;
      }
      if (filterMine) {
        params.mine = 1;
      }
      tickets = (await itsmApi.tickets.getAll(params)) ?? [];
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  // Ticket create, delete, and retype change the per-type ticket counts shown
  // in the manage tab, so refresh the catalogue alongside the list reload.
  function handleTicketMutated() {
    load();
    onRefreshed();
  }

  let searchTimer = null;

  // The search box debounces its server query; the filter selects reload
  // immediately through their onchange handlers and the initial load runs on
  // mount.
  function handleSearchInput() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      load();
    }, 250);
  }

  onMount(load);

  function openDetail(ticket) {
    detailTicketId = ticket.id;
  }

</script>

<div class="px-6 py-4" data-testid="itsm-tickets">
  <div class="mb-4 flex flex-wrap items-end gap-3">
    <div class="min-w-40">
      <label class="mb-1 block text-xs text-[var(--ds-text-subtle,#6b778c)]" for="itsm-filter-status">
        {t('itsm.filterStatus')}
      </label>
      <Select
        id="itsm-filter-status"
        bind:value={filterStatus}
        options={statusOptions}
        onchange={load}
      />
    </div>
    <div class="min-w-40">
      <label class="mb-1 block text-xs text-[var(--ds-text-subtle,#6b778c)]" for="itsm-filter-type">
        {t('itsm.filterType')}
      </label>
      <Select
        id="itsm-filter-type"
        bind:value={filterType}
        options={typeOptions}
        onchange={load}
      />
    </div>
    <div class="min-w-36">
      <label class="mb-1 block text-xs text-[var(--ds-text-subtle,#6b778c)]" for="itsm-filter-priority">
        {t('itsm.filterPriority')}
      </label>
      <Select
        id="itsm-filter-priority"
        bind:value={filterPriority}
        options={priorityOptions}
        onchange={load}
      />
    </div>
    <div class="min-w-36">
      <label class="mb-1 block text-xs text-[var(--ds-text-subtle,#6b778c)]" for="itsm-filter-assignee">
        {t('itsm.filterAssignee')}
      </label>
      <Select
        id="itsm-filter-assignee"
        bind:value={filterAssignee}
        options={assigneeOptions}
        onchange={load}
      />
    </div>
    <div class="min-w-48 flex-1">
      <label class="mb-1 block text-xs text-[var(--ds-text-subtle,#6b778c)]" for="itsm-search">
        {t('itsm.searchTickets')}
      </label>
      <Input
        id="itsm-search"
        bind:value={search}
        oninput={handleSearchInput}
        placeholder={t('itsm.searchTickets')}
        dataTestid="itsm-search"
      />
    </div>
    <Button
      variant={filterMine ? 'selected' : 'default'}
      pressed={filterMine}
      onclick={() => {
        filterMine = !filterMine;
        load();
      }}
      dataTestid="itsm-filter-mine"
    >
      {t('itsm.filterMine')}
    </Button>
    <Button variant="primary" onclick={() => (createOpen = true)} dataTestid="itsm-log-ticket">
      {t('itsm.logTicket')}
    </Button>
  </div>

  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else if tickets.length === 0}
    <EmptyState
      title={t('itsm.noTickets')}
      description={filterMine ? t('itsm.noMineTicketsHint') : t('itsm.noTicketsHint')}
    />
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
            <th class="px-3 py-2 font-medium">{t('itsm.colAsset')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colStatus')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colPriority')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colAssignee')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colRequester')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.colCreated')}</th>
          </tr>
        </thead>
        <tbody>
          {#each tickets as ticket (ticket.id)}
            <tr
              class="cursor-pointer border-b border-[var(--ds-border,#e5e7eb)] last:border-b-0 hover:bg-[var(--ds-background-neutral-hovered,#f3f4f6)]"
              data-testid="itsm-ticket-row"
              onclick={() => openDetail(ticket)}
            >
              <td class="px-3 py-2 font-mono text-xs">{formatTicketNumber(ticket.id)}</td>
              <td class="max-w-64 truncate px-3 py-2 font-medium" title={ticket.title}>
                {ticket.title}
              </td>
              <td class="px-3 py-2">{ticket.ticket_type_name ?? '—'}</td>
              <td class="max-w-40 truncate px-3 py-2" title={ticket.asset_title ?? ''}>
                {ticket.asset_title || '—'}
              </td>
              <td class="px-3 py-2">
                <Badge variant={STATUS_META[ticket.status]?.variant ?? 'neutral'}>
                  {statusLabel(ticket.status)}
                </Badge>
              </td>
              <td class="px-3 py-2">
                <Badge variant={PRIORITY_META[ticket.priority]?.variant ?? 'neutral'}>
                  {priorityLabel(ticket.priority)}
                </Badge>
              </td>
              <td class="px-3 py-2">
                {ticket.assignee_name || t('itsm.unassigned')}
                {#if ticket.assignee_group_name}
                  <span
                    class="block text-xs"
                    style="color: var(--ds-text-subtle,#6b778c);"
                    data-testid="itsm-ticket-group"
                  >
                    {t('itsm.badgeGroup')}: {ticket.assignee_group_name}
                  </span>
                {/if}
                {#if ticket.backlog_item_id}
                  <span
                    class="block text-xs"
                    style="color: var(--ds-text-subtle,#6b778c);"
                    data-testid="itsm-ticket-backlog"
                  >
                    {[ticket.backlog_workspace_name, ticket.backlog_item_reference]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                {/if}
              </td>
              <td class="px-3 py-2">{ticket.requester_name || '—'}</td>
              <td class="whitespace-nowrap px-3 py-2 text-xs text-[var(--ds-text-subtle,#6b778c)]">
                {new Date(ticket.created_at).toLocaleDateString()}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<ITSMTicketForm bind:isOpen={createOpen} {types} onsuccess={handleTicketMutated} />

{#if detailTicketId != null}
  <ITSMTicketDetail
    ticketId={detailTicketId}
    {canManage}
    {types}
    onclose={() => (detailTicketId = null)}
    onUpdated={handleTicketMutated}
  />
{/if}
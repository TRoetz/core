<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { confirm } from '../../composables/useConfirm.js';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import ITSMTicketForm from './ITSMTicketForm.svelte';
  import { PRIORITY_META, STATUS_META, formatTicketNumber, priorityLabel, statusLabel } from './utils.js';

  let {
    ticketId,
    canManage = false,
    /** @type {Array<Record<string, any>>} */
    types = [],
    onclose,
    onUpdated,
  } = $props();

  /** @type {Record<string, any> | null} */
  let ticket = $state(null);
  let loading = $state(true);
  let error = $state('');
  let commentBody = $state('');
  let commenting = $state(false);
  let editOpen = $state(false);
  // The detail modal mounts open; Escape/backdrop close it through onclose.
  let modalOpen = $state(true);

  async function load() {
    loading = true;
    try {
      ticket = await itsmApi.tickets.get(ticketId);
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function addComment() {
    const body = commentBody.trim();
    if (!body || commenting) return;
    commenting = true;
    try {
      const created = await itsmApi.addComment(ticketId, { body });
      ticket = { ...ticket, comments: [...(ticket.comments ?? []), created] };
      commentBody = '';
      successToast(t('itsm.commentAdded'));
    } catch (e) {
      errorToast(e?.message || 'error');
    } finally {
      commenting = false;
    }
  }

  async function remove() {
    const ok = await confirm({
      title: t('itsm.deleteTicket'),
      message: t('itsm.deleteTicketConfirm'),
      confirmText: t('common.delete'),
      cancelText: t('common.cancel'),
    });
    if (!ok) return;
    try {
      await itsmApi.tickets.delete(ticketId);
      successToast(t('itsm.ticketDeleted'));
      onUpdated();
      onclose();
    } catch (e) {
      errorToast(e?.message || 'error');
    }
  }

  function handleFormSuccess() {
    // Refresh the detail view in place and let the parent reload its list.
    load();
    onUpdated();
  }
</script>

<Modal bind:isOpen={modalOpen} onclose={onclose} maxWidth="max-w-2xl" dataTestid="itsm-ticket-detail">
  <div class="p-6" data-testid="itsm-ticket-detail-content">
    {#if loading}
      <StateDisplay type="loading" message={t('common.loading')} />
    {:else if error}
      <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
    {:else if ticket}
      <h2 class="mb-1 text-lg font-semibold" style="color: var(--ds-text);">
        <span class="font-mono text-sm" style="color: var(--ds-text-subtle);">
          {formatTicketNumber(ticket.id)}
        </span>
        {ticket.title}
      </h2>

      <dl class="mt-4 grid grid-cols-2 gap-x-6 gap-y-3 text-sm md:grid-cols-3">
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.filterType')}</dt>
          <dd style="color: var(--ds-text);">{ticket.ticket_type_name ?? '—'}</dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.filterStatus')}</dt>
          <dd>
            <Badge variant={STATUS_META[ticket.status]?.variant ?? 'neutral'}>
              {statusLabel(ticket.status)}
            </Badge>
          </dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.filterPriority')}</dt>
          <dd>
            <Badge variant={PRIORITY_META[ticket.priority]?.variant ?? 'neutral'}>
              {priorityLabel(ticket.priority)}
            </Badge>
          </dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.filterAssignee')}</dt>
          <dd style="color: var(--ds-text);" data-testid="itsm-detail-assignee">
            {ticket.assignee_name || t('itsm.unassigned')}
            {#if ticket.assignee_group_name}
              <span class="block text-xs" style="color: var(--ds-text-subtle);">
                {t('itsm.badgeGroup')}: {ticket.assignee_group_name}
              </span>
            {/if}
          </dd>
        </div>
        {#if ticket.backlog_item_id}
          <div data-testid="itsm-detail-backlog">
            <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.fieldBacklogTask')}</dt>
            <dd style="color: var(--ds-text);">
              {[ticket.backlog_workspace_name, ticket.backlog_item_reference]
                .filter(Boolean)
                .join(' · ') || '—'}
            </dd>
          </div>
        {/if}
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.fieldAsset')}</dt>
          <dd style="color: var(--ds-text);">
            {ticket.asset_title || '—'}
            {#if ticket.asset_tag}
              <span class="block text-xs" style="color: var(--ds-text-subtle);">{ticket.asset_tag}</span>
            {/if}
          </dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.requester')}</dt>
          <dd style="color: var(--ds-text);">
            {ticket.requester_name || '—'}
            {#if ticket.requester_email}
              <span class="block text-xs" style="color: var(--ds-text-subtle);">
                {ticket.requester_email}
              </span>
            {/if}
          </dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.createdBy')}</dt>
          <dd style="color: var(--ds-text);">{ticket.created_by_name ?? '—'}</dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.createdAt')}</dt>
          <dd style="color: var(--ds-text);">
            {ticket.created_at ? new Date(ticket.created_at).toLocaleString() : '—'}
          </dd>
        </div>
        <div>
          <dt class="text-xs" style="color: var(--ds-text-subtle);">{t('itsm.updatedAt')}</dt>
          <dd style="color: var(--ds-text);">
            {ticket.updated_at ? new Date(ticket.updated_at).toLocaleString() : '—'}
          </dd>
        </div>
      </dl>

      {#if ticket.description}
        <div class="mt-4">
          <h3 class="mb-1 text-sm font-semibold" style="color: var(--ds-text);">
            {t('itsm.fieldDescription')}
          </h3>
          <p class="whitespace-pre-wrap text-sm" style="color: var(--ds-text-subtle);">
            {ticket.description}
          </p>
        </div>
      {/if}

      <div class="mt-6">
        <h3 class="mb-2 text-sm font-semibold" style="color: var(--ds-text);">
          {t('itsm.comments')}
        </h3>
        {#if (ticket.comments ?? []).length === 0}
          <p class="text-sm" style="color: var(--ds-text-subtle);">{t('itsm.noComments')}</p>
        {:else}
          <ul class="space-y-3" data-testid="itsm-comment-list">
            {#each ticket.comments ?? [] as comment (comment.id)}
              <li class="rounded-md border p-3" style="border-color: var(--ds-border);">
                <div class="mb-1 flex items-baseline justify-between gap-3">
                  <span class="text-sm font-medium" style="color: var(--ds-text);">
                    {comment.author_name}
                  </span>
                  <span class="text-xs" style="color: var(--ds-text-subtle);">
                    {new Date(comment.created_at).toLocaleString()}
                  </span>
                </div>
                <p class="whitespace-pre-wrap text-sm" style="color: var(--ds-text-subtle);">
                  {comment.body}
                </p>
              </li>
            {/each}
          </ul>
        {/if}

        <div class="mt-3">
          <textarea
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-background); color: var(--ds-text);"
            rows="3"
            placeholder={t('itsm.commentPlaceholder')}
            bind:value={commentBody}
            data-testid="itsm-comment-input"
          ></textarea>
          <div class="mt-2 flex justify-end">
            <Button
              variant="primary"
              size="small"
              disabled={!commentBody.trim() || commenting}
              loading={commenting}
              onclick={addComment}
              dataTestid="itsm-comment-submit"
            >
              {t('itsm.addComment')}
            </Button>
          </div>
        </div>
      </div>
    {/if}

    <div class="mt-6">
      <DialogFooter
        onCancel={onclose}
        cancelLabel={t('common.close')}
        cancelTestid="itsm-detail-close"
        showKeyboardHint={false}
      >
        {#snippet extra()}
          {#if canManage && ticket}
            <div class="flex items-center gap-2">
              <Button
                variant="danger"
                size="small"
                onclick={remove}
                dataTestid="itsm-detail-delete"
              >
                {t('common.delete')}
              </Button>
            </div>
          {/if}
        {/snippet}
        {#snippet secondaryAction()}
          {#if canManage && ticket}
            <Button
              variant="default"
              size="small"
              onclick={() => (editOpen = true)}
              dataTestid="itsm-detail-edit"
            >
              {t('common.edit')}
            </Button>
          {/if}
        {/snippet}
      </DialogFooter>
    </div>
  </div>

  {#if ticket}
    <ITSMTicketForm bind:isOpen={editOpen} {ticket} {types} onsuccess={handleFormSuccess} />
  {/if}
</Modal>
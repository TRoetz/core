<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Button from '../../components/Button.svelte';
  import Input from '../../components/Input.svelte';
  import Select from '../../components/Select.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import { PRIORITIES, STATUSES, priorityLabel, statusLabel } from './utils.js';

  let {
    isOpen = $bindable(false),
    /** null → create mode; a ticket object → edit mode. */
    ticket = null,
    /** @type {Array<Record<string, any>>} */
    types = [],
    onsuccess = null,
  } = $props();

  let formTitle = $state('');
  let formDescription = $state('');
  let formTypeId = $state('');
  let formPriority = $state('medium');
  let formStatus = $state('open');
  let formAssignee = $state(0);
  let formGroupId = $state(0);
  let formBacklogWorkspaceId = $state(0);
  let formBacklogItemType = $state(0);
  let formRequesterName = $state('');
  let formRequesterEmail = $state('');
  let assetQuery = $state('');
  /** @type {Array<Record<string, any>>} */
  let assetResults = $state([]);
  /** @type {Record<string, any> | null} */
  let assetSelected = $state(null);
  let assetSearching = $state(false);
  let assetOpen = $state(false);
  let assetSearched = $state(false);
  let assetTimer = 0;

  /** @type {Array<Record<string, any>>} */
  let userOptions = $state([]);
  /** @type {Array<Record<string, any>>} */
  let groupOptions = $state([]);
  /** @type {Array<Record<string, any>>} */
  let backlogWorkspaces = $state([]);
  /** @type {Array<Record<string, any>>} */
  let backlogItemTypes = $state([]);
  let backlogAssignmentEnabled = $state(false);
  let usersError = $state('');
  let error = $state('');
  let submitting = $state(false);

  const isEdit = $derived(ticket != null);

  // Active types only: the server rejects inactive types on create and update.
  const activeTypeOptions = $derived(
    types.filter((type) => type.is_active).map((type) => ({ value: type.id, label: type.name }))
  );

  const priorityOptions = $derived(
    PRIORITIES.map((value) => ({ value, label: priorityLabel(value) }))
  );

  const statusOptions = $derived(STATUSES.map((value) => ({ value, label: statusLabel(value) })));

  // With a group picked the assignee list narrows to that group's members;
  // without one it falls back to the full user list from /itsm/user-options.
  const selectedGroup = $derived(
    groupOptions.find((group) => String(group.id) === String(formGroupId))
  );

  const assigneeOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...(selectedGroup
      ? (selectedGroup.members ?? []).map((member) => ({ value: member.id, label: member.name }))
      : userOptions.map((user) => ({
          value: user.id,
          label: `${user.first_name ?? ''} ${user.last_name ?? ''}`.trim() || user.email,
        }))),
  ]);

  // The API only offers groups that still have members; keep the ticket's
  // currently assigned group selectable even if it has since become empty.
  const groupSelectOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...groupOptions.map((group) => ({ value: group.id, label: group.name })),
    ...(ticket?.assignee_group_id && !groupOptions.some((group) => String(group.id) === String(ticket.assignee_group_id))
      ? [{ value: ticket.assignee_group_id, label: ticket.assignee_group_name || String(ticket.assignee_group_id) }]
      : []),
  ]);

  const backlogWorkspaceOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...backlogWorkspaces.map((workspace) => ({ value: workspace.id, label: workspace.name })),
  ]);

  const backlogItemTypeOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...backlogItemTypes.map((itemType) => ({ value: itemType.id, label: itemType.name })),
  ]);

  // The selected ticket type's attached CMDB scope, shown under the picker
  // so users know why only some configuration items are offered.
  const selectedType = $derived(types.find((type) => String(type.id) === String(formTypeId)));
  const assetScopeHint = $derived(
    selectedType && (selectedType.asset_types?.length || selectedType.asset_categories?.length)
      ? [...(selectedType.asset_types ?? []), ...(selectedType.asset_categories ?? [])].map((s) => s.name).join(', ')
      : ''
  );

  const submitDisabled = $derived(!formTitle.trim() || !formTypeId || submitting);

  function resetForm() {
    formTitle = ticket?.title ?? '';
    formDescription = ticket?.description ?? '';
    formTypeId = ticket?.ticket_type_id != null ? String(ticket.ticket_type_id) : '';
    formPriority = ticket?.priority ?? 'medium';
    formStatus = ticket?.status ?? 'open';
    formAssignee = ticket?.assignee_id ?? 0;
    formGroupId = ticket?.assignee_group_id ?? 0;
    formBacklogWorkspaceId = ticket?.backlog_workspace_id ?? 0;
    formBacklogItemType = ticket?.backlog_item_type_id ?? 0;
    formRequesterName = ticket?.requester_name ?? '';
    formRequesterEmail = ticket?.requester_email ?? '';
    assetSelected = ticket?.asset_id
      ? { id: ticket.asset_id, title: ticket.asset_title, asset_tag: ticket.asset_tag }
      : null;
    assetQuery = assetSelected?.title ?? '';
    assetResults = [];
    assetOpen = false;
    assetSearched = false;
    error = '';
  }

  let wasOpen = false;
  $effect(() => {
    if (isOpen && !wasOpen) {
      wasOpen = true;
      resetForm();
    } else if (!isOpen) {
      wasOpen = false;
    }
  });

  onMount(async () => {
    try {
      userOptions = (await itsmApi.userOptions()) ?? [];
    } catch (e) {
      usersError = e?.message || 'error';
    }
    try {
      const options = await itsmApi.assignOptions();
      groupOptions = options?.groups ?? [];
      backlogAssignmentEnabled = Boolean(options?.backlog?.enabled);
      backlogWorkspaces = options?.backlog?.workspaces ?? [];
      backlogItemTypes = options?.backlog?.item_types ?? [];
    } catch {
      // The group/backlog pickers are optional enhancements; on failure the
      // form keeps the plain assignee list and hides the backlog fields.
    }
  });

  function onAssetInput(value) {
    assetQuery = value;
    clearTimeout(assetTimer);
    const q = assetQuery.trim();
    assetSearched = false;
    if (!q || assetSelected) {
      assetResults = [];
      assetOpen = false;
      assetSearching = false;
      return;
    }
    assetTimer = setTimeout(async () => {
      assetSearching = true;
      try {
        assetResults = (await itsmApi.assetSearch(q, Number(formTypeId) || 0)) ?? [];
        assetOpen = assetResults.length > 0;
      } catch {
        assetResults = [];
        assetOpen = false;
      } finally {
        assetSearching = false;
        assetSearched = true;
      }
    }, 250);
  }

  function pickAsset(asset) {
    assetSelected = asset;
    assetQuery = asset.title;
    assetOpen = false;
    assetResults = [];
  }

  function clearAsset() {
    assetSelected = null;
    assetQuery = '';
    assetResults = [];
    assetOpen = false;
    assetSearched = false;
  }

  async function submit() {
    if (submitDisabled) return;
    submitting = true;
    error = '';
    try {
      if (isEdit) {
        await itsmApi.tickets.update(ticket.id, {
          title: formTitle.trim(),
          description: formDescription.trim(),
          ticket_type_id: Number(formTypeId),
          status: formStatus,
          priority: formPriority,
          // Tri-state: absent = no change, 0 = clear, >0 = set. The form
          // preselects the current assignee, so always sending it is safe.
          assignee_id: Number(formAssignee) || 0,
          assignee_group_id: Number(formGroupId) || null,
          // Only sent while backlog assignment is enabled; null clears.
          ...(backlogAssignmentEnabled
            ? {
                backlog_workspace_id: Number(formBacklogWorkspaceId) || null,
                backlog_item_type_id: Number(formBacklogItemType) || null,
              }
            : {}),
          asset_id: assetSelected?.id ?? 0,
          requester_name: formRequesterName.trim(),
          requester_email: formRequesterEmail.trim(),
        });
        successToast(t('itsm.ticketUpdated'));
      } else {
        /** @type {Record<string, any>} */
        const data = {
          title: formTitle.trim(),
          ticket_type_id: Number(formTypeId),
          description: formDescription.trim(),
          priority: formPriority,
          requester_name: formRequesterName.trim(),
          requester_email: formRequesterEmail.trim(),
        };
        if (Number(formAssignee) > 0) {
          data.assignee_id = Number(formAssignee);
        }
        if (Number(formGroupId) > 0) {
          data.assignee_group_id = Number(formGroupId);
        }
        if (backlogAssignmentEnabled) {
          if (Number(formBacklogWorkspaceId) > 0) {
            data.backlog_workspace_id = Number(formBacklogWorkspaceId);
          }
          if (Number(formBacklogWorkspaceId) > 0 && Number(formBacklogItemType) > 0) {
            data.backlog_item_type_id = Number(formBacklogItemType);
          }
        }
        if (assetSelected) {
          data.asset_id = assetSelected.id;
        }
        await itsmApi.tickets.create(data);
        successToast(t('itsm.ticketCreated'));
      }
      onsuccess?.();
      isOpen = false;
    } catch (e) {
      // 400/409 responses carry the server message; surface it inline and via
      // toast so the user can correct the form without losing their input.
      error = e?.message || 'error';
      errorToast(error);
    } finally {
      submitting = false;
    }
  }
</script>

<Modal
  bind:isOpen
  onSubmit={submit}
  submitDisabled={submitDisabled}
  maxWidth="max-w-xl"
  dataTestid="itsm-ticket-form"
>
  <div class="p-6">
    <h2 class="mb-4 text-lg font-semibold" style="color: var(--ds-text);">
      {isEdit ? t('itsm.editTicket') : t('itsm.newTicket')}
    </h2>

    {#if error}
      <p class="mb-3 text-sm" style="color: var(--ds-text-danger);" data-testid="itsm-form-error">
        {error}
      </p>
    {/if}

    <div class="space-y-4">
      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-form-title" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldTitle')}
        </label>
        <Input
          id="itsm-form-title"
          bind:value={formTitle}
          required
          dataTestid="itsm-form-title"
        />
        {#if !formTitle.trim()}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{t('itsm.titleRequired')}</p>
        {/if}
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-form-type" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldType')}
        </label>
        <Select
          id="itsm-form-type"
          bind:value={formTypeId}
          options={activeTypeOptions}
          placeholder="…"
        />
        {#if !formTypeId}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{t('itsm.typeRequired')}</p>
        {/if}
      </div>

      <div class="relative">
        <label class="mb-1 block text-sm font-medium" for="itsm-form-asset" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldAsset')}
        </label>
        <input
          id="itsm-form-asset"
          class="w-full rounded-md border px-3 py-2 text-sm"
          style="border-color: var(--ds-border); background-color: var(--ds-background); color: var(--ds-text);"
          value={assetQuery}
          oninput={(e) => onAssetInput(e.currentTarget.value)}
          placeholder={t('itsm.assetSearchPlaceholder')}
          data-testid="itsm-form-asset"
        />
        {#if assetScopeHint}
          <p class="mt-1 text-xs" style="color: var(--ds-text-subtle);" data-testid="itsm-form-asset-scope">
            {t('itsm.cmdbScope')}: {assetScopeHint}
          </p>
        {/if}
        {#if assetSelected}
          <button
            type="button"
            class="mt-1 inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs"
            style="border-color: var(--ds-border); color: var(--ds-text);"
            onclick={clearAsset}
            data-testid="itsm-form-asset-clear"
          >
            {assetSelected.title}
            {assetSelected.asset_tag ? ` · ${assetSelected.asset_tag}` : ''}
            <span aria-hidden="true">×</span>
          </button>
        {:else if assetOpen}
          <ul
            class="absolute z-10 mt-1 max-h-56 w-full overflow-y-auto rounded-md border shadow-lg"
            style="border-color: var(--ds-border); background-color: var(--ds-background);"
            data-testid="itsm-asset-results"
          >
            {#each assetResults as asset (asset.id)}
              <li>
                <button
                  type="button"
                  class="block w-full px-3 py-2 text-left text-sm hover:bg-[var(--ds-background-neutral-hovered,#f3f4f6)]"
                  style="color: var(--ds-text);"
                  onclick={() => pickAsset(asset)}
                >
                  <span class="font-medium">{asset.title}</span>
                  {#if asset.asset_tag}
                    <span class="ml-2 font-mono text-xs" style="color: var(--ds-text-subtle);">{asset.asset_tag}</span>
                  {/if}
                  <span class="block text-xs" style="color: var(--ds-text-subtle);">
                    {[asset.set_name, asset.status_name].filter(Boolean).join(' · ')}
                  </span>
                </button>
              </li>
            {/each}
          </ul>
        {:else if assetSearched && assetResults.length === 0 && assetQuery.trim()}
          <p class="mt-1 text-xs" style="color: var(--ds-text-subtle);">{t('itsm.assetNoResults')}</p>
        {/if}
        {#if assetSearching}
          <p class="mt-1 text-xs" style="color: var(--ds-text-subtle);">{t('common.loading')}</p>
        {/if}
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-form-description" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldDescription')}
        </label>
        <textarea
          id="itsm-form-description"
          class="w-full rounded-md border px-3 py-2 text-sm"
          style="border-color: var(--ds-border); background-color: var(--ds-background); color: var(--ds-text);"
          rows="4"
          bind:value={formDescription}
          data-testid="itsm-form-description"
        ></textarea>
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-form-priority" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldPriority')}
          </label>
          <Select
            id="itsm-form-priority"
            bind:value={formPriority}
            options={priorityOptions}
          />
        </div>
        {#if isEdit}
          <div>
            <label class="mb-1 block text-sm font-medium" for="itsm-form-status" style="color: var(--ds-text-subtle);">
              {t('itsm.fieldStatus')}
            </label>
            <Select
              id="itsm-form-status"
              bind:value={formStatus}
              options={statusOptions}
            />
          </div>
        {/if}
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-form-assignee-group" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldAssigneeGroup')}
          </label>
          <Select
            id="itsm-form-assignee-group"
            bind:value={formGroupId}
            options={groupSelectOptions}
          />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-form-assignee" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldAssignee')}
          </label>
          <Select
            id="itsm-form-assignee"
            bind:value={formAssignee}
            options={assigneeOptions}
          />
          {#if usersError}
            <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{usersError}</p>
          {/if}
        </div>
      </div>

      {#if backlogAssignmentEnabled}
        <div class="grid grid-cols-2 gap-4" data-testid="itsm-form-backlog">
          <div>
            <label class="mb-1 block text-sm font-medium" for="itsm-form-backlog-workspace" style="color: var(--ds-text-subtle);">
              {t('itsm.fieldBacklogWorkspace')}
            </label>
            <Select
              id="itsm-form-backlog-workspace"
              bind:value={formBacklogWorkspaceId}
              options={backlogWorkspaceOptions}
              onchange={() => (formBacklogItemType = 0)}
            />
          </div>
          {#if Number(formBacklogWorkspaceId) > 0}
            <div>
              <label class="mb-1 block text-sm font-medium" for="itsm-form-backlog-item-type" style="color: var(--ds-text-subtle);">
                {t('itsm.fieldBacklogItemType')}
              </label>
              <Select
                id="itsm-form-backlog-item-type"
                bind:value={formBacklogItemType}
                options={backlogItemTypeOptions}
              />
            </div>
          {/if}
        </div>
      {/if}

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-form-requester-name" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldRequesterName')}
          </label>
          <Input
            id="itsm-form-requester-name"
            bind:value={formRequesterName}
            dataTestid="itsm-form-requester-name"
          />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-form-requester-email" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldRequesterEmail')}
          </label>
          <Input
            id="itsm-form-requester-email"
            type="email"
            bind:value={formRequesterEmail}
            dataTestid="itsm-form-requester-email"
          />
        </div>
      </div>
    </div>

    <div class="mt-6">
      <DialogFooter
        onCancel={() => (isOpen = false)}
        onConfirm={submit}
        confirmLabel={t('common.save')}
        confirmTestid="itsm-form-save"
        disabled={submitDisabled}
        loading={submitting}
        showKeyboardHint={true}
      />
    </div>
  </div>
</Modal>
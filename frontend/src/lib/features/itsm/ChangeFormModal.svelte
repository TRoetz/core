<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import Input from '../../components/Input.svelte';
  import Select from '../../components/Select.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import { confirm } from '../../composables/useConfirm.js';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import { fromDatetimeLocal, toDatetimeLocal } from './utils.js';

  let {
    isOpen = $bindable(false),
    /** null → create mode; a change object → edit mode. */
    change = null,
    /** Workflow actions (transitions, save, delete) require manage rights. */
    canManage = false,
    onsuccess = null,
  } = $props();

  const readOnly = !canManage;

  let formTitle = $state('');
  let formDescription = $state('');
  let formType = $state('normal');
  let formRisk = $state('medium');
  let formImpact = $state('none');
  let formOwner = $state(0);
  let formTeam = $state('');
  let formApprover = $state('');
  let formStart = $state('');
  let formEnd = $state('');
  let formLead = $state('');
  let formBuffer = $state('');
  let formRelease = $state('');
  /** @type {Array<{id: number, title: string, asset_tag?: string}>} */
  let selectedAssets = $state([]);
  let assetQuery = $state('');
  /** @type {Array<Record<string, any>>} */
  let assetResults = $state([]);
  let assetSearching = $state(false);
  let assetOpen = $state(false);
  let assetSearched = $state(false);
  let assetTimer = 0;

  /** @type {Array<Record<string, any>>} */
  let userOptions = $state([]);
  let usersError = $state('');
  let error = $state('');
  let submitting = $state(false);
  let transitioning = $state(false);
  /** Local copy of the change being edited; refreshed after transitions. */
  /** @type {Record<string, any> | null} */
  let current = $state(null);

  const isEdit = $derived(current != null);

  const typeOptions = $derived(
    ['standard', 'normal', 'emergency'].map((value) => ({
      value,
      label: t(`itsm.changeType.${value}`),
    }))
  );

  const riskOptions = $derived(
    ['low', 'medium', 'high'].map((value) => ({ value, label: t(`itsm.risk.${value}`) }))
  );

  // Impact values are snake_case server-side; locale keys are camelCase.
  const IMPACT_LABEL_KEYS = {
    none: 'none',
    degraded: 'degraded',
    partial_outage: 'partialOutage',
    full_outage: 'fullOutage',
  };

  const impactOptions = $derived(
    ['none', 'degraded', 'partial_outage', 'full_outage'].map((value) => ({
      value,
      label: t(`itsm.impact.${IMPACT_LABEL_KEYS[value]}`),
    }))
  );

  const ownerOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...userOptions.map((user) => ({
      value: user.id,
      label: `${user.first_name ?? ''} ${user.last_name ?? ''}`.trim() || user.email,
    })),
  ]);

  const windowInvalid = $derived(
    Boolean(formStart && formEnd) && new Date(formEnd).getTime() <= new Date(formStart).getTime()
  );

  const submitDisabled = $derived(
    !formTitle.trim() || !formStart || !formEnd || windowInvalid || submitting
  );

  function toMinutesOrNull(value) {
    const n = parseInt(value, 10);
    return Number.isFinite(n) && n >= 0 ? n : null;
  }

  function resetForm() {
    formTitle = current?.title ?? '';
    formDescription = current?.description ?? '';
    formType = current?.change_type ?? 'normal';
    formRisk = current?.risk ?? 'medium';
    formImpact = current?.impact ?? 'none';
    formOwner = current?.owner_id ?? 0;
    formTeam = current?.team ?? '';
    formApprover = current?.approver ?? '';
    formStart = toDatetimeLocal(current?.window_start);
    formEnd = toDatetimeLocal(current?.window_end);
    formLead = current?.lead_minutes != null ? String(current.lead_minutes) : '';
    formBuffer = current?.buffer_minutes != null ? String(current.buffer_minutes) : '';
    formRelease = current?.release_name ?? '';
    selectedAssets = (current?.assets ?? []).map((asset) => ({
      id: asset.id,
      title: asset.title,
      asset_tag: asset.asset_tag,
    }));
    assetQuery = '';
    assetResults = [];
    assetOpen = false;
    assetSearched = false;
    error = '';
  }

  let wasOpen = false;
  $effect(() => {
    if (isOpen && !wasOpen) {
      wasOpen = true;
      current = change;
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
  });

  function onAssetInput(value) {
    assetQuery = value;
    clearTimeout(assetTimer);
    const q = assetQuery.trim();
    assetSearched = false;
    if (!q || readOnly) {
      assetResults = [];
      assetOpen = false;
      assetSearching = false;
      return;
    }
    assetTimer = setTimeout(async () => {
      assetSearching = true;
      try {
        assetResults = (await itsmApi.assetSearch(q)) ?? [];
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
    if (!selectedAssets.some((selected) => selected.id === asset.id)) {
      selectedAssets = [
        ...selectedAssets,
        { id: asset.id, title: asset.title, asset_tag: asset.asset_tag },
      ];
    }
    assetQuery = '';
    assetResults = [];
    assetOpen = false;
  }

  function removeAsset(id) {
    selectedAssets = selectedAssets.filter((asset) => asset.id !== id);
  }

  function payload() {
    return {
      title: formTitle.trim(),
      description: formDescription.trim(),
      change_type: formType,
      risk: formRisk,
      impact: formImpact,
      owner_id: Number(formOwner) > 0 ? Number(formOwner) : null,
      team: formTeam.trim(),
      approver: formApprover.trim(),
      window_start: fromDatetimeLocal(formStart),
      window_end: fromDatetimeLocal(formEnd),
      lead_minutes: toMinutesOrNull(formLead),
      buffer_minutes: toMinutesOrNull(formBuffer),
      release_name: formRelease.trim(),
      // PUT replaces the CI links; create takes the same body.
      asset_ids: selectedAssets.map((asset) => asset.id),
    };
  }

  async function submit() {
    if (submitDisabled) return;
    submitting = true;
    error = '';
    try {
      if (isEdit) {
        await itsmApi.changes.update(current.id, payload());
        successToast(t('itsm.changeUpdated'));
      } else {
        await itsmApi.changes.create(payload());
        successToast(t('itsm.changeCreated'));
      }
      onsuccess?.();
      isOpen = false;
    } catch (e) {
      // 400 responses carry the server message; surface inline + toast.
      error = e?.message || 'error';
      errorToast(error);
    } finally {
      submitting = false;
    }
  }

  async function transition(toStatusId) {
    if (readOnly || transitioning || !isEdit) return;
    transitioning = true;
    error = '';
    try {
      const updated = await itsmApi.changeTransition(current.id, { to_status_id: toStatusId });
      // The endpoint returns the updated change; refetch defensively if not.
      current = updated ?? (await itsmApi.changes.get(current.id));
      successToast(t('itsm.changeTransitioned'));
      onsuccess?.();
    } catch (e) {
      error = e?.message || 'error';
      errorToast(error);
    } finally {
      transitioning = false;
    }
  }

  async function remove() {
    const ok = await confirm({
      title: t('itsm.deleteChange'),
      message: t('itsm.deleteChangeConfirm'),
      confirmText: t('common.delete'),
      cancelText: t('common.cancel'),
    });
    if (!ok) return;
    try {
      await itsmApi.changes.delete(current.id);
      successToast(t('itsm.changeDeleted'));
      onsuccess?.();
      isOpen = false;
    } catch (e) {
      errorToast(e?.message || 'error');
    }
  }
</script>

<Modal
  bind:isOpen
  onSubmit={readOnly ? null : submit}
  submitDisabled={submitDisabled}
  maxWidth="max-w-xl"
  dataTestid="itsm-change-form"
>
  <div class="p-6">
    <h2 class="mb-1 text-lg font-semibold" style="color: var(--ds-text);">
      {isEdit ? t('itsm.editChange') : t('itsm.newChangeTitle')}
    </h2>

    {#if isEdit && current}
      <div class="mb-4 flex flex-wrap items-center gap-2">
        <span class="font-mono text-sm" style="color: var(--ds-text-subtle);">
          {current.reference}
        </span>
        <Badge variant="info" data-testid="itsm-change-status-chip">{current.status_name}</Badge>
        {#if current.outcome === 'success'}
          <Badge variant="success" data-testid="itsm-change-outcome">{t('itsm.outcomeSuccess')}</Badge>
        {:else if current.outcome === 'failed'}
          <Badge variant="danger" data-testid="itsm-change-outcome">{t('itsm.outcomeFailed')}</Badge>
        {/if}
      </div>
    {/if}

    {#if error}
      <p class="mb-3 text-sm" style="color: var(--ds-text-danger);" data-testid="itsm-change-form-error">
        {error}
      </p>
    {/if}

    <div class="space-y-4">
      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-change-title" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldTitle')}
        </label>
        <Input
          id="itsm-change-title"
          bind:value={formTitle}
          required
          disabled={readOnly}
          dataTestid="itsm-change-title"
        />
        {#if !formTitle.trim()}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{t('itsm.titleRequired')}</p>
        {/if}
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-type" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldChangeType')}
          </label>
          <Select id="itsm-change-type" bind:value={formType} options={typeOptions} disabled={readOnly} />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-risk" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldRisk')}
          </label>
          <Select id="itsm-change-risk" bind:value={formRisk} options={riskOptions} disabled={readOnly} />
        </div>
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-change-impact" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldImpact')}
        </label>
        <Select id="itsm-change-impact" bind:value={formImpact} options={impactOptions} disabled={readOnly} />
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-start" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldWindowStart')}
          </label>
          <input
            id="itsm-change-start"
            type="datetime-local"
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
            bind:value={formStart}
            disabled={readOnly}
            data-testid="itsm-change-start"
          />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-end" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldWindowEnd')}
          </label>
          <input
            id="itsm-change-end"
            type="datetime-local"
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
            bind:value={formEnd}
            disabled={readOnly}
            data-testid="itsm-change-end"
          />
          {#if windowInvalid}
            <p class="mt-1 text-xs" style="color: var(--ds-text-warning);" data-testid="itsm-change-window-hint">
              {t('itsm.windowEndInvalid')}
            </p>
          {/if}
        </div>
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-lead" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldLeadMinutes')}
          </label>
          <Input
            id="itsm-change-lead"
            type="number"
            min="0"
            bind:value={formLead}
            disabled={readOnly}
            dataTestid="itsm-change-lead"
          />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-buffer" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldBufferMinutes')}
          </label>
          <Input
            id="itsm-change-buffer"
            type="number"
            min="0"
            bind:value={formBuffer}
            disabled={readOnly}
            dataTestid="itsm-change-buffer"
          />
        </div>
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-team" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldTeam')}
          </label>
          <Input id="itsm-change-team" bind:value={formTeam} disabled={readOnly} dataTestid="itsm-change-team" />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-approver" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldApprover')}
          </label>
          <Input
            id="itsm-change-approver"
            bind:value={formApprover}
            disabled={readOnly}
            dataTestid="itsm-change-approver"
          />
        </div>
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-owner" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldOwner')}
          </label>
          <Select id="itsm-change-owner" bind:value={formOwner} options={ownerOptions} disabled={readOnly} />
          {#if usersError}
            <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{usersError}</p>
          {/if}
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-change-release" style="color: var(--ds-text-subtle);">
            {t('itsm.fieldRelease')}
          </label>
          <Input
            id="itsm-change-release"
            bind:value={formRelease}
            disabled={readOnly}
            dataTestid="itsm-change-release"
          />
        </div>
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-change-description" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldDescription')}
        </label>
        <textarea
          id="itsm-change-description"
          class="w-full rounded-md border px-3 py-2 text-sm"
          style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
          rows="3"
          bind:value={formDescription}
          disabled={readOnly}
          data-testid="itsm-change-description"
        ></textarea>
      </div>

      <div class="relative">
        <label class="mb-1 block text-sm font-medium" for="itsm-change-asset" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldChangeAssets')}
        </label>
        {#if selectedAssets.length > 0}
          <div class="mb-2 flex flex-wrap gap-1.5" data-testid="itsm-change-asset-chips">
            {#each selectedAssets as asset (asset.id)}
              <span
                class="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs"
                style="border-color: var(--ds-border); color: var(--ds-text);"
              >
                {asset.title}
                {#if asset.asset_tag}
                  <span class="font-mono" style="color: var(--ds-text-subtle);">· {asset.asset_tag}</span>
                {/if}
                {#if !readOnly}
                  <button
                    type="button"
                    aria-label={t('common.delete')}
                    onclick={() => removeAsset(asset.id)}
                    data-testid={`itsm-change-asset-remove-${asset.id}`}
                  >
                    <span aria-hidden="true">×</span>
                  </button>
                {/if}
              </span>
            {/each}
          </div>
        {/if}
        {#if !readOnly}
          <input
            id="itsm-change-asset"
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
            value={assetQuery}
            oninput={(e) => onAssetInput(e.currentTarget.value)}
            placeholder={t('itsm.assetSearchPlaceholder')}
            data-testid="itsm-change-asset"
          />
          {#if assetOpen}
            <ul
              class="absolute z-10 mt-1 max-h-56 w-full overflow-y-auto rounded-md border shadow-lg"
              style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff);"
              data-testid="itsm-change-asset-results"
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
                      <span class="ml-2 font-mono text-xs" style="color: var(--ds-text-subtle);">
                        {asset.asset_tag}
                      </span>
                    {/if}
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
        {/if}
      </div>

      {#if isEdit && canManage && (current.allowed_transitions ?? []).length > 0}
        <div>
          <h3 class="mb-2 text-sm font-semibold" style="color: var(--ds-text);">
            {t('itsm.transitions')}
          </h3>
          <div class="flex flex-wrap gap-2" data-testid="itsm-change-transitions">
            {#each current.allowed_transitions as allowed (allowed.to_status_id)}
              <Button
                variant="default"
                size="small"
                disabled={transitioning}
                onclick={() => transition(allowed.to_status_id)}
                dataTestid={`itsm-change-transition-${allowed.to_status_id}`}
              >
                {allowed.to_status_name}
              </Button>
            {/each}
          </div>
        </div>
      {/if}
    </div>

    <div class="mt-6">
      <DialogFooter
        onCancel={() => (isOpen = false)}
        onConfirm={readOnly ? null : submit}
        confirmLabel={t('common.save')}
        confirmTestid="itsm-change-save"
        disabled={submitDisabled}
        loading={submitting}
        showKeyboardHint={true}
      >
        {#snippet extra()}
          {#if isEdit && canManage}
            <div class="flex items-center gap-2">
              <Button
                variant="danger"
                size="small"
                onclick={remove}
                dataTestid="itsm-change-delete"
              >
                {t('common.delete')}
              </Button>
            </div>
          {/if}
        {/snippet}
      </DialogFooter>
    </div>
  </div>
</Modal>
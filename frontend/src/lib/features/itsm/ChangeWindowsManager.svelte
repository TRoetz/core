<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import Input from '../../components/Input.svelte';
  import Select from '../../components/Select.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import { confirm } from '../../composables/useConfirm.js';
  import { permissionStore } from '../../stores/permissions.svelte.js';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { i18n, t } from '../../stores/i18n.svelte.js';
  import { fromDatetimeLocal, toDatetimeLocal } from './utils.js';

  let { onChanged = null } = $props();

  const canManage = $derived($permissionStore.canManageITSM);

  /** Mirror of the server-side itsm_change_windows recurrence CHECK. */
  const RECURRENCE_RE =
    /^(DAILY|WEEKLY:(MON|TUE|WED|THU|FRI|SAT|SUN)(,(MON|TUE|WED|THU|FRI|SAT|SUN))*|MONTHLY:([1-9]|[12][0-9]|3[01]))$/;

  /** Window kind metadata: i18n label key + badge variant per value. */
  const KIND_META = {
    maintenance: { labelKey: 'itsm.windowKind.maintenance', variant: 'info' },
    blackout: { labelKey: 'itsm.windowKind.blackout', variant: 'danger' },
    freeze: { labelKey: 'itsm.windowKind.freeze', variant: 'danger' },
    business_event: { labelKey: 'itsm.windowKind.businessEvent', variant: 'info' },
    vendor_maintenance: { labelKey: 'itsm.windowKind.vendorMaintenance', variant: 'neutral' },
    outage: { labelKey: 'itsm.windowKind.outage', variant: 'danger' },
  };

  /** @type {Array<Record<string, any>>} */
  let windows = $state([]);
  let loading = $state(true);
  let error = $state('');

  let formOpen = $state(false);
  /** @type {Record<string, any> | null} */
  let editing = $state(null);
  let formName = $state('');
  let formKind = $state('maintenance');
  let formStart = $state('');
  let formEnd = $state('');
  let formRecurrence = $state('');
  let formDescription = $state('');
  let formError = $state('');
  let submitting = $state(false);

  const kindOptions = $derived(
    Object.entries(KIND_META).map(([value, meta]) => ({ value, label: t(meta.labelKey) }))
  );

  const windowInvalid = $derived(
    Boolean(formStart && formEnd) && new Date(formEnd).getTime() <= new Date(formStart).getTime()
  );
  const recurrenceInvalid = $derived(
    formRecurrence.trim() !== '' && !RECURRENCE_RE.test(formRecurrence.trim())
  );
  const submitDisabled = $derived(
    !formName.trim() || !formStart || !formEnd || windowInvalid || recurrenceInvalid || submitting
  );

  async function load() {
    loading = true;
    error = '';
    try {
      windows = (await itsmApi.changeWindows.getAll()) ?? [];
    } catch (e) {
      error = e?.message || 'error';
      windows = [];
    } finally {
      loading = false;
    }
  }

  onMount(load);

  let wasOpen = false;
  $effect(() => {
    if (formOpen && !wasOpen) {
      wasOpen = true;
      formName = editing?.name ?? '';
      formKind = editing?.kind ?? 'maintenance';
      formStart = toDatetimeLocal(editing?.starts_at);
      formEnd = toDatetimeLocal(editing?.ends_at);
      formRecurrence = editing?.recurrence ?? '';
      formDescription = editing?.description ?? '';
      formError = '';
    } else if (!formOpen) {
      wasOpen = false;
    }
  });

  function fmt(value) {
    if (!value) return '';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return '';
    return new Intl.DateTimeFormat(i18n.locale, {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    }).format(date);
  }

  function linkedChangeLabel(window) {
    if (window.change_reference) return String(window.change_reference);
    if (window.change_id != null) return `#${window.change_id}`;
    return '—';
  }

  async function submit() {
    if (submitDisabled) return;
    submitting = true;
    formError = '';
    const data = {
      name: formName.trim(),
      kind: formKind,
      starts_at: fromDatetimeLocal(formStart),
      ends_at: fromDatetimeLocal(formEnd),
      recurrence: formRecurrence.trim() || null,
      description: formDescription.trim(),
    };
    try {
      if (editing) {
        await itsmApi.changeWindows.update(editing.id, data);
        successToast(t('itsm.windowUpdated'));
      } else {
        await itsmApi.changeWindows.create(data);
        successToast(t('itsm.windowCreated'));
      }
      await load();
      onChanged?.();
      formOpen = false;
    } catch (e) {
      formError = e?.message || 'error';
      errorToast(formError);
    } finally {
      submitting = false;
    }
  }

  async function remove(window) {
    const ok = await confirm({
      title: t('itsm.deleteWindow'),
      message: t('itsm.deleteWindowConfirm'),
      confirmText: t('common.delete'),
      cancelText: t('common.cancel'),
    });
    if (!ok) return;
    try {
      await itsmApi.changeWindows.delete(window.id);
      successToast(t('itsm.windowDeleted'));
      await load();
      onChanged?.();
    } catch (e) {
      errorToast(e?.message || 'error');
    }
  }

  function openCreate() {
    editing = null;
    formOpen = true;
  }

  function openEdit(window) {
    editing = window;
    formOpen = true;
  }
</script>

<div data-testid="itsm-change-windows">
  <div class="mb-2 flex items-center justify-between">
    <h3 class="text-sm font-semibold" style="color: var(--ds-text);">{t('itsm.protectedWindows')}</h3>
    {#if canManage}
      <Button variant="primary" size="small" onclick={openCreate} dataTestid="itsm-change-window-add">
        {t('itsm.addWindow')}
      </Button>
    {/if}
  </div>

  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else if windows.length === 0}
    <p class="text-sm" style="color: var(--ds-text-subtle);">{t('itsm.noWindows')}</p>
  {:else}
    <div class="overflow-x-auto rounded-md border border-[var(--ds-border,#e5e7eb)]">
      <table class="w-full text-left text-sm">
        <thead>
          <tr class="border-b border-[var(--ds-border,#e5e7eb)] text-xs" style="color: var(--ds-text-subtle);">
            <th class="px-3 py-2 font-medium">{t('itsm.windowName')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.fieldWindowKind')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.windowRange')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.windowRecurrence')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.linkedChange')}</th>
            {#if canManage}
              <th class="px-3 py-2 font-medium"></th>
            {/if}
          </tr>
        </thead>
        <tbody>
          {#each windows as window (window.id)}
            <tr class="border-b border-[var(--ds-border,#e5e7eb)] last:border-b-0">
              <td class="px-3 py-2" style="color: var(--ds-text);">
                {window.name}
                {#if window.description}
                  <span class="block truncate text-xs" style="color: var(--ds-text-subtle);">
                    {window.description}
                  </span>
                {/if}
              </td>
              <td class="px-3 py-2">
                <Badge variant={KIND_META[window.kind]?.variant ?? 'neutral'} size="xs">
                  {KIND_META[window.kind] ? t(KIND_META[window.kind].labelKey) : window.kind}
                </Badge>
              </td>
              <td class="px-3 py-2 text-xs" style="color: var(--ds-text-subtle);">
                {fmt(window.starts_at)} – {fmt(window.ends_at)}
              </td>
              <td class="px-3 py-2 font-mono text-xs" style="color: var(--ds-text-subtle);">
                {window.recurrence || '—'}
              </td>
              <td class="px-3 py-2 text-xs" style="color: var(--ds-text-subtle);">
                {linkedChangeLabel(window)}
              </td>
              {#if canManage}
                <td class="px-3 py-2 text-right">
                  <div class="flex justify-end gap-1">
                    <Button
                      variant="ghost"
                      size="small"
                      onclick={() => openEdit(window)}
                      dataTestid={`itsm-change-window-edit-${window.id}`}
                    >
                      {t('common.edit')}
                    </Button>
                    <Button
                      variant="ghost"
                      size="small"
                      onclick={() => remove(window)}
                      dataTestid={`itsm-change-window-delete-${window.id}`}
                    >
                      {t('common.delete')}
                    </Button>
                  </div>
                </td>
              {/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<Modal
  bind:isOpen={formOpen}
  onSubmit={submit}
  submitDisabled={submitDisabled}
  maxWidth="max-w-lg"
  dataTestid="itsm-change-window-form"
>
  <div class="p-6">
    <h2 class="mb-4 text-lg font-semibold" style="color: var(--ds-text);">
      {editing ? t('itsm.editWindow') : t('itsm.addWindow')}
    </h2>

    {#if formError}
      <p class="mb-3 text-sm" style="color: var(--ds-text-danger);" data-testid="itsm-change-window-error">
        {formError}
      </p>
    {/if}

    <div class="space-y-4">
      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-window-name" style="color: var(--ds-text-subtle);">
          {t('itsm.windowName')}
        </label>
        <Input id="itsm-window-name" bind:value={formName} required dataTestid="itsm-window-name" />
        {#if !formName.trim()}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{t('itsm.nameRequired')}</p>
        {/if}
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-window-kind" style="color: var(--ds-text-subtle);">
          {t('itsm.fieldWindowKind')}
        </label>
        <Select id="itsm-window-kind" bind:value={formKind} options={kindOptions} />
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-window-start" style="color: var(--ds-text-subtle);">
            {t('itsm.windowStarts')}
          </label>
          <input
            id="itsm-window-start"
            type="datetime-local"
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
            bind:value={formStart}
            data-testid="itsm-window-start"
          />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-window-end" style="color: var(--ds-text-subtle);">
            {t('itsm.windowEnds')}
          </label>
          <input
            id="itsm-window-end"
            type="datetime-local"
            class="w-full rounded-md border px-3 py-2 text-sm"
            style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
            bind:value={formEnd}
            data-testid="itsm-window-end"
          />
          {#if windowInvalid}
            <p class="mt-1 text-xs" style="color: var(--ds-text-warning);" data-testid="itsm-window-range-hint">
              {t('itsm.windowEndInvalid')}
            </p>
          {/if}
        </div>
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-window-recurrence" style="color: var(--ds-text-subtle);">
          {t('itsm.windowRecurrence')}
        </label>
        <Input
          id="itsm-window-recurrence"
          bind:value={formRecurrence}
          placeholder="WEEKLY:MON,WED"
          dataTestid="itsm-window-recurrence"
        />
        {#if recurrenceInvalid}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);" data-testid="itsm-window-recurrence-hint">
            {t('itsm.windowRecurrenceInvalid')}
          </p>
        {/if}
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-window-description" style="color: var(--ds-text-subtle);">
          {t('itsm.windowDescription')}
        </label>
        <textarea
          id="itsm-window-description"
          class="w-full rounded-md border px-3 py-2 text-sm"
          style="border-color: var(--ds-border); background-color: var(--ds-surface-raised, #ffffff); color: var(--ds-text);"
          rows="3"
          bind:value={formDescription}
          data-testid="itsm-window-description"
        ></textarea>
      </div>
    </div>

    <div class="mt-6">
      <DialogFooter
        onCancel={() => (formOpen = false)}
        onConfirm={submit}
        confirmLabel={t('common.save')}
        confirmTestid="itsm-window-save"
        disabled={submitDisabled}
        loading={submitting}
        showKeyboardHint={true}
      />
    </div>
  </div>
</Modal>
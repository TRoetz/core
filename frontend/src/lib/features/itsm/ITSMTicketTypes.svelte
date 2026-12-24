<script>
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import Input from '../../components/Input.svelte';
  import { confirm } from '../../composables/useConfirm.js';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';
  import { typeIcon } from './utils.js';
  import ITSMAssetScopePicker from './ITSMAssetScopePicker.svelte';

  let {
    /** @type {Array<Record<string, any>>} */
    types = [],
    onRefreshed,
  } = $props();

  let typeEditorOpen = $state(false);
  /** null → create mode; a type row → edit mode. */
  let editingType = $state(null);
  let typeName = $state('');
  let typeDescription = $state('');
  let typeIconName = $state('');
  let typeColor = $state('');
  let typeOrder = $state(0);
  let typeIsActive = $state(true);
  /** @type {Array<Record<string, any>>} */
  let scopeTypes = $state([]);
  /** @type {Array<Record<string, any>>} */
  let scopeCategories = $state([]);
  let typeSaving = $state(false);
  let typeError = $state('');

  const typeSaveDisabled = $derived(!typeName.trim() || typeSaving);

  let wasTypeEditorOpen = false;
  $effect(() => {
    if (typeEditorOpen && !wasTypeEditorOpen) {
      wasTypeEditorOpen = true;
      typeName = editingType?.name ?? '';
      typeDescription = editingType?.description ?? '';
      typeIconName = editingType?.icon ?? '';
      typeColor = editingType?.color ?? '';
      typeOrder = editingType?.display_order ?? 0;
      typeIsActive = editingType?.is_active ?? true;
      scopeTypes = editingType?.asset_types ?? [];
      scopeCategories = editingType?.asset_categories ?? [];
      typeError = '';
    } else if (!typeEditorOpen) {
      wasTypeEditorOpen = false;
    }
  });

  async function toggleActive(type, active) {
    try {
      await itsmApi.ticketTypes.update(type.id, { is_active: active });
      onRefreshed();
    } catch (e) {
      errorToast(e?.message || 'error');
    }
  }

  async function saveType() {
    if (typeSaveDisabled) return;
    typeSaving = true;
    typeError = '';
    try {
      const data = {
        name: typeName.trim(),
        description: typeDescription.trim(),
        icon: typeIconName.trim(),
        color: typeColor.trim(),
        display_order: Number(typeOrder) || 0,
        is_active: typeIsActive,
        asset_type_ids: scopeTypes.map((s) => s.id),
        asset_category_ids: scopeCategories.map((s) => s.id),
      };
      if (editingType) {
        await itsmApi.ticketTypes.update(editingType.id, data);
      } else {
        await itsmApi.ticketTypes.create(data);
      }
      successToast(t('itsm.typeSaved'));
      typeEditorOpen = false;
      onRefreshed();
    } catch (e) {
      // 409 duplicate-name conflicts carry the server message.
      typeError = e?.message || 'error';
      errorToast(typeError);
    } finally {
      typeSaving = false;
    }
  }

  async function removeType(type) {
    const ok = await confirm({
      title: t('common.delete'),
      message: t('itsm.deleteTypeConfirm'),
      confirmText: t('common.delete'),
      cancelText: t('common.cancel'),
    });
    if (!ok) return;
    try {
      await itsmApi.ticketTypes.delete(type.id);
      successToast(t('itsm.typeDeleted'));
      onRefreshed();
    } catch (e) {
      // 409 "type in use" conflicts carry the server message.
      errorToast(e?.message || 'error');
    }
  }
</script>

<div class="px-6 py-4" data-testid="itsm-types">
  <div class="mb-4 flex justify-end">
    <Button
      variant="primary"
      onclick={() => {
        editingType = null;
        typeEditorOpen = true;
      }}
      dataTestid="itsm-new-type"
    >
      {t('itsm.newTicketType')}
    </Button>
  </div>

  {#if types.length === 0}
    <EmptyState title={t('itsm.noTypes')} description={t('itsm.noTypesHint')} />
  {:else}
    <div class="overflow-x-auto rounded-md border border-[var(--ds-border,#e5e7eb)]">
      <table class="w-full text-left text-sm">
        <thead>
          <tr
            class="border-b border-[var(--ds-border,#e5e7eb)] text-xs text-[var(--ds-text-subtle,#6b778c)]"
          >
            <th class="px-3 py-2 font-medium">{t('itsm.typeName')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.typeDescription')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.cmdbScope')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.typeActive')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.typeOrder')}</th>
            <th class="px-3 py-2 font-medium">{t('itsm.ticketCount')}</th>
            <th class="px-3 py-2" aria-label={t('itsm.typesTab')}></th>
          </tr>
        </thead>
        <tbody>
          {#each types as type (type.id)}
            {@const Icon = typeIcon(type.icon)}
            <tr class="border-b border-[var(--ds-border,#e5e7eb)] last:border-b-0" data-testid="itsm-type-row">
              <td class="px-3 py-2">
                <span class="flex items-center gap-2 font-medium" style="color: var(--ds-text);">
                  <Icon class="h-4 w-4 shrink-0" />
                  {type.name}
                  {#if !type.is_active}
                    <Badge variant="neutral">{t('itsm.typeInactive')}</Badge>
                  {/if}
                </span>
              </td>
              <td class="max-w-72 truncate px-3 py-2" title={type.description}>
                {type.description || '—'}
              </td>
              <td class="max-w-48 truncate px-3 py-2 text-xs" style="color: var(--ds-text-subtle);" title={[...(type.asset_types ?? []), ...(type.asset_categories ?? [])].map((s) => s.name).join(', ')}>
                {[...(type.asset_types ?? []), ...(type.asset_categories ?? [])].map((s) => s.name).join(', ') || t('itsm.assetScopeAll')}
              </td>
              <td class="px-3 py-2">
                <input
                  type="checkbox"
                  checked={type.is_active}
                  onchange={(e) => toggleActive(type, e.currentTarget.checked)}
                  data-testid="itsm-type-active"
                  aria-label={t('itsm.typeActive')}
                />
              </td>
              <td class="px-3 py-2">{type.display_order}</td>
              <td class="px-3 py-2">{type.ticket_count ?? 0}</td>
              <td class="px-3 py-2">
                <div class="flex justify-end gap-2">
                  <Button
                    variant="ghost"
                    size="small"
                    onclick={() => {
                      editingType = type;
                      typeEditorOpen = true;
                    }}
                    dataTestid="itsm-type-edit"
                  >
                    {t('common.edit')}
                  </Button>
                  <Button
                    variant="danger"
                    size="small"
                    onclick={() => removeType(type)}
                    dataTestid="itsm-type-delete"
                  >
                    {t('common.delete')}
                  </Button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<Modal
  bind:isOpen={typeEditorOpen}
  onSubmit={saveType}
  submitDisabled={typeSaveDisabled}
  maxWidth="max-w-lg"
  dataTestid="itsm-type-editor"
>
  <div class="p-6">
    <h2 class="mb-4 text-lg font-semibold" style="color: var(--ds-text);">
      {editingType ? t('itsm.editTicketType') : t('itsm.newTicketType')}
    </h2>

    {#if typeError}
      <p class="mb-3 text-sm" style="color: var(--ds-text-danger);" data-testid="itsm-type-error">
        {typeError}
      </p>
    {/if}

    <div class="space-y-4">
      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-type-name" style="color: var(--ds-text-subtle);">
          {t('itsm.typeName')}
        </label>
        <Input id="itsm-type-name" bind:value={typeName} required dataTestid="itsm-type-name" />
        {#if !typeName.trim()}
          <p class="mt-1 text-xs" style="color: var(--ds-text-warning);">{t('itsm.nameRequired')}</p>
        {/if}
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium" for="itsm-type-description" style="color: var(--ds-text-subtle);">
          {t('itsm.typeDescription')}
        </label>
        <Input id="itsm-type-description" bind:value={typeDescription} dataTestid="itsm-type-description" />
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-type-icon" style="color: var(--ds-text-subtle);">
            {t('itsm.typeIcon')}
          </label>
          <Input id="itsm-type-icon" bind:value={typeIconName} dataTestid="itsm-type-icon" />
        </div>
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-type-color" style="color: var(--ds-text-subtle);">
            {t('itsm.typeColor')}
          </label>
          <Input id="itsm-type-color" bind:value={typeColor} dataTestid="itsm-type-color" />
        </div>
      </div>

      <div class="grid grid-cols-2 gap-4">
        <ITSMAssetScopePicker
          label={t('itsm.fieldAssetTypes')}
          bind:selected={scopeTypes}
          search={itsmApi.assetTypeOptions}
          testid="itsm-type-scope-types"
        />
        <ITSMAssetScopePicker
          label={t('itsm.fieldAssetCategories')}
          bind:selected={scopeCategories}
          search={itsmApi.assetCategoryOptions}
          testid="itsm-type-scope-categories"
        />
      </div>

      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="mb-1 block text-sm font-medium" for="itsm-type-order" style="color: var(--ds-text-subtle);">
            {t('itsm.typeOrder')}
          </label>
          <Input id="itsm-type-order" type="number" bind:value={typeOrder} dataTestid="itsm-type-order" />
        </div>
        <div class="flex items-end pb-2">
          <label class="flex items-center gap-2 text-sm" style="color: var(--ds-text);">
            <input type="checkbox" bind:checked={typeIsActive} data-testid="itsm-type-editor-active" />
            {t('itsm.typeActive')}
          </label>
        </div>
      </div>
    </div>

    <div class="mt-6">
      <DialogFooter
        onCancel={() => (typeEditorOpen = false)}
        onConfirm={saveType}
        confirmLabel={t('common.save')}
        confirmTestid="itsm-type-save"
        disabled={typeSaveDisabled}
        loading={typeSaving}
        showKeyboardHint={true}
      />
    </div>
  </div>
</Modal>
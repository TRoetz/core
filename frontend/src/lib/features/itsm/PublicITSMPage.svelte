<script>
  import { onMount } from 'svelte';
  import IconTicket from '@tabler/icons-svelte-runes/icons/ticket';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Button from '../../components/Button.svelte';
  import Input from '../../components/Input.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import DialogFooter from '../../dialogs/DialogFooter.svelte';
  import Modal from '../../dialogs/Modal.svelte';
  import { t } from '../../stores/i18n.svelte.js';
  import { typeIcon } from './utils.js';

  /** 'loading' | 'disabled' | 'ready' | 'error' */
  let phase = $state('loading');
  /** @type {Array<Record<string, any>>} */
  let types = $state([]);
  let loadError = $state('');

  let selectedType = $state(null);
  let formOpen = $state(false);
  let formTitle = $state('');
  let formDescription = $state('');
  let formName = $state('');
  let formEmail = $state('');
  let submitting = $state(false);
  let formError = $state('');
  /** @type {{ id: number | string, reference: string } | null} */
  let created = $state(null);

  const submitDisabled = $derived(
    !formTitle.trim() || !formName.trim() || !formEmail.trim() || submitting || created != null
  );

  async function load() {
    phase = 'loading';
    loadError = '';
    try {
      const config = await itsmApi.publicConfig();
      if (!config?.enabled) {
        phase = 'disabled';
        return;
      }
      types = config.types ?? [];
      phase = 'ready';
    } catch (e) {
      loadError = e?.message || t('itsm.publicLoadError');
      phase = 'error';
    }
  }

  onMount(load);

  function openForm(type) {
    selectedType = type;
    resetForm();
    formOpen = true;
  }

  function resetForm() {
    formTitle = '';
    formDescription = '';
    formName = '';
    formEmail = '';
    formError = '';
    created = null;
  }

  async function submit() {
    if (submitDisabled || !selectedType) return;
    submitting = true;
    formError = '';
    try {
      created = await itsmApi.publicCreateTicket({
        title: formTitle.trim(),
        description: formDescription.trim(),
        ticket_type_id: selectedType.id,
        requester_name: formName.trim(),
        requester_email: formEmail.trim(),
      });
    } catch (e) {
      // 400 responses carry the server-side validation message; show it inline.
      formError = e?.message || 'error';
    } finally {
      submitting = false;
    }
  }
</script>

<div
  class="min-h-screen"
  style="background-color: var(--ds-surface, #fafbfc);"
  data-testid="itsm-public-page"
>
  <div class="mx-auto max-w-4xl px-6 py-12">
    <header class="mb-10 text-center">
      <span class="mb-3 inline-flex text-[var(--ds-accent-blue,#2563eb)]">
        <IconTicket class="h-10 w-10" />
      </span>
      <h1 class="text-2xl font-semibold text-[var(--ds-text,#111827)]">{t('itsm.publicTitle')}</h1>
      <p class="mt-2 text-sm text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.publicSubtitle')}</p>
    </header>

    {#if phase === 'loading'}
      <StateDisplay type="loading" message={t('common.loading')} />
    {:else if phase === 'disabled'}
      <div
        class="rounded-lg border border-[var(--ds-border,#e5e7eb)] bg-[var(--ds-surface-raised,#ffffff)] p-8 text-center"
        data-testid="itsm-public-disabled"
      >
        <h2 class="text-lg font-semibold text-[var(--ds-text,#111827)]">
          {t('itsm.publicDisabledTitle')}
        </h2>
        <p class="mt-2 text-sm text-[var(--ds-text-subtle,#6b778c)]">
          {t('itsm.publicDisabledMessage')}
        </p>
      </div>
    {:else if phase === 'error'}
      <StateDisplay
        type="error"
        message={loadError}
        onRetry={load}
        retryLabel={t('common.retry')}
      />
    {:else}
      <h2 class="mb-4 text-center text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]">
        {t('itsm.publicChooseType')}
      </h2>
      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {#each types as type (type.id)}
          {@const Icon = typeIcon(type.icon)}
          <button
            type="button"
            class="flex min-h-[150px] flex-col items-center justify-center rounded-lg border border-[var(--ds-border,#e5e7eb)] bg-[var(--ds-surface-raised,#ffffff)] p-6 text-center transition-colors hover:border-[var(--ds-accent-blue,#2563eb)] focus-visible:border-[var(--ds-accent-blue,#2563eb)] focus-visible:outline-none"
            onclick={() => openForm(type)}
            data-testid="itsm-public-type"
          >
            <span class="text-[var(--ds-accent-blue,#2563eb)]">
              <Icon class="h-7 w-7" />
            </span>
            <span class="mt-3 text-base font-semibold text-[var(--ds-text,#111827)]">
              {type.name}
            </span>
            {#if type.description}
              <span class="mt-1 text-sm text-[var(--ds-text-subtle,#6b778c)]">
                {type.description}
              </span>
            {/if}
          </button>
        {/each}
      </div>
    {/if}
  </div>
</div>

<Modal
  bind:isOpen={formOpen}
  onSubmit={submit}
  submitDisabled={submitDisabled}
  maxWidth="max-w-xl"
  dataTestid="itsm-public-form"
>
  <div class="p-6">
    {#if created}
      <div class="text-center" data-testid="itsm-public-success">
        <h2 class="text-lg font-semibold text-[var(--ds-text,#111827)]">
          {t('itsm.publicSuccessTitle')}
        </h2>
        <p class="mt-2 text-sm text-[var(--ds-text-subtle,#6b778c)]">
          {t('itsm.publicSuccessMessage', { reference: created.reference })}
        </p>
        <p class="mt-3 font-mono text-sm text-[var(--ds-text,#111827)]">{created.reference}</p>
        <div class="mt-6 flex justify-center">
          <Button variant="primary" onclick={resetForm} dataTestid="itsm-public-another">
            {t('itsm.publicAnother')}
          </Button>
        </div>
      </div>
    {:else}
      <h2 class="mb-1 text-lg font-semibold text-[var(--ds-text,#111827)]">
        {t('itsm.newTicket')}
      </h2>
      {#if selectedType}
        <p class="mb-4 text-sm text-[var(--ds-text-subtle,#6b778c)]">{selectedType.name}</p>
      {/if}

      {#if formError}
        <p class="mb-3 text-sm text-[var(--ds-text-danger,#dc2626)]" data-testid="itsm-public-error">
          {formError}
        </p>
      {/if}

      <div class="space-y-4">
        <div>
          <label
            class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
            for="itsm-public-title"
          >
            {t('itsm.fieldTitle')}
          </label>
          <Input id="itsm-public-title" bind:value={formTitle} required dataTestid="itsm-public-title" />
          {#if !formTitle.trim()}
            <p class="mt-1 text-xs text-[var(--ds-text-warning,#d97706)]">{t('itsm.titleRequired')}</p>
          {/if}
        </div>

        <div>
          <label
            class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
            for="itsm-public-description"
          >
            {t('itsm.fieldDescription')}
          </label>
          <textarea
            id="itsm-public-description"
            class="w-full rounded-md border border-[var(--ds-border,#e5e7eb)] bg-[var(--ds-background-input,#ffffff)] px-3 py-2 text-sm text-[var(--ds-text,#111827)]"
            rows="4"
            bind:value={formDescription}
            data-testid="itsm-public-description"
          ></textarea>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <label
              class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
              for="itsm-public-name"
            >
              {t('itsm.fieldRequesterName')}
            </label>
            <Input id="itsm-public-name" bind:value={formName} required dataTestid="itsm-public-name" />
            {#if !formName.trim()}
              <p class="mt-1 text-xs text-[var(--ds-text-warning,#d97706)]">{t('itsm.nameRequired')}</p>
            {/if}
          </div>
          <div>
            <label
              class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
              for="itsm-public-email"
            >
              {t('itsm.fieldRequesterEmail')}
            </label>
            <Input
              id="itsm-public-email"
              type="email"
              bind:value={formEmail}
              required
              dataTestid="itsm-public-email"
            />
            {#if !formEmail.trim()}
              <p class="mt-1 text-xs text-[var(--ds-text-warning,#d97706)]">{t('itsm.emailRequired')}</p>
            {/if}
          </div>
        </div>
      </div>

      <div class="mt-6">
        <DialogFooter
          onCancel={() => (formOpen = false)}
          onConfirm={submit}
          confirmLabel={t('itsm.publicSubmit')}
          confirmTestid="itsm-public-submit"
          disabled={submitDisabled}
          loading={submitting}
          showKeyboardHint={true}
        />
      </div>
    {/if}
  </div>
</Modal>
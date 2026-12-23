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
  let formRequesterName = $state('');
  let formRequesterEmail = $state('');

  /** @type {Array<Record<string, any>>} */
  let userOptions = $state([]);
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

  const assigneeOptions = $derived([
    { value: 0, label: t('itsm.unassigned') },
    ...userOptions.map((user) => ({
      value: user.id,
      label: `${user.first_name ?? ''} ${user.last_name ?? ''}`.trim() || user.email,
    })),
  ]);

  const submitDisabled = $derived(!formTitle.trim() || !formTypeId || submitting);

  function resetForm() {
    formTitle = ticket?.title ?? '';
    formDescription = ticket?.description ?? '';
    formTypeId = ticket?.ticket_type_id != null ? String(ticket.ticket_type_id) : '';
    formPriority = ticket?.priority ?? 'medium';
    formStatus = ticket?.status ?? 'open';
    formAssignee = ticket?.assignee_id ?? 0;
    formRequesterName = ticket?.requester_name ?? '';
    formRequesterEmail = ticket?.requester_email ?? '';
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
  });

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
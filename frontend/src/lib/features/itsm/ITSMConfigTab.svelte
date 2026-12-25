<script>
  import { onMount } from 'svelte';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Button from '../../components/Button.svelte';
  import Checkbox from '../../components/Checkbox.svelte';
  import Input from '../../components/Input.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import Textarea from '../../components/Textarea.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import { errorToast, successToast } from '../../stores/toasts.svelte.js';
  import { t } from '../../stores/i18n.svelte.js';

  let loading = $state(true);
  let error = $state('');
  let saving = $state(false);

  let publicEnabled = $state(false);
  let aiTriageEnabled = $state(false);
  let backlogAssignmentEnabled = $state(false);
  let aiTriagePrompt = $state('');
  let stepflowUrl = $state('');
  let tokenSet = $state(false);
  let stepflowToken = $state('');
  let clearToken = $state(false);

  async function load() {
    loading = true;
    error = '';
    try {
      const config = await itsmApi.getConfig();
      publicEnabled = Boolean(config?.public_enabled);
      aiTriageEnabled = Boolean(config?.ai_triage_enabled);
      backlogAssignmentEnabled = Boolean(config?.backlog_assignment_enabled);
      aiTriagePrompt = config?.ai_triage_prompt ?? '';
      stepflowUrl = config?.stepflow_url ?? '';
      tokenSet = Boolean(config?.stepflow_token_set);
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function save() {
    if (saving) return;
    saving = true;
    try {
      /** @type {Record<string, any>} */
      const data = {
        public_enabled: publicEnabled,
        ai_triage_enabled: aiTriageEnabled,
        backlog_assignment_enabled: backlogAssignmentEnabled,
        ai_triage_prompt: aiTriagePrompt,
        stepflow_url: stepflowUrl.trim(),
      };
      // An empty token input keeps the stored value; the clear flag wipes it.
      if (stepflowToken) data.stepflow_token = stepflowToken;
      if (clearToken) data.stepflow_token_clear = true;
      await itsmApi.saveConfig(data);
      successToast(t('itsm.configSaved'));
      await load();
    } catch (e) {
      errorToast(e?.message || 'error');
    } finally {
      saving = false;
    }
  }
</script>

<div class="px-6 py-4" data-testid="itsm-config-tab">
  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else}
    <div class="max-w-2xl space-y-6">
      <section
        class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
        data-testid="itsm-config-public"
      >
        <Toggle bind:checked={publicEnabled} label={t('itsm.configPublicEnabled')} />
        <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
          {t('itsm.configPublicEnabledHint')}
        </p>
      </section>

      <section
        class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
        data-testid="itsm-config-backlog"
      >
        <Toggle
          bind:checked={backlogAssignmentEnabled}
          label={t('itsm.configBacklogAssignment')}
        />
        <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
          {t('itsm.configBacklogAssignmentHint')}
        </p>
      </section>

      <section
        class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
        data-testid="itsm-config-ai"
      >
        <Toggle bind:checked={aiTriageEnabled} label={t('itsm.configAiTriage')} />
        <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
          {t('itsm.configAiTriageHint')}
        </p>

        <div class="mt-4">
          <label
            class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
            for="itsm-config-prompt"
          >
            {t('itsm.configPrompt')}
          </label>
          <Textarea
            id="itsm-config-prompt"
            bind:value={aiTriagePrompt}
            rows={4}
            data-testid="itsm-config-prompt"
          />
          <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
            {t('itsm.configPromptHint')}
          </p>
        </div>
      </section>

      <section
        class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
        data-testid="itsm-config-stepflow"
      >
        <div>
          <label
            class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
            for="itsm-config-stepflow-url"
          >
            {t('itsm.configStepflowUrl')}
          </label>
          <Input
            id="itsm-config-stepflow-url"
            bind:value={stepflowUrl}
            dataTestid="itsm-config-stepflow-url"
          />
          <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
            {t('itsm.configStepflowUrlHint')}
          </p>
        </div>

        <div class="mt-4">
          <label
            class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
            for="itsm-config-stepflow-token"
          >
            {t('itsm.configStepflowToken')}
          </label>
          <Input
            id="itsm-config-stepflow-token"
            type="password"
            bind:value={stepflowToken}
            placeholder={tokenSet ? t('itsm.configTokenSet') : t('itsm.configTokenUnset')}
            dataTestid="itsm-config-stepflow-token"
          />
          {#if tokenSet}
            <div class="mt-2">
              <Checkbox
                bind:checked={clearToken}
                label={t('itsm.configTokenClear')}
                dataTestid="itsm-config-token-clear"
              />
            </div>
          {/if}
        </div>
      </section>

      <div>
        <Button variant="primary" loading={saving} onclick={save} dataTestid="itsm-config-save">
          {t('common.save')}
        </Button>
      </div>
    </div>
  {/if}
</div>
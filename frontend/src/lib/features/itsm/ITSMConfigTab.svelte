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
  let notifyEmailEnabled = $state(false);
  let notifyTeamsEnabled = $state(false);
  let notifyTeamsWebhook = $state('');
  let notifyTeamsWebhookSet = $state(false);
  let clearTeamsWebhook = $state(false);
  let notifySlackEnabled = $state(false);
  let notifySlackWebhook = $state('');
  let notifySlackWebhookSet = $state(false);
  let clearSlackWebhook = $state(false);
  let testing = $state(false);
  /** @type {Record<string, string> | null} */
  let testResults = $state(null);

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
      notifyEmailEnabled = Boolean(config?.notify_email_enabled);
      notifyTeamsEnabled = Boolean(config?.notify_teams_enabled);
      // Webhook URLs are write-only and never returned by GET; only the
      // presence flags are read here.
      notifyTeamsWebhookSet = Boolean(config?.notify_teams_webhook_set);
      notifySlackEnabled = Boolean(config?.notify_slack_enabled);
      notifySlackWebhookSet = Boolean(config?.notify_slack_webhook_set);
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
        notify_email_enabled: notifyEmailEnabled,
        notify_teams_enabled: notifyTeamsEnabled,
        notify_slack_enabled: notifySlackEnabled,
      };
      // An empty token input keeps the stored value; the clear flag wipes it.
      if (stepflowToken) data.stepflow_token = stepflowToken;
      if (clearToken) data.stepflow_token_clear = true;
      // Webhook URLs are write-only: an empty input keeps the stored value,
      // the clear flag wipes it, and a typed URL overwrites it.
      if (notifyTeamsWebhook.trim()) data.notify_teams_webhook = notifyTeamsWebhook.trim();
      else if (clearTeamsWebhook) data.notify_teams_webhook_clear = true;
      if (notifySlackWebhook.trim()) data.notify_slack_webhook = notifySlackWebhook.trim();
      else if (clearSlackWebhook) data.notify_slack_webhook_clear = true;
      await itsmApi.saveConfig(data);
      successToast(t('itsm.configSaved'));
      await load();
    } catch (e) {
      errorToast(e?.message || 'error');
    } finally {
      saving = false;
    }
  }

  function clearTeamsWebhookUrl() {
    clearTeamsWebhook = true;
    notifyTeamsWebhook = '';
  }

  function clearSlackWebhookUrl() {
    clearSlackWebhook = true;
    notifySlackWebhook = '';
  }

  async function runTest() {
    if (testing) return;
    testing = true;
    testResults = null;
    try {
      const response = await itsmApi.testNotifications();
      testResults = response?.results ?? {};
      const hasError = Object.values(testResults).some((value) =>
        String(value).startsWith('error:')
      );
      if (hasError) errorToast(t('itsm.configNotifyTestFailed'));
      else successToast(t('itsm.configNotifyTestSent'));
    } catch (e) {
      errorToast(e?.message || 'error');
    } finally {
      testing = false;
    }
  }

  function notifyChannelLabel(channel) {
    if (channel === 'email') return t('itsm.configNotifyEmail');
    if (channel === 'teams') return t('itsm.configNotifyTeams');
    if (channel === 'slack') return t('itsm.configNotifySlack');
    return channel;
  }

  // The test endpoint reports a per-channel status; map the known values to
  // localized labels and show anything else (e.g. "error: …") verbatim.
  function notifyResultLabel(status) {
    const value = String(status ?? '');
    if (value === 'sent') return t('itsm.notifyResultSent');
    if (value === 'smtp not configured') return t('itsm.notifyResultEmailNotConfigured');
    if (value === 'webhook not configured') return t('itsm.notifyResultWebhookNotConfigured');
    return value;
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

      <section
        class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
        data-testid="itsm-config-notifications"
      >
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.configNotifyTitle')}</h3>

        <div>
          <Toggle
            bind:checked={notifyEmailEnabled}
            label={t('itsm.configNotifyEmail')}
            dataTestid="itsm-config-notify-email"
          />
          <p class="mt-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
            {t('itsm.configNotifyEmailHint')}
          </p>
        </div>

        <div class="mt-4">
          <Toggle
            bind:checked={notifyTeamsEnabled}
            label={t('itsm.configNotifyTeams')}
            dataTestid="itsm-config-notify-teams"
          />
          <div class="mt-2">
            <label
              class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
              for="itsm-config-notify-teams-webhook"
            >
              {t('itsm.configNotifyTeamsWebhook')}
            </label>
            <Input
              id="itsm-config-notify-teams-webhook"
              type="password"
              bind:value={notifyTeamsWebhook}
              placeholder={notifyTeamsWebhookSet ? t('itsm.configWebhookSet') : ''}
              oninput={() => (clearTeamsWebhook = false)}
              dataTestid="itsm-config-notify-teams-webhook"
            />
            {#if notifyTeamsWebhookSet}
              <div class="mt-2">
                <Button
                  size="small"
                  onclick={clearTeamsWebhookUrl}
                  dataTestid="itsm-config-notify-teams-webhook-clear"
                >
                  {t('itsm.configWebhookClear')}
                </Button>
              </div>
            {/if}
          </div>
        </div>

        <div class="mt-4">
          <Toggle
            bind:checked={notifySlackEnabled}
            label={t('itsm.configNotifySlack')}
            dataTestid="itsm-config-notify-slack"
          />
          <div class="mt-2">
            <label
              class="mb-1 block text-sm font-medium text-[var(--ds-text-subtle,#6b778c)]"
              for="itsm-config-notify-slack-webhook"
            >
              {t('itsm.configNotifySlackWebhook')}
            </label>
            <Input
              id="itsm-config-notify-slack-webhook"
              type="password"
              bind:value={notifySlackWebhook}
              placeholder={notifySlackWebhookSet ? t('itsm.configWebhookSet') : ''}
              oninput={() => (clearSlackWebhook = false)}
              dataTestid="itsm-config-notify-slack-webhook"
            />
            {#if notifySlackWebhookSet}
              <div class="mt-2">
                <Button
                  size="small"
                  onclick={clearSlackWebhookUrl}
                  dataTestid="itsm-config-notify-slack-webhook-clear"
                >
                  {t('itsm.configWebhookClear')}
                </Button>
              </div>
            {/if}
          </div>
        </div>

        <div class="mt-4">
          <Button
            loading={testing}
            disabled={!notifyEmailEnabled && !notifyTeamsEnabled && !notifySlackEnabled}
            onclick={runTest}
            dataTestid="itsm-config-notify-test"
          >
            {t('itsm.configNotifyTest')}
          </Button>
          {#if testResults}
            <ul class="mt-3 space-y-1 text-xs text-[var(--ds-text-subtle,#6b778c)]">
              {#each Object.entries(testResults) as [channel, status] (channel)}
                <li data-testid={`itsm-notify-result-${channel}`}>
                  {notifyChannelLabel(channel)}: {notifyResultLabel(status)}
                </li>
              {/each}
            </ul>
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
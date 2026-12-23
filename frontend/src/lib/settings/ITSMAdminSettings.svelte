<script>
  // Administration → ITSM: the module's management surfaces (configuration +
  // ticket-type catalogue) moved out of the ITSM module tabs so helpdesk staff
  // work in /itsm and administrators manage it here. Both sections reuse the
  // module components verbatim; the API enforces itsm.manage regardless.
  import { onMount } from 'svelte';
  import IconTicket from '@tabler/icons-svelte-runes/icons/ticket';
  import { itsm as itsmApi } from '../api/itsm.js';
  import StateDisplay from '../components/StateDisplay.svelte';
  import PageHeader from '../layout/PageHeader.svelte';
  import { t } from '../stores/i18n.svelte.js';
  import ITSMConfigTab from '../features/itsm/ITSMConfigTab.svelte';
  import ITSMTicketTypes from '../features/itsm/ITSMTicketTypes.svelte';

  let loading = $state(true);
  let error = $state('');
  /** @type {Array<Record<string, any>>} */
  let types = $state([]);

  async function loadTypes() {
    try {
      types = (await itsmApi.ticketTypes.getAll()) ?? [];
    } catch (e) {
      error = e?.message || 'error';
    }
  }

  async function load() {
    loading = true;
    error = '';
    await loadTypes();
    loading = false;
  }

  onMount(load);
</script>

<div class="px-6">
  <PageHeader
    icon={IconTicket}
    title={t('itsm.title')}
    subtitle={t('itsm.subtitle')}
    marginClass="mt-4 mb-8"
  />
</div>

{#if loading}
  <StateDisplay type="loading" message={t('common.loading')} />
{:else if error}
  <StateDisplay
    type="error"
    message={error}
    onRetry={load}
    retryLabel={t('common.retry')}
  />
{:else}
  <div class="space-y-10 px-6 pb-10">
    <section>
      <h2 class="mb-4 text-base font-semibold text-[var(--ds-text,#111827)]">
        {t('itsm.configTab')}
      </h2>
      <ITSMConfigTab />
    </section>
    <section>
      <h2 class="mb-4 text-base font-semibold text-[var(--ds-text,#111827)]">
        {t('itsm.typesTab')}
      </h2>
      <ITSMTicketTypes {types} onRefreshed={loadTypes} />
    </section>
  </div>
{/if}
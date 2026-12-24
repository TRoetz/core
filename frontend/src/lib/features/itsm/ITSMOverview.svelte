<script>
  import { onMount } from 'svelte';
  import IconChevronDown from '@tabler/icons-svelte-runes/icons/chevron-down';
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import ColorDot from '../../components/ColorDot.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { navigate } from '../../router.js';
  import { permissionStore } from '../../stores/permissions.svelte.js';
  import { i18n, t } from '../../stores/i18n.svelte.js';
  import ChangeCalendar from './ChangeCalendar.svelte';
  import ChangeFormModal from './ChangeFormModal.svelte';
  import ChangeWindowsManager from './ChangeWindowsManager.svelte';
  import { PRIORITY_META, STATUS_META } from './utils.js';

  const canManage = $derived($permissionStore.canManageITSM);

  let loading = $state(true);
  let error = $state('');
  /** @type {{ total_tickets?: number, unassigned_open?: number, by_status?: Array<{key: string, name: string, count: number}>, by_type?: Array<{key: string, name: string, count: number}>, by_priority?: Array<{key: string, name: string, count: number}> }} */
  let summary = $state({});

  // Change-management aggregates. Loaded alongside the summary but rendered
  // independently so a failure here never blanks the ticket overview.
  /** @type {{ availability_pct?: number, success_rate_pct?: number | null, total_changes?: number, scheduled_changes?: number } | null} */
  let metrics = $state(null);
  /** @type {Array<Record<string, any>>} */
  let upcoming = $state([]);
  let changesLoading = $state(true);
  let changesError = $state('');
  let windowsOpen = $state(false);
  /** @type {Record<string, any> | null} */
  let formChange = $state(null);
  let formOpen = $state(false);

  const RISK_DOT_COLORS = { high: '#ef4444', medium: '#f59e0b', low: '#22c55e' };

  function ymd(date) {
    const pad = (n) => String(n).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  }

  function fmtWindow(startISO, endISO) {
    const fmt = (value) => {
      if (!value) return '';
      const date = new Date(value);
      if (Number.isNaN(date.getTime())) return '';
      return new Intl.DateTimeFormat(i18n.locale, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
      }).format(date);
    };
    const start = fmt(startISO);
    const end = fmt(endISO);
    if (start && end) return `${start} – ${end}`;
    return start || end || '—';
  }

  async function load() {
    loading = true;
    error = '';
    try {
      summary = (await itsmApi.summary()) ?? {};
    } catch (e) {
      error = e?.message || 'error';
    } finally {
      loading = false;
    }
  }

  async function loadChanges() {
    changesLoading = true;
    changesError = '';
    try {
      const today = new Date();
      today.setHours(0, 0, 0, 0);
      const horizon = new Date(today);
      horizon.setDate(horizon.getDate() + 120);
      const [nextMetrics, list] = await Promise.all([
        itsmApi.changeMetrics(30),
        itsmApi.changes.getAll({ from: ymd(today), to: ymd(horizon) }),
      ]);
      metrics = nextMetrics ?? null;
      upcoming = (list ?? [])
        .filter((change) => change.window_start && new Date(change.window_start) >= today)
        .sort((a, b) => new Date(a.window_start).getTime() - new Date(b.window_start).getTime())
        .slice(0, 5);
    } catch (e) {
      changesError = e?.message || 'error';
      metrics = null;
      upcoming = [];
    } finally {
      changesLoading = false;
    }
  }

  function openChange(change) {
    formChange = change;
    formOpen = true;
  }

  function handleFormSuccess() {
    loadChanges();
  }

  onMount(() => {
    load();
    loadChanges();
  });
</script>

<div class="px-6 py-4" data-testid="itsm-overview">
  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else}
    <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
        <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.summaryTotal')}</div>
        <div class="text-2xl font-semibold" data-testid="itsm-summary-total">
          {summary.total_tickets ?? 0}
        </div>
      </div>
      <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
        <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.summaryUnassigned')}</div>
        <div class="text-2xl font-semibold" data-testid="itsm-summary-unassigned">
          {summary.unassigned_open ?? 0}
        </div>
      </div>
    </div>

    <div class="mt-6 grid gap-6 lg:grid-cols-3">
      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byStatus')}</h3>
        <ul class="space-y-2">
          {#each summary.by_status ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <Badge variant={STATUS_META[row.key]?.variant ?? 'neutral'}>
                {STATUS_META[row.key] ? t(STATUS_META[row.key].labelKey) : row.name}
              </Badge>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>

      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byType')}</h3>
        <ul class="space-y-2">
          {#each summary.by_type ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <span class="truncate">{row.name}</span>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>

      <section class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
        <h3 class="mb-3 text-sm font-semibold">{t('itsm.byPriority')}</h3>
        <ul class="space-y-2">
          {#each summary.by_priority ?? [] as row (row.key)}
            <li class="flex items-center justify-between text-sm">
              <Badge variant={PRIORITY_META[row.key]?.variant ?? 'neutral'}>
                {PRIORITY_META[row.key] ? t(PRIORITY_META[row.key].labelKey) : row.name}
              </Badge>
              <span class="font-medium">{row.count}</span>
            </li>
          {/each}
        </ul>
      </section>
    </div>

    <!-- Change Management ------------------------------------------------ -->
    <section class="mt-8" data-testid="itsm-changes">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 class="text-base font-semibold" style="color: var(--ds-text);">
          {t('itsm.changeManagement')}
        </h2>
        {#if canManage}
          <Button
            variant="primary"
            size="small"
            onclick={() => openChange(null)}
            dataTestid="itsm-new-change"
          >
            {t('itsm.newChange')}
          </Button>
        {/if}
      </div>

      {#if changesLoading}
        <StateDisplay type="loading" message={t('common.loading')} />
      {:else if changesError}
        <StateDisplay
          type="error"
          message={changesError}
          onRetry={loadChanges}
          retryLabel={t('common.retry')}
        />
      {:else}
        <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
            <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.kpiAvailability')}</div>
            <div class="text-2xl font-semibold" data-testid="itsm-kpi-availability">
              {metrics?.availability_pct != null ? `${Number(metrics.availability_pct).toFixed(1)}%` : '—'}
            </div>
          </div>
          <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
            <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.kpiSuccessRate')}</div>
            <div class="text-2xl font-semibold" data-testid="itsm-kpi-success-rate">
              {metrics?.success_rate_pct != null ? `${Number(metrics.success_rate_pct).toFixed(1)}%` : '—'}
            </div>
          </div>
          <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
            <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.kpiTotalChanges')}</div>
            <div class="text-2xl font-semibold" data-testid="itsm-kpi-total-changes">
              {metrics?.total_changes ?? 0}
            </div>
          </div>
          <div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-3">
            <div class="text-xs text-[var(--ds-text-subtle,#6b778c)]">{t('itsm.kpiScheduled')}</div>
            <div class="text-2xl font-semibold" data-testid="itsm-kpi-scheduled">
              {metrics?.scheduled_changes ?? 0}
            </div>
          </div>
        </div>

        <div class="mt-4 grid gap-4 lg:grid-cols-3">
          <div class="lg:col-span-2">
            <ChangeCalendar {canManage} onChanged={loadChanges} />
          </div>

          <section
            class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4"
            data-testid="itsm-upcoming-changes"
          >
            <h3 class="mb-3 text-sm font-semibold">{t('itsm.upcomingChanges')}</h3>
            {#if upcoming.length === 0}
              <p class="text-sm" style="color: var(--ds-text-subtle);">{t('itsm.noUpcomingChanges')}</p>
            {:else}
              <ul class="space-y-2" data-testid="itsm-upcoming-list">
                {#each upcoming as change (change.id)}
                  <li>
                    <button
                      type="button"
                      class="block w-full rounded-md border border-transparent p-2 text-left hover:border-[var(--ds-border,#e5e7eb)]"
                      onclick={() => openChange(change)}
                      data-testid={`itsm-upcoming-row-${change.id}`}
                    >
                      <span class="flex items-center gap-2">
                        <span class="font-mono text-xs" style="color: var(--ds-text-subtle);">
                          {change.reference}
                        </span>
                        <span class="truncate text-sm font-medium" style="color: var(--ds-text);">
                          {change.title}
                        </span>
                        <ColorDot
                          color={RISK_DOT_COLORS[change.risk] ?? RISK_DOT_COLORS.low}
                          size="xs"
                          class="ml-auto"
                        />
                      </span>
                      <span class="mt-0.5 block text-xs" style="color: var(--ds-text-subtle);">
                        {t(`itsm.changeType.${change.change_type}`)} · {fmtWindow(
                          change.window_start,
                          change.window_end
                        )}
                      </span>
                    </button>
                  </li>
                {/each}
              </ul>
            {/if}
          </section>
        </div>

        {#if canManage}
          <div class="mt-4 rounded-md border border-[var(--ds-border,#e5e7eb)] p-4">
            <button
              type="button"
              class="flex w-full items-center justify-between text-left"
              aria-expanded={windowsOpen}
              onclick={() => (windowsOpen = !windowsOpen)}
              data-testid="itsm-changes-windows-toggle"
            >
              <span class="text-sm font-semibold" style="color: var(--ds-text);">
                {t('itsm.protectedWindows')}
              </span>
              <IconChevronDown
                size="16"
                class="transition-transform"
                style="color: var(--ds-text-subtle);{windowsOpen ? ' transform: rotate(180deg);' : ''}"
              />
            </button>
            {#if windowsOpen}
              <div class="mt-3">
                <ChangeWindowsManager onChanged={loadChanges} />
              </div>
            {/if}
          </div>
        {/if}

        <p class="mt-4 text-xs" style="color: var(--ds-text-subtle);">
          {t('itsm.changeWorkflowHint')}
          <button
            type="button"
            class="underline"
            style="color: var(--ds-text-subtle);"
            onclick={() => navigate('/admin/workflows')}
            data-testid="itsm-change-workflow-link"
          >
            {t('itsm.changeWorkflowLink')}
          </button>
        </p>
      {/if}
    </section>

    <ChangeFormModal bind:isOpen={formOpen} change={formChange} {canManage} onsuccess={handleFormSuccess} />
  {/if}
</div>
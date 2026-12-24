<script>
  import { itsm as itsmApi } from '../../api/itsm.js';
  import Badge from '../../components/Badge.svelte';
  import Button from '../../components/Button.svelte';
  import StateDisplay from '../../components/StateDisplay.svelte';
  import { i18n, t } from '../../stores/i18n.svelte.js';
  import ChangeFormModal from './ChangeFormModal.svelte';

  let {
    /** Workflow actions inside the change form require manage rights. */
    canManage = false,
    /** Fired after any change mutation so parents can refresh aggregates. */
    onChanged = null,
  } = $props();

  const RISK_COLORS = { high: '#ef4444', medium: '#f59e0b', low: '#22c55e' };
  const WINDOW_DOT_COLORS = { business_event: '#0ea5e9', vendor_maintenance: '#8b5cf6' };
  const INCIDENT_COLOR = '#f97316';
  const BAND_KINDS = new Set(['blackout', 'freeze', 'outage']);

  let monthStart = $state(startOfMonth(new Date()));
  let loading = $state(true);
  let error = $state('');
  /** @type {{changes?: Array<Record<string, any>>, windows?: Array<Record<string, any>>, incidents?: Array<Record<string, any>>}} */
  let data = $state({});
  /** @type {Date | null} */
  let selectedDay = $state(null);
  /** @type {Record<string, any> | null} */
  let formChange = $state(null);
  let formOpen = $state(false);

  function startOfMonth(date) {
    return new Date(date.getFullYear(), date.getMonth(), 1);
  }

  function ymd(date) {
    const pad = (n) => String(n).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  }

  /** rgba() tint of a hex color for low-opacity chips/bands. */
  function tint(hex, alpha) {
    const n = parseInt(hex.slice(1), 16);
    return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
  }

  const range = $derived({
    from: ymd(monthStart),
    to: ymd(new Date(monthStart.getFullYear(), monthStart.getMonth() + 1, 0)),
  });

  const monthLabel = $derived(
    new Intl.DateTimeFormat(i18n.locale, { month: 'long', year: 'numeric' }).format(monthStart)
  );

  // Monday-first weekday headers derived from a known Monday (2024-01-01).
  const weekdayLabels = $derived(
    Array.from({ length: 7 }, (_, i) =>
      new Intl.DateTimeFormat(i18n.locale, { weekday: 'short' }).format(
        new Date(2024, 0, 1 + i)
      )
    )
  );

  const weekRows = $derived(buildWeekRows(monthStart));

  function buildWeekRows(first) {
    const year = first.getFullYear();
    const month = first.getMonth();
    const daysInMonth = new Date(year, month + 1, 0).getDate();
    const lead = (first.getDay() + 6) % 7; // Monday-first offset.
    const total = Math.ceil((lead + daysInMonth) / 7) * 7;
    /** @type {Array<Array<{key: string, date: Date, inMonth: boolean}>>} */
    const rows = [];
    for (let week = 0; week < total / 7; week++) {
      /** @type {Array<{key: string, date: Date, inMonth: boolean}>} */
      const cells = [];
      for (let i = 0; i < 7; i++) {
        const date = new Date(year, month, week * 7 + i - lead + 1);
        cells.push({ key: ymd(date), date, inMonth: date.getMonth() === month });
      }
      rows.push(cells);
    }
    return rows;
  }

  async function load() {
    loading = true;
    error = '';
    try {
      data = (await itsmApi.changeCalendar(range.from, range.to)) ?? {};
    } catch (e) {
      error = e?.message || 'error';
      data = {};
    } finally {
      loading = false;
    }
  }

  // Reload whenever the displayed month changes (including on mount): load()
  // reads the `range` derived synchronously, so the effect re-tracks on every
  // month navigation.
  $effect(() => {
    load();
  });

  function shiftMonth(delta) {
    selectedDay = null;
    monthStart = new Date(monthStart.getFullYear(), monthStart.getMonth() + delta, 1);
  }

  function goToday() {
    selectedDay = null;
    monthStart = startOfMonth(new Date());
  }

  function overlaps(startISO, endISO, dayStart, dayEnd) {
    const start = startISO ? new Date(startISO).getTime() : Number.NEGATIVE_INFINITY;
    const end = endISO ? new Date(endISO).getTime() : Number.POSITIVE_INFINITY;
    return start <= dayEnd.getTime() && end >= dayStart.getTime();
  }

  /**
   * Best-effort calendar day of an incident. The contract payload carries no
   * timestamps, so fall back to known date fields when the server provides
   * them; incidents without any date are not placed on a day.
   */
  function incidentTime(incident) {
    for (const key of ['occurs_at', 'starts_at', 'created_at', 'updated_at']) {
      if (incident[key]) {
        const date = new Date(incident[key]);
        if (!Number.isNaN(date.getTime())) return date;
      }
    }
    return null;
  }

  function dayEntries(day) {
    const dayStart = new Date(day.getFullYear(), day.getMonth(), day.getDate());
    const dayEnd = new Date(day.getFullYear(), day.getMonth(), day.getDate(), 23, 59, 59, 999);
    const changes = (data.changes ?? []).filter((change) =>
      overlaps(change.window_start, change.window_end, dayStart, dayEnd)
    );
    const windows = (data.windows ?? []).filter((window) =>
      overlaps(window.starts_at, window.ends_at, dayStart, dayEnd)
    );
    const incidents = (data.incidents ?? []).filter((incident) => {
      const time = incidentTime(incident);
      return time != null && ymd(time) === ymd(day);
    });
    const banded = windows.some((window) => BAND_KINDS.has(window.kind));
    const maintenance = windows.some((window) => window.kind === 'maintenance');
    return { changes, windows, incidents, banded, maintenance };
  }

  function fmtTime(value) {
    if (!value) return '';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return '';
    return new Intl.DateTimeFormat(i18n.locale, { hour: '2-digit', minute: '2-digit' }).format(date);
  }

  function fmtRange(startISO, endISO) {
    const start = fmtTime(startISO);
    const end = fmtTime(endISO);
    if (start && end) return `${start} – ${end}`;
    return start || end;
  }

  function riskColor(risk) {
    return RISK_COLORS[risk] ?? RISK_COLORS.low;
  }

  function windowKindLabel(kind) {
    const key = kind === 'business_event' ? 'businessEvent' : kind === 'vendor_maintenance' ? 'vendorMaintenance' : kind;
    return t(`itsm.windowKind.${key}`);
  }

  // Recurrence expansion keeps the base window id on every occurrence row, so
  // the each-keys must include the occurrence start to stay unique.
  function windowKey(window) {
    return `${window.id}@${window.starts_at}`;
  }

  function openChange(change) {
    formChange = change;
    formOpen = true;
  }

  function handleFormSuccess() {
    load();
    onChanged?.();
  }

  const todayKey = $derived(ymd(new Date()));
  const selectedKey = $derived(selectedDay ? ymd(selectedDay) : null);
  const selectedEntries = $derived(selectedDay ? dayEntries(selectedDay) : null);
</script>

<div class="rounded-md border border-[var(--ds-border,#e5e7eb)] p-4" data-testid="itsm-change-calendar">
  <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
    <h3 class="text-sm font-semibold" style="color: var(--ds-text);">{monthLabel}</h3>
    <div class="flex items-center gap-1">
      <Button variant="ghost" size="small" onclick={() => shiftMonth(-1)} dataTestid="itsm-change-calendar-prev">
        ‹
      </Button>
      <Button variant="default" size="small" onclick={goToday} dataTestid="itsm-change-calendar-today">
        {t('common.today')}
      </Button>
      <Button variant="ghost" size="small" onclick={() => shiftMonth(1)} dataTestid="itsm-change-calendar-next">
        ›
      </Button>
    </div>
  </div>

  {#if loading}
    <StateDisplay type="loading" message={t('common.loading')} />
  {:else if error}
    <StateDisplay type="error" message={error} onRetry={load} retryLabel={t('common.retry')} />
  {:else}
    <div class="grid gap-4 lg:grid-cols-[1fr_260px]">
      <div>
        <div class="grid grid-cols-7 gap-px text-center text-xs" style="color: var(--ds-text-subtle);">
          {#each weekdayLabels as label (label)}
            <div class="pb-1">{label}</div>
          {/each}
        </div>
        <div class="grid grid-cols-7 gap-px" style="background-color: var(--ds-border,#e5e7eb);">
          {#each weekRows as row (row[0].key)}
            {#each row as cell (cell.key)}
              {@const entries = dayEntries(cell.date)}
              {@const isToday = cell.key === todayKey}
              <button
                type="button"
                class="relative flex min-h-20 flex-col gap-0.5 p-1 text-left align-top"
                class:opacity-40={!cell.inMonth}
                style="background-color: {entries.banded
                  ? tint('#ef4444', 0.1)
                  : selectedKey === cell.key
                    ? 'var(--ds-background-neutral-hovered,#f3f4f6)'
                    : 'var(--ds-surface-raised, #ffffff)'};{entries.maintenance
                  ? ' border-top: 2px dashed #f59e0b;'
                  : ''}{isToday ? ' box-shadow: inset 0 0 0 1px var(--ds-accent-blue,#3b82f6);' : ''}"
                onclick={() => (selectedDay = cell.date)}
                data-testid={`itsm-change-calendar-day-${cell.key}`}
              >
                <span class="text-xs" style="color: var(--ds-text-subtle);">
                  {cell.date.getDate()}
                </span>
                {#each entries.changes.slice(0, 3) as change (change.id)}
                  <span
                    role="button"
                    tabindex="0"
                    class="block truncate rounded px-1 text-[10px] leading-4"
                    style="background-color: {tint(riskColor(change.risk), 0.18)}; color: var(--ds-text);{change.change_type === 'emergency'
                      ? ` border: 2px solid ${riskColor(change.risk)}; font-weight: 600;`
                      : ''}"
                    onclick={(e) => {
                      e.stopPropagation();
                      openChange(change);
                    }}
                    onkeydown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        openChange(change);
                      }
                    }}
                    data-testid={`itsm-change-calendar-chip-${change.id}`}
                  >
                    {change.reference} {change.title}
                  </span>
                {/each}
                {#if entries.changes.length > 3}
                  <span class="text-[10px]" style="color: var(--ds-text-subtle);">
                    +{entries.changes.length - 3}
                  </span>
                {/if}
                <span class="mt-auto flex flex-wrap items-center gap-0.5">
                  {#each entries.windows as window (windowKey(window))}
                    {#if WINDOW_DOT_COLORS[window.kind]}
                      <span
                        class="inline-block h-1.5 w-1.5 rounded-full"
                        style="background-color: {WINDOW_DOT_COLORS[window.kind]};"
                        title={window.name}
                      ></span>
                    {/if}
                  {/each}
                  {#each entries.incidents as incident (incident.id)}
                    <span
                      class="inline-block h-1.5 w-1.5 rounded-full"
                      style="background-color: {INCIDENT_COLOR};"
                      title={incident.reference}
                    ></span>
                  {/each}
                </span>
              </button>
            {/each}
          {/each}
        </div>
      </div>

      <div
        class="rounded-md border p-3"
        style="border-color: var(--ds-border,#e5e7eb); background-color: var(--ds-surface-raised, #ffffff);"
        data-testid="itsm-change-calendar-day-panel"
      >
        {#if selectedDay && selectedEntries}
          <h4 class="mb-2 text-xs font-semibold" style="color: var(--ds-text-subtle);">
            {new Intl.DateTimeFormat(i18n.locale, {
              weekday: 'short',
              month: 'short',
              day: 'numeric',
            }).format(selectedDay)}
          </h4>
          {#if selectedEntries.changes.length === 0 && selectedEntries.windows.length === 0 && selectedEntries.incidents.length === 0}
            <p class="text-sm" style="color: var(--ds-text-subtle);">{t('itsm.dayNothingScheduled')}</p>
          {/if}
          {#if selectedEntries.changes.length > 0}
            <ul class="space-y-2" data-testid="itsm-change-calendar-day-changes">
              {#each selectedEntries.changes as change (change.id)}
                <li>
                  <button
                    type="button"
                    class="block w-full text-left"
                    onclick={() => openChange(change)}
                    data-testid={`itsm-change-calendar-entry-${change.id}`}
                  >
                    <span class="block text-sm font-medium" style="color: var(--ds-text);">
                      <span class="font-mono text-xs" style="color: var(--ds-text-subtle);">
                        {change.reference}
                      </span>
                      {change.title}
                    </span>
                    <span class="block text-xs" style="color: var(--ds-text-subtle);">
                      {fmtRange(change.window_start, change.window_end)} · {change.status_name}
                    </span>
                  </button>
                </li>
              {/each}
            </ul>
          {/if}
          {#if selectedEntries.windows.length > 0}
            <ul class="mt-2 space-y-2" data-testid="itsm-change-calendar-day-windows">
              {#each selectedEntries.windows as window (windowKey(window))}
                <li class="text-xs" style="color: var(--ds-text-subtle);">
                  <Badge
                    variant={BAND_KINDS.has(window.kind) ? 'danger' : window.kind === 'maintenance' ? 'warning' : 'info'}
                    size="xs"
                  >
                    {windowKindLabel(window.kind)}
                  </Badge>
                  <span class="ml-1" style="color: var(--ds-text);">{window.name}</span>
                  {#if fmtRange(window.starts_at, window.ends_at)}
                    <span class="block">{fmtRange(window.starts_at, window.ends_at)}</span>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
          {#if selectedEntries.incidents.length > 0}
            <div class="mt-2">
              <h5 class="mb-1 text-xs font-semibold" style="color: var(--ds-text-subtle);">
                {t('itsm.incidentsLabel')}
              </h5>
              <ul class="space-y-2" data-testid="itsm-change-calendar-day-incidents">
                {#each selectedEntries.incidents as incident (incident.id)}
                  <li class="text-xs" style="color: var(--ds-text-subtle);">
                    <span class="font-mono">{incident.reference}</span>
                    <span class="ml-1" style="color: var(--ds-text);">{incident.title}</span>
                    <span class="block">
                      {t(`itsm.priority.${incident.priority}`)} · {incident.status}
                    </span>
                  </li>
                {/each}
              </ul>
            </div>
          {/if}
        {:else}
          <p class="text-sm" style="color: var(--ds-text-subtle);">{t('itsm.calendarPickDay')}</p>
        {/if}
      </div>
    </div>
  {/if}
</div>

<ChangeFormModal bind:isOpen={formOpen} change={formChange} {canManage} onsuccess={handleFormSuccess} />
import IconNetwork from '@tabler/icons-svelte-runes/icons/network';
import IconPackage from '@tabler/icons-svelte-runes/icons/package';
import IconTicket from '@tabler/icons-svelte-runes/icons/ticket';
import IconUserPlus from '@tabler/icons-svelte-runes/icons/user-plus';
import { t } from '../../stores/i18n.svelte.js';

/** Human-friendly ticket reference derived from the row id. */
export function formatTicketNumber(id) {
  return `ITSM-${String(id).padStart(5, '0')}`;
}

/** Ticket status values (mirror the server-side DDL CHECK constraint). */
export const STATUSES = ['open', 'in_progress', 'pending', 'resolved', 'closed', 'cancelled'];

/** Ticket priority values (mirror the server-side DDL CHECK constraint). */
export const PRIORITIES = ['low', 'medium', 'high', 'critical'];

/** Status metadata: i18n label key + badge variant per value. */
export const STATUS_META = {
  open: { labelKey: 'itsm.status.open', variant: 'info' },
  in_progress: { labelKey: 'itsm.status.inProgress', variant: 'info' },
  pending: { labelKey: 'itsm.status.pending', variant: 'warning' },
  resolved: { labelKey: 'itsm.status.resolved', variant: 'success' },
  closed: { labelKey: 'itsm.status.closed', variant: 'neutral' },
  cancelled: { labelKey: 'itsm.status.cancelled', variant: 'neutral' },
};

/** Priority metadata: i18n label key + badge variant per value. */
export const PRIORITY_META = {
  low: { labelKey: 'itsm.priority.low', variant: 'neutral' },
  medium: { labelKey: 'itsm.priority.medium', variant: 'info' },
  high: { labelKey: 'itsm.priority.high', variant: 'warning' },
  critical: { labelKey: 'itsm.priority.critical', variant: 'danger' },
};

/** Seeded ticket-type icon names mapped to tabler components. */
export const TYPE_ICON_MAP = {
  'user-plus': IconUserPlus,
  network: IconNetwork,
  package: IconPackage,
};

/** Resolve a ticket-type icon name to a component, falling back to IconTicket. */
export function typeIcon(name) {
  return TYPE_ICON_MAP[name] ?? IconTicket;
}

/** Localized status label; falls back to the raw value for unknown keys. */
export function statusLabel(value) {
  const meta = STATUS_META[value];
  return meta ? t(meta.labelKey) : value;
}

/** Localized priority label; falls back to the raw value for unknown keys. */
export function priorityLabel(value) {
  const meta = PRIORITY_META[value];
  return meta ? t(meta.labelKey) : value;
}

/** Triage state values (mirror the server-side itsm_tickets.triage_state). */
export const TRIAGE_STATE_META = {
  none: { labelKey: 'itsm.triageStateNone', variant: 'neutral' },
  pending: { labelKey: 'itsm.triageStatePending', variant: 'warning' },
  triaged: { labelKey: 'itsm.triageStateTriaged', variant: 'success' },
  failed: { labelKey: 'itsm.triageStateFailed', variant: 'danger' },
};

/** Localized triage-state label; falls back to the raw value for unknown keys. */
export function triageStateLabel(value) {
  const meta = TRIAGE_STATE_META[value];
  return meta ? t(meta.labelKey) : value;
}

/** Format an ISO timestamp for a datetime-local input (local time). */
export function toDatetimeLocal(value) {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return String(value).slice(0, 16);
  const pad = (n) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** Parse a datetime-local input value to an ISO timestamp, or null. */
export function fromDatetimeLocal(value) {
  if (!value) return null;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? null : date.toISOString();
}

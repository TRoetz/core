import { fetchAPI } from './core.js';
import { createCrudClient } from './createCrudClient.js';
import { buildQueryString } from './utils.js';

/**
 * ITSM (IT Service Management) API client.
 * Viewing the module, listing tickets, creating tickets and commenting are
 * gated on the global `itsm.view` permission server-side; triaging tickets
 * (update/delete) and ticket-type CRUD additionally require `itsm.manage`.
 * Groups gain access through role permissions assigned to them.
 */
export const itsm = {
  // Module dashboard aggregates.
  summary: () => fetchAPI('/itsm/summary'),

  // Ticket-type catalogue; the manage UI sees inactive types too.
  ticketTypes: createCrudClient('/itsm/ticket-types'),

  // Tickets: getAll(filters) builds ?status=…&ticket_type_id=…&q=…&mine=1 etc.;
  // mine=1 restricts the list to tickets the caller requested or created.
  tickets: createCrudClient('/itsm/tickets'),

  // Append a comment to a ticket thread.
  addComment: (ticketId, data) => post(`/itsm/tickets/${ticketId}/comments`, data),

  // Assignee picker source for the ticket form.
  userOptions: () => fetchAPI('/itsm/user-options'),

  // Assignee picker sources for the ticket form: groups with their members
  // and the optional backlog assignment targets (workspaces + item types).
  assignOptions: () => fetchAPI('/itsm/assign-options'),

  // CMDB CI picker source for the ticket form (keyword search over the
  // assets the caller may view).
  assetSearch: (q, ticketTypeId = 0) =>
    fetchAPI(
      '/itsm/asset-search?q=' +
        encodeURIComponent(q) +
        (ticketTypeId ? '&ticket_type_id=' + ticketTypeId : '')
    ),

  // CMDB scope pickers for ticket-type configuration (keyword search over
  // the asset types / categories of the sets the caller may view).
  assetTypeOptions: (q = '') => fetchAPI('/itsm/asset-type-options?q=' + encodeURIComponent(q)),
  assetCategoryOptions: (q = '') =>
    fetchAPI('/itsm/asset-category-options?q=' + encodeURIComponent(q)),

  // Public (unauthenticated) intake endpoints; rate-limited server-side.
  publicConfig: () => fetchAPI('/itsm/public/config'),
  publicCreateTicket: (data) => post('/itsm/public/tickets', data),
  publicAssetSearch: (q, ticketTypeId) =>
    fetchAPI(
      `/itsm/public/asset-search?q=${encodeURIComponent(q)}&ticket_type_id=${encodeURIComponent(ticketTypeId ?? 0)}`
    ),

  // Module configuration (changes require itsm.manage).
  getConfig: () => fetchAPI('/itsm/config'),
  saveConfig: (data) => put('/itsm/config', data),

  // Send a test message through every enabled notification channel.
  testNotifications: () => post('/itsm/notifications/test'),

  // Triage queue for public-source tickets + on-demand AI triage runs.
  triageQueue: (state = '') => fetchAPI(`/itsm/triage${buildQueryString({ state })}`),
  runTriage: (ticketId) => post(`/itsm/tickets/${ticketId}/triage`),

  // --- Change management -------------------------------------------------
  // Change requests move through the built-in `itsm-change-management`
  // workflow, which is editable in the admin workflow UI (never hardcoded).
  // Reads need `itsm.view`, writes need `itsm.manage` server-side.

  // Change requests: getAll({ from, to, type, status, q }) etc.
  changes: createCrudClient('/itsm/changes'),

  // Move a change along the workflow; the server validates transitions and
  // returns the updated change.
  changeTransition: (changeId, data) => post(`/itsm/changes/${changeId}/transition`, data),

  // Month change calendar: changes, protected-window occurrences expanded
  // server-side, and open high-priority incidents overlapping [from, to].
  changeCalendar: (from, to) => fetchAPI(`/itsm/change-calendar${buildQueryString({ from, to })}`),

  // Change KPIs (service availability, success rate) over trailing days.
  changeMetrics: (days = 30) => fetchAPI(`/itsm/change-metrics${buildQueryString({ days })}`),

  // Protected windows (maintenance / blackout / freeze / business events /
  // vendor maintenance / outage) with optional recurrence.
  changeWindows: createCrudClient('/itsm/change-windows'),
};

function post(path, data) {
  return fetchAPI(path, { method: 'POST', body: JSON.stringify(data ?? {}) });
}

function put(path, data) {
  return fetchAPI(path, { method: 'PUT', body: JSON.stringify(data ?? {}) });
}

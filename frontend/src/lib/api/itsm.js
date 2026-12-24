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

  // Tickets: getAll(filters) builds ?status=…&ticket_type_id=…&q=… etc.
  tickets: createCrudClient('/itsm/tickets'),

  // Append a comment to a ticket thread.
  addComment: (ticketId, data) => post(`/itsm/tickets/${ticketId}/comments`, data),

  // Assignee picker source for the ticket form.
  userOptions: () => fetchAPI('/itsm/user-options'),

  // CMDB CI picker source for the ticket form (keyword search over the
  // assets the caller may view).
  assetSearch: (q) => fetchAPI('/itsm/asset-search?q=' + encodeURIComponent(q)),

  // Public (unauthenticated) intake endpoints; rate-limited server-side.
  publicConfig: () => fetchAPI('/itsm/public/config'),
  publicCreateTicket: (data) => post('/itsm/public/tickets', data),

  // Module configuration (changes require itsm.manage).
  getConfig: () => fetchAPI('/itsm/config'),
  saveConfig: (data) => put('/itsm/config', data),

  // Triage queue for public-source tickets + on-demand AI triage runs.
  triageQueue: (state = '') => fetchAPI(`/itsm/triage${buildQueryString({ state })}`),
  runTriage: (ticketId) => post(`/itsm/tickets/${ticketId}/triage`),
};

function post(path, data) {
  return fetchAPI(path, { method: 'POST', body: JSON.stringify(data ?? {}) });
}

function put(path, data) {
  return fetchAPI(path, { method: 'PUT', body: JSON.stringify(data ?? {}) });
}

import { fetchAPI } from './core.js';
import { createCrudClient } from './createCrudClient.js';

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
};

function post(path, data) {
  return fetchAPI(path, { method: 'POST', body: JSON.stringify(data ?? {}) });
}

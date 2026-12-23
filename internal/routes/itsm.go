package routes

import (
	"net/http"

	"windshift/internal/models"
)

// RegisterITSMDoutes registers the ITSM (IT Service Management) ticket
// module. Two-tier gating follows the SMS pattern: reads, ticket creation
// ("Log a Ticket") and comments require the global itsm.view permission;
// ticket mutations and ticket-type CRUD additionally require itsm.manage.
// Both are granted per group through global permissions; the built-in "ITSM"
// group is seeded with both. The route table below is the contract for the
// handler methods implemented in handlers/itsm.go.
func RegisterITSMDoutes(deps *Deps) {
	api := deps.API
	auth := deps.AuthMiddleware.RequireAuth
	itsmView := deps.PermissionMiddleware.RequireGlobalPermission(models.PermissionITSMView)
	itsmManage := deps.PermissionMiddleware.RequireGlobalPermission(models.PermissionITSMManage)

	// Module dashboard.
	api.HandleH("GET /itsm/summary", auth(itsmView(http.HandlerFunc(deps.ITSM.GetSummary))))

	// Ticket-type catalogue (manage-only writes).
	api.HandleH("GET /itsm/ticket-types", auth(itsmView(http.HandlerFunc(deps.ITSM.ListTicketTypes))))
	api.HandleH("POST /itsm/ticket-types", auth(itsmManage(http.HandlerFunc(deps.ITSM.CreateTicketType))))
	api.HandleH("PUT /itsm/ticket-types/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.UpdateTicketType))))
	api.HandleH("DELETE /itsm/ticket-types/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.DeleteTicketType))))

	// Tickets: anyone with itsm.view can log one; only managers triage,
	// reassign, or delete.
	api.HandleH("GET /itsm/tickets", auth(itsmView(http.HandlerFunc(deps.ITSM.ListTickets))))
	api.HandleH("POST /itsm/tickets", auth(itsmView(http.HandlerFunc(deps.ITSM.CreateTicket))))
	api.HandleH("GET /itsm/tickets/{id}", auth(itsmView(http.HandlerFunc(deps.ITSM.GetTicket))))
	api.HandleH("PUT /itsm/tickets/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.UpdateTicket))))
	api.HandleH("DELETE /itsm/tickets/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.DeleteTicket))))

	// Comment thread (posting needs only itsm.view).
	api.HandleH("POST /itsm/tickets/{id}/comments", auth(itsmView(http.HandlerFunc(deps.ITSM.AddTicketComment))))

	// Assignee picker source (itsm.view holders must not need users:read).
	api.HandleH("GET /itsm/user-options", auth(itsmView(http.HandlerFunc(deps.ITSM.ListUserOptions))))
}

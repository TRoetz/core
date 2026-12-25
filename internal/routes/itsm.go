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

	// Assignee-group + backlog-task pickers for the ticket form (itsm.view;
	// the workspace list is filtered per-caller by workspace visibility).
	api.HandleH("GET /itsm/assign-options", auth(itsmView(http.HandlerFunc(deps.ITSM.GetAssignOptions))))

	// CMDB CI picker source for the ticket form (itsm.view; the result set is
	// filtered per-caller by asset-set visibility).
	api.HandleH("GET /itsm/asset-search", auth(itsmView(http.HandlerFunc(deps.ITSM.SearchAssets))))

	// CMDB scope pickers for the ticket-type configuration (itsm.view;
	// results are filtered per-caller by asset-set visibility).
	api.HandleH("GET /itsm/asset-type-options", auth(itsmView(http.HandlerFunc(deps.ITSM.AssetTypeOptions))))
	api.HandleH("GET /itsm/asset-category-options", auth(itsmView(http.HandlerFunc(deps.ITSM.AssetCategoryOptions))))

	// Public intake webform (phase 2): unauthenticated and rate-limited like
	// the portal/SMS public forms; tickets land in the AI triage queue.
	api.HandleH("GET /itsm/public/config", deps.PortalSubmitLimiter.Limit(http.HandlerFunc(deps.ITSM.PublicConfig)))
	api.HandleH("POST /itsm/public/tickets", deps.PortalSubmitLimiter.Limit(http.HandlerFunc(deps.ITSM.PublicCreateTicket)))
	api.HandleH("GET /itsm/public/asset-search", deps.PortalSubmitLimiter.Limit(http.HandlerFunc(deps.ITSM.PublicSearchAssets)))

	// Module configuration (public-page toggle, AI triage, StepFlow webhook).
	// Reads need itsm.view; writes need itsm.manage and are audited.
	api.HandleH("GET /itsm/config", auth(itsmView(http.HandlerFunc(deps.ITSM.GetConfig))))
	api.HandleH("PUT /itsm/config", auth(itsmManage(http.HandlerFunc(deps.ITSM.UpdateConfig))))
	// Notification channel test send (itsm.manage): exercises every enabled
	// channel and reports the per-channel outcome.
	api.HandleH("POST /itsm/notifications/test", auth(itsmManage(http.HandlerFunc(deps.ITSM.TestNotifications))))

	// AI triage queue + synchronous triage run (manage-only, audited).
	api.HandleH("GET /itsm/triage", auth(itsmManage(http.HandlerFunc(deps.ITSM.TriageQueue))))
	api.HandleH("POST /itsm/tickets/{id}/triage", auth(itsmManage(http.HandlerFunc(deps.ITSM.RunTriage))))

	// Change management (phase 4): change requests ride the shared workflow
	// engine (built-in itsm-change-management workflow, editable via
	// /admin/workflows); reads need itsm.view, mutations need itsm.manage.
	api.HandleH("GET /itsm/changes", auth(itsmView(http.HandlerFunc(deps.ITSM.ListChanges))))
	api.HandleH("POST /itsm/changes", auth(itsmManage(http.HandlerFunc(deps.ITSM.CreateChange))))
	api.HandleH("GET /itsm/changes/{id}", auth(itsmView(http.HandlerFunc(deps.ITSM.GetChange))))
	api.HandleH("PUT /itsm/changes/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.UpdateChange))))
	api.HandleH("DELETE /itsm/changes/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.DeleteChange))))
	api.HandleH("POST /itsm/changes/{id}/transition", auth(itsmManage(http.HandlerFunc(deps.ITSM.TransitionChange))))

	// Change calendar + KPIs.
	api.HandleH("GET /itsm/change-calendar", auth(itsmView(http.HandlerFunc(deps.ITSM.ChangeCalendar))))
	api.HandleH("GET /itsm/change-metrics", auth(itsmView(http.HandlerFunc(deps.ITSM.ChangeMetrics))))

	// Protected change windows.
	api.HandleH("GET /itsm/change-windows", auth(itsmView(http.HandlerFunc(deps.ITSM.ListChangeWindows))))
	api.HandleH("POST /itsm/change-windows", auth(itsmManage(http.HandlerFunc(deps.ITSM.CreateChangeWindow))))
	api.HandleH("PUT /itsm/change-windows/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.UpdateChangeWindow))))
	api.HandleH("DELETE /itsm/change-windows/{id}", auth(itsmManage(http.HandlerFunc(deps.ITSM.DeleteChangeWindow))))
}

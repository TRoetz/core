package models

import "time"

// ITSM (IT Service Management) ticket domain models. The module is gated by
// the global permissions PermissionITSMView (read, log tickets, comment) and
// PermissionITSMManage (update/delete tickets, ticket-type CRUD). Tickets are
// standalone helpdesk records: they are not work items and never appear in
// boards/JQL/queues.

// Ticket workflow statuses. "open" is server-set at creation; the rest are
// triage transitions an itsm.manage holder applies.
const (
	ITSMTicketStatusOpen       = "open"
	ITSMTicketStatusInProgress = "in_progress"
	ITSMTicketStatusPending    = "pending"
	ITSMTicketStatusResolved   = "resolved"
	ITSMTicketStatusClosed     = "closed"
	ITSMTicketStatusCancelled  = "cancelled"
)

// Ticket priorities (create defaults to medium).
const (
	ITMSPriorityLow      = "low"
	ITMSPriorityMedium   = "medium"
	ITMSPriorityHigh     = "high"
	ITMSPriorityCritical = "critical"
)

// ITSMTicketType is one catalogue entry tickets are filed under. Inactive
// types stay visible to managers (they keep their existing tickets) but
// reject new tickets.
type ITSMTicketType struct {
	ID              int            `json:"id"`
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	Icon            string         `json:"icon"`
	Color           string         `json:"color"`
	IsActive        bool           `json:"is_active"`
	DisplayOrder    int            `json:"display_order"`
	TicketCount     int            `json:"ticket_count" db:"-"`     // joined COUNT, for the manage table
	AssetTypes      []ITSMAssetRef `json:"asset_types" db:"-"`      // CMDB scope: attached asset types
	AssetCategories []ITSMAssetRef `json:"asset_categories" db:"-"` // CMDB scope: attached asset categories
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// ITSMAssetRef is a CMDB asset type / category reference attached to a ticket
// type to scope its CI picker. Populated by the handlers, never scanned.
type ITSMAssetRef struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	SetName string `json:"set_name,omitempty"`
}

// ITSMTicket is one helpdesk ticket. Joined display fields (type name,
// assignee/creator names, comment thread) are populated by the handlers and
// never scanned directly. CreatedBy is NULL for tickets filed through the
// public intake page (source "public"); the triage fields track the AI
// triage lifecycle (pending → triaged | failed).
type ITSMTicket struct {
	ID                   int                 `json:"id"`
	Title                string              `json:"title"`
	Description          string              `json:"description"`
	TicketTypeID         int                 `json:"ticket_type_id"`
	TicketTypeName       string              `json:"ticket_type_name" db:"-"`
	Status               string              `json:"status"`
	Priority             string              `json:"priority"`
	RequesterName        string              `json:"requester_name"`
	RequesterEmail       string              `json:"requester_email"`
	AssigneeID           *int                `json:"assignee_id,omitempty"`
	AssigneeName         string              `json:"assignee_name,omitempty" db:"-"`
	AssetID              *int                `json:"asset_id,omitempty"`
	AssetTitle           string              `json:"asset_title,omitempty" db:"-"`
	AssetTag             string              `json:"asset_tag,omitempty" db:"-"`
	AssigneeGroupID      *int                `json:"assignee_group_id,omitempty"`
	AssigneeGroupName    string              `json:"assignee_group_name,omitempty" db:"-"`
	BacklogWorkspaceID   *int                `json:"backlog_workspace_id,omitempty"`
	BacklogWorkspaceName string              `json:"backlog_workspace_name,omitempty" db:"-"`
	BacklogItemID        *int                `json:"backlog_item_id,omitempty"`
	BacklogItemReference string              `json:"backlog_item_reference,omitempty" db:"-"`
	CreatedBy            *int                `json:"created_by"`
	CreatedByName        string              `json:"created_by_name" db:"-"`
	Source               string              `json:"source"`                 // internal | public
	TriageState          string              `json:"triage_state"`           // none | pending | triaged | failed
	TriageSummary        string              `json:"triage_summary"`         // AI summary of the last triage run
	TriageAt             *time.Time          `json:"triage_at,omitempty"`    // last successful triage timestamp
	TriageStepflowStatus string              `json:"triage_stepflow_status"` // "" | sent | failed (webhook delivery)
	TriageError          string              `json:"triage_error"`           // last triage/webhook failure detail
	Comments             []ITSMTicketComment `json:"comments,omitempty" db:"-"`
	CreatedAt            time.Time           `json:"created_at"`
	UpdatedAt            time.Time           `json:"updated_at"`
}

// ITSMAssetOption is one CMDB entry offered by the ticket-form CI picker.
type ITSMAssetOption struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	AssetTag   string `json:"asset_tag,omitempty"`
	SetName    string `json:"set_name,omitempty"`
	StatusName string `json:"status_name,omitempty"`
}

// ITSMTicketComment is one thread entry on a ticket (text only). AuthorID is
// NULL for system-authored entries (AI triage comments).
type ITSMTicketComment struct {
	ID         int       `json:"id"`
	TicketID   int       `json:"ticket_id"`
	AuthorID   *int      `json:"author_id"`
	AuthorName string    `json:"author_name" db:"-"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// ITSMCount is one aggregate row for the module summary.
type ITSMCount struct {
	Key   string `json:"key"`  // status / type name / priority
	Name  string `json:"name"` // display label (type name for ByType)
	Count int    `json:"count"`
}

// ITSMSummary is the module dashboard payload (landing page aggregates).
type ITSMSummary struct {
	TotalTickets   int         `json:"total_tickets"`
	UnassignedOpen int         `json:"unassigned_open"` // assignee NULL AND status IN (open, in_progress, pending)
	ByStatus       []ITSMCount `json:"by_status"`
	ByType         []ITSMCount `json:"by_type"` // all statuses, per type (zero-count types included)
	ByPriority     []ITSMCount `json:"by_priority"`
}

// ITSMUserOption is the minimal user reference for the assignee picker.
// Served from the ITSM module so itsm.view holders do not need users:read.
type ITSMUserOption struct {
	ID        int    `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
}

// ITSMGroupMemberOption is one active member of an assignee group.
type ITSMGroupMemberOption struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ITSMGroupOption is one group offered by the assignee-group picker, with
// its active members (GET /api/itsm/assign-options).
type ITSMGroupOption struct {
	ID      int                     `json:"id"`
	Name    string                  `json:"name"`
	Members []ITSMGroupMemberOption `json:"members"`
}

// ITSMBacklogWorkspaceOption is one workspace the caller may view, offered
// as a backlog-task target.
type ITSMBacklogWorkspaceOption struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

// ITSMItemTypeOption is one global item type offered for the filed backlog
// task.
type ITSMItemTypeOption struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ITSMBacklogOptions is the backlog-task half of the assign-options payload:
// the module toggle plus the workspace / item-type pickers.
type ITSMBacklogOptions struct {
	Enabled    bool                         `json:"enabled"`
	Workspaces []ITSMBacklogWorkspaceOption `json:"workspaces"`
	ItemTypes  []ITSMItemTypeOption         `json:"item_types"`
}

// ITSMAssignOptions is the GET /api/itsm/assign-options payload: the
// assignee-group picker and the (gated) backlog-task pickers.
type ITSMAssignOptions struct {
	Groups  []ITSMGroupOption  `json:"groups"`
	Backlog ITSMBacklogOptions `json:"backlog"`
}

// ITSMConfig is the module configuration surface served by
// GET/PUT /api/itsm/config. The StepFlow webhook token is never serialized:
// only StepflowTokenSet reports whether one is stored.
type ITSMConfig struct {
	PublicEnabled    bool   `json:"public_enabled"`
	AITriageEnabled  bool   `json:"ai_triage_enabled"`
	AITriagePrompt   string `json:"ai_triage_prompt"`
	StepflowURL      string `json:"stepflow_url"`
	StepflowTokenSet bool   `json:"stepflow_token_set"`
	// BacklogAssignmentEnabled gates the optional backlog-task assignment:
	// when false the ticket form cannot file backlog tasks (system_settings
	// key itsm.backlog_assignment_enabled, default false).
	BacklogAssignmentEnabled bool `json:"backlog_assignment_enabled"`
	// Notification channels (phase 6). Each channel is independently
	// toggleable; the Teams/Slack webhook URLs are secrets: never serialized,
	// only the *_set presence flags are served.
	NotifyEmailEnabled    bool   `json:"notify_email_enabled"`
	NotifyTeamsEnabled    bool   `json:"notify_teams_enabled"`
	NotifyTeamsWebhook    string `json:"-"`
	NotifyTeamsWebhookSet bool   `json:"notify_teams_webhook_set"`
	NotifySlackEnabled    bool   `json:"notify_slack_enabled"`
	NotifySlackWebhook    string `json:"-"`
	NotifySlackWebhookSet bool   `json:"notify_slack_webhook_set"`
}

// ITSMConfigUpdate is the partial PUT body for /api/itsm/config. Nil fields
// leave the stored setting unchanged. StepflowToken follows the secret-write
// convention: an empty (or absent) token keeps the stored one; only a
// non-empty token overwrites it, and StepflowTokenClear wipes it.
type ITSMConfigUpdate struct {
	PublicEnabled            *bool   `json:"public_enabled"`
	AITriageEnabled          *bool   `json:"ai_triage_enabled"`
	AITriagePrompt           *string `json:"ai_triage_prompt"`
	StepflowURL              *string `json:"stepflow_url"`
	StepflowToken            *string `json:"stepflow_token"`
	StepflowTokenClear       bool    `json:"stepflow_token_clear"`
	BacklogAssignmentEnabled *bool   `json:"backlog_assignment_enabled"`
	// Notification channel fields. Webhook URLs follow the secret-write
	// convention: empty keeps the stored URL, non-empty overwrites, and the
	// *_clear flags wipe it.
	NotifyEmailEnabled    *bool   `json:"notify_email_enabled"`
	NotifyTeamsEnabled    *bool   `json:"notify_teams_enabled"`
	NotifyTeamsWebhook    *string `json:"notify_teams_webhook"`
	NotifyTeamsWebhookClr bool    `json:"notify_teams_webhook_clear"`
	NotifySlackEnabled    *bool   `json:"notify_slack_enabled"`
	NotifySlackWebhook    *string `json:"notify_slack_webhook"`
	NotifySlackWebhookClr bool    `json:"notify_slack_webhook_clear"`
}

// ITSMPublicTicketType is the ticket-type entry exposed on the unauthenticated
// public intake page (active types only).
type ITSMPublicTicketType struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	// AssetScope names the CMDB asset types / categories attached to this
	// type, so the public form can hint which items are in scope. Empty when
	// the type is unscoped.
	AssetScope []string `json:"asset_scope,omitempty"`
}

// ITSMPublicConfig is the GET /api/itsm/public/config payload. When the public
// page is disabled only Enabled=false is served (no type list).
type ITSMPublicConfig struct {
	Enabled bool                   `json:"enabled"`
	Types   []ITSMPublicTicketType `json:"types,omitempty"`
}

// ITSMTriageQueueItem is one row of the AI triage queue (GET /api/itsm/triage):
// a public-source ticket with its triage outcome and display joins.
type ITSMTriageQueueItem struct {
	ID                   int       `json:"id"`
	Reference            string    `json:"reference"`
	Title                string    `json:"title"`
	TypeName             string    `json:"type_name"`
	Source               string    `json:"source"`
	TriageState          string    `json:"triage_state"`
	TriageSummary        string    `json:"triage_summary"`
	TriageStepflowStatus string    `json:"triage_stepflow_status"`
	TriageError          string    `json:"triage_error"`
	AssigneeName         string    `json:"assignee_name"`
	CreatedAt            time.Time `json:"created_at"`
}

// ITSMDecision is the structured verdict the triage LLM must return.
// TypeName must match an active ticket-type name; Priority one of the schema
// enum values; AssigneeUsername an active non-agent username (optional).
type ITSMDecision struct {
	TypeName         string `json:"type_name"`
	Priority         string `json:"priority"`
	AssigneeUsername string `json:"assignee_username,omitempty"`
	Summary          string `json:"summary"`
}

// ---------------------------------------------------------------------------
// Change management (phase 4)
// ---------------------------------------------------------------------------

// Change request typology (create requires one of each enum).
const (
	ITSMChangeTypeStandard  = "standard"
	ITSMChangeTypeNormal    = "normal"
	ITSMChangeTypeEmergency = "emergency"

	ITSMChangeRiskLow    = "low"
	ITSMChangeRiskMedium = "medium"
	ITSMChangeRiskHigh   = "high"

	ITSMChangeImpactNone          = "none"
	ITSMChangeImpactDegraded      = "degraded"
	ITSMChangeImpactPartialOutage = "partial_outage"
	ITSMChangeImpactFullOutage    = "full_outage"
)

// Outcome recorded when a change reaches "completed" (from implementing =
// success, from rolled_back = failed).
const (
	ITSMChangeOutcomeSuccess = "success"
	ITSMChangeOutcomeFailed  = "failed"
)

// Protected change window kinds.
const (
	ITSMChangeWindowKindMaintenance       = "maintenance"
	ITSMChangeWindowKindBlackout          = "blackout"
	ITSMChangeWindowKindFreeze            = "freeze"
	ITSMChangeWindowKindBusinessEvent     = "business_event"
	ITSMChangeWindowKindVendorMaintenance = "vendor_maintenance"
	ITSMChangeWindowKindOutage            = "outage"
)

// Built-in ITSM change workflow identifiers. The workflow itself lives in the
// shared workflow tables (seeded by the database layer, editable through
// /admin/workflows); these keys are the stable handles the change handlers
// use to resolve the initial status and apply the outcome rule.
const (
	ITSMChangeWorkflowBuiltinKey = "itsm-change-management"
	ITSMChangeStatusIdentified   = "itsm-chg-identified"
	ITSMChangeStatusTriaged      = "itsm-chg-triaged"
	ITSMChangeStatusCABReview    = "itsm-chg-cab_review"
	ITSMChangeStatusApproval     = "itsm-chg-approval"
	ITSMChangeStatusRejected     = "itsm-chg-rejected"
	ITSMChangeStatusScheduled    = "itsm-chg-scheduled"
	ITSMChangeStatusBuildTest    = "itsm-chg-build_test"
	ITSMChangeStatusImplementing = "itsm-chg-implementing"
	ITSMChangeStatusRolledBack   = "itsm-chg-rolled_back"
	ITSMChangeStatusCompleted    = "itsm-chg-completed"
	ITSMChangeStatusReviewed     = "itsm-chg-reviewed"
)

// ITSMChange is one change request. The approval lifecycle rides the shared
// workflow engine (WorkflowID/StatusID point at the seeded — and editable —
// itsm-change-management workflow). Joined display fields (owner name, status
// name, status category name, CI links, allowed transitions) are populated by
// the handlers and never scanned directly.
type ITSMChange struct {
	ID                 int                       `json:"id"`
	Reference          string                    `json:"reference"`
	Title              string                    `json:"title"`
	Description        string                    `json:"description"`
	ChangeType         string                    `json:"change_type"`
	Risk               string                    `json:"risk"`
	Impact             string                    `json:"impact"`
	OwnerID            *int                      `json:"owner_id"`
	OwnerName          string                    `json:"owner_name"`
	Team               string                    `json:"team"`
	Approver           string                    `json:"approver"`
	WindowStart        time.Time                 `json:"window_start"`
	WindowEnd          time.Time                 `json:"window_end"`
	LeadMinutes        int                       `json:"lead_minutes"`
	BufferMinutes      int                       `json:"buffer_minutes"`
	ReleaseName        string                    `json:"release_name"`
	TicketID           *int                      `json:"ticket_id"`
	TicketReference    string                    `json:"ticket_reference"`
	StatusID           int                       `json:"status_id"`
	StatusName         string                    `json:"status_name"`
	StatusCategoryName string                    `json:"status_category_name"`
	WorkflowID         int                       `json:"-"`       // server-managed; resolved from the seeded workflow at create
	Outcome            *string                   `json:"outcome"` // success | failed; set when the change reaches "completed"
	Assets             []ITSMChangeAssetRef      `json:"assets" db:"-"`
	AllowedTransitions []ITSMChangeTransitionRef `json:"allowed_transitions" db:"-"`
	CreatedAt          time.Time                 `json:"created_at"`
	UpdatedAt          time.Time                 `json:"updated_at"`
}

// ITSMChangeAssetRef is one configuration item linked to a change.
type ITSMChangeAssetRef struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	AssetTag string `json:"asset_tag,omitempty"`
}

// ITSMChangeTransitionRef is one workflow edge leaving the change's current
// status, as offered by the change's own workflow.
type ITSMChangeTransitionRef struct {
	ToStatusID   int    `json:"to_status_id"`
	ToStatusName string `json:"to_status_name"`
}

// ITSMChangeWindow is one protected change window (maintenance, blackout,
// freeze, business event, vendor maintenance, outage). Recurrence is NULL for
// one-off windows, otherwise DAILY | WEEKLY:DOW[,DOW] | MONTHLY:DD; the
// calendar endpoint expands occurrences server-side.
type ITSMChangeWindow struct {
	ID          int       `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	StartsAt    time.Time `json:"starts_at"`
	EndsAt      time.Time `json:"ends_at"`
	Recurrence  *string   `json:"recurrence"`
	ChangeID    *int      `json:"change_id"`
	Description string    `json:"description"`
	CreatedBy   *int      `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ITSMChangeIncident is one open helpdesk ticket surfaced on the change
// calendar as an incident overlapping the queried range. Reference follows
// the module's ticket-reference convention (ITSM-%05d).
type ITSMChangeIncident struct {
	ID        int    `json:"id"`
	Reference string `json:"reference"`
	Title     string `json:"title"`
	Priority  string `json:"priority"`
	Status    string `json:"status"`
}

// ITSMChangeCalendar is the month change calendar payload: changes whose
// implementation window overlaps the range, protected windows expanded to
// their occurrences in the range, and overlapping incident tickets.
type ITSMChangeCalendar struct {
	Changes   []ITSMChange         `json:"changes"`
	Windows   []ITSMChangeWindow   `json:"windows"`
	Incidents []ITSMChangeIncident `json:"incidents"`
}

// ITSMChangeMetrics is the change-management KPI payload: service availability
// derived from outage-impact changes linked to CIs, and the change success
// rate over recorded outcomes. SuccessRatePct is nil when no change has a
// recorded outcome yet.
type ITSMChangeMetrics struct {
	AvailabilityPct     float64  `json:"availability_pct"`
	SuccessRatePct      *float64 `json:"success_rate_pct"`
	TotalChanges        int      `json:"total_changes"`
	ScheduledChanges    int      `json:"scheduled_changes"`
	InWindowOutageHours float64  `json:"in_window_outage_hours"`
	TrackedCICount      int      `json:"tracked_ci_count"`
}

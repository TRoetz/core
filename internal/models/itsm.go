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

// ITSMConfig is the module configuration surface served by
// GET/PUT /api/itsm/config. The StepFlow webhook token is never serialized:
// only StepflowTokenSet reports whether one is stored.
type ITSMConfig struct {
	PublicEnabled    bool   `json:"public_enabled"`
	AITriageEnabled  bool   `json:"ai_triage_enabled"`
	AITriagePrompt   string `json:"ai_triage_prompt"`
	StepflowURL      string `json:"stepflow_url"`
	StepflowTokenSet bool   `json:"stepflow_token_set"`
}

// ITSMConfigUpdate is the partial PUT body for /api/itsm/config. Nil fields
// leave the stored setting unchanged. StepflowToken follows the secret-write
// convention: an empty (or absent) token keeps the stored one; only a
// non-empty token overwrites it, and StepflowTokenClear wipes it.
type ITSMConfigUpdate struct {
	PublicEnabled      *bool   `json:"public_enabled"`
	AITriageEnabled    *bool   `json:"ai_triage_enabled"`
	AITriagePrompt     *string `json:"ai_triage_prompt"`
	StepflowURL        *string `json:"stepflow_url"`
	StepflowToken      *string `json:"stepflow_token"`
	StepflowTokenClear bool    `json:"stepflow_token_clear"`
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

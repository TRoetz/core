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
	ID           int       `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Icon         string    `json:"icon"`
	Color        string    `json:"color"`
	IsActive     bool      `json:"is_active"`
	DisplayOrder int       `json:"display_order"`
	TicketCount  int       `json:"ticket_count" db:"-"` // joined COUNT, for the manage table
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ITSMTicket is one helpdesk ticket. Joined display fields (type name,
// assignee/creator names, comment thread) are populated by the handlers and
// never scanned directly.
type ITSMTicket struct {
	ID             int                 `json:"id"`
	Title          string              `json:"title"`
	Description    string              `json:"description"`
	TicketTypeID   int                 `json:"ticket_type_id"`
	TicketTypeName string              `json:"ticket_type_name" db:"-"`
	Status         string              `json:"status"`
	Priority       string              `json:"priority"`
	RequesterName  string              `json:"requester_name"`
	RequesterEmail string              `json:"requester_email"`
	AssigneeID     *int                `json:"assignee_id,omitempty"`
	AssigneeName   string              `json:"assignee_name,omitempty" db:"-"`
	CreatedBy      int                 `json:"created_by"`
	CreatedByName  string              `json:"created_by_name" db:"-"`
	Comments       []ITSMTicketComment `json:"comments,omitempty" db:"-"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
}

// ITSMTicketComment is one thread entry on a ticket (text only).
type ITSMTicketComment struct {
	ID         int       `json:"id"`
	TicketID   int       `json:"ticket_id"`
	AuthorID   int       `json:"author_id"`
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

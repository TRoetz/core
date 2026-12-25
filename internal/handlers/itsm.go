// Package handlers: ITSM (IT Service Management) ticket module.
//
// The module is gated at route level by two global permissions:
// models.PermissionITSMView (read the module, log tickets, add comments) and
// models.PermissionITSMManage (update/delete tickets, ticket-type CRUD).
// Every handler additionally requires an authenticated user for attribution
// (created_by / comment author / assignee validation).
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"windshift/internal/database"
	"windshift/internal/logger"
	"windshift/internal/models"
	"windshift/internal/services"
)

// ITSMHandler serves the /api/itsm/* endpoints for the ITSM ticket module:
// a seeded ticket-type catalogue, helpdesk tickets with a status/priority
// workflow, and per-ticket comment threads.
type ITSMHandler struct {
	db           database.Database
	llmManager   llmFeatureResolver                // AI triage; nil until SetLLMManager wiring (server.go)
	assetService *services.AssetApplicationService // CMDB CI picker; nil until SetAssetService wiring (server.go)
	permService  *services.PermissionService       // backlog workspace picker visibility; nil until SetPermissionService wiring (server.go)
	emailSender  itsmEmailSender                   // notification email channel; nil until SetEmailSender wiring (server.go)
	triagePoller *itsmTriagePoller                 // background pending-public-ticket triage (itsm_triage.go)
}

func NewITSMHandler(db database.Database) *ITSMHandler {
	return &ITSMHandler{db: db}
}

// SetAssetService wires the CMDB search used by the ticket-form CI picker
// (server.go); without it the picker returns an empty list.
func (h *ITSMHandler) SetAssetService(s *services.AssetApplicationService) { h.assetService = s }

// Status/priority whitelists mirroring the schema CHECK constraints.
var itsmStatuses = []string{
	models.ITSMTicketStatusOpen,
	models.ITSMTicketStatusInProgress,
	models.ITSMTicketStatusPending,
	models.ITSMTicketStatusResolved,
	models.ITSMTicketStatusClosed,
	models.ITSMTicketStatusCancelled,
}

var itsmPriorities = []string{
	models.ITMSPriorityLow,
	models.ITMSPriorityMedium,
	models.ITMSPriorityHigh,
	models.ITMSPriorityCritical,
}

func itsmValidStatus(s string) bool {
	for _, v := range itsmStatuses {
		if v == s {
			return true
		}
	}
	return false
}

func itsmValidPriority(s string) bool {
	for _, v := range itsmPriorities {
		if v == s {
			return true
		}
	}
	return false
}

// itsmTicketColumns / itsmTicketJoins build the ticket SELECT with joined
// display names (type name, assignee name, creator name).
const itsmTicketColumns = `t.id, t.title, t.description, t.ticket_type_id, tt.name, t.status, t.priority,
	t.requester_name, t.requester_email, t.assignee_id, COALESCE(a.first_name || ' ' || a.last_name, ''),
	t.assignee_group_id, COALESCE(ag.name, ''),
	t.backlog_workspace_id, COALESCE(bw.name, ''),
	t.backlog_item_id, COALESCE(biw.key || '-' || CAST(bi.workspace_item_number AS TEXT), ''),
	t.created_by, COALESCE(c.first_name || ' ' || c.last_name, ''),
	t.source, t.triage_state, t.triage_summary, t.triage_at, t.triage_stepflow_status, t.triage_error,
	t.asset_id, COALESCE(ast.title, ''), COALESCE(ast.asset_tag, ''),
	t.created_at, t.updated_at`

const itsmTicketJoins = `FROM itsm_tickets t
	JOIN itsm_ticket_types tt ON tt.id = t.ticket_type_id
	LEFT JOIN users a ON a.id = t.assignee_id
	LEFT JOIN users c ON c.id = t.created_by
	LEFT JOIN assets ast ON ast.id = t.asset_id
	LEFT JOIN groups ag ON ag.id = t.assignee_group_id
	LEFT JOIN workspaces bw ON bw.id = t.backlog_workspace_id
	LEFT JOIN items bi ON bi.id = t.backlog_item_id
	LEFT JOIN workspaces biw ON biw.id = bi.workspace_id`

func scanITSMTicket(row interface{ Scan(...any) error }) (*models.ITSMTicket, error) {
	var t models.ITSMTicket
	var assigneeGroupID, backlogWorkspaceID, backlogItemID sql.NullInt64
	var createdBy sql.NullInt64
	var triageAt sql.NullTime
	err := row.Scan(&t.ID, &t.Title, &t.Description, &t.TicketTypeID, &t.TicketTypeName, &t.Status, &t.Priority,
		&t.RequesterName, &t.RequesterEmail, &t.AssigneeID, &t.AssigneeName,
		&assigneeGroupID, &t.AssigneeGroupName,
		&backlogWorkspaceID, &t.BacklogWorkspaceName,
		&backlogItemID, &t.BacklogItemReference,
		&createdBy, &t.CreatedByName,
		&t.Source, &t.TriageState, &t.TriageSummary, &triageAt, &t.TriageStepflowStatus, &t.TriageError,
		&t.AssetID, &t.AssetTitle, &t.AssetTag,
		&t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if createdBy.Valid {
		id := int(createdBy.Int64)
		t.CreatedBy = &id
	}
	if triageAt.Valid {
		at := triageAt.Time
		t.TriageAt = &at
	}
	if assigneeGroupID.Valid {
		id := int(assigneeGroupID.Int64)
		t.AssigneeGroupID = &id
	}
	if backlogWorkspaceID.Valid {
		id := int(backlogWorkspaceID.Int64)
		t.BacklogWorkspaceID = &id
	}
	if backlogItemID.Valid {
		id := int(backlogItemID.Int64)
		t.BacklogItemID = &id
	}
	return &t, nil
}

// getITSMTicket loads one ticket with joined display names
// (sql.ErrNoRows when absent).
func (h *ITSMHandler) getITSMTicket(ctx context.Context, id int) (*models.ITSMTicket, error) {
	row := h.db.QueryRowContext(ctx, `SELECT `+itsmTicketColumns+` `+itsmTicketJoins+` WHERE t.id = ?`, id)
	return scanITSMTicket(row)
}

// getITSMTicketType loads one ticket-type row with its live ticket count
// (sql.ErrNoRows when absent).
func (h *ITSMHandler) getITSMTicketType(ctx context.Context, id int) (*models.ITSMTicketType, error) {
	var tt models.ITSMTicketType
	err := h.db.QueryRowContext(ctx, `
		SELECT tt.id, tt.name, tt.description, tt.icon, tt.color, tt.is_active, tt.display_order,
			tt.created_at, tt.updated_at, COUNT(t.id)
		FROM itsm_ticket_types tt
		LEFT JOIN itsm_tickets t ON t.ticket_type_id = tt.id
		WHERE tt.id = ?
		GROUP BY tt.id, tt.name, tt.description, tt.icon, tt.color, tt.is_active, tt.display_order, tt.created_at, tt.updated_at`,
		id).Scan(&tt.ID, &tt.Name, &tt.Description, &tt.Icon, &tt.Color, &tt.IsActive, &tt.DisplayOrder,
		&tt.CreatedAt, &tt.UpdatedAt, &tt.TicketCount)
	if err != nil {
		return nil, err
	}
	tt.AssetTypes, tt.AssetCategories, err = h.itsmTicketTypeAssetRefs(ctx, id)
	if err != nil {
		return nil, err
	}
	return &tt, nil
}

// itsmTicketTypeAssetRefs loads the CMDB scope attached to a ticket type:
// the asset types and categories whose configuration items the ticket-form
// picker may offer for tickets filed under it.
func (h *ITSMHandler) itsmTicketTypeAssetRefs(ctx context.Context, ticketTypeID int) ([]models.ITSMAssetRef, []models.ITSMAssetRef, error) {
	load := func(query string) ([]models.ITSMAssetRef, error) {
		rows, err := h.db.QueryContext(ctx, query, ticketTypeID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		refs := make([]models.ITSMAssetRef, 0)
		for rows.Next() {
			var ref models.ITSMAssetRef
			if err := rows.Scan(&ref.ID, &ref.Name, &ref.SetName); err != nil {
				return nil, err
			}
			refs = append(refs, ref)
		}
		return refs, rows.Err()
	}
	assetTypes, err := load(`
		SELECT at.id, at.name, COALESCE(ams.name, '')
		FROM itsm_ticket_type_asset_types tta
		JOIN asset_types at ON at.id = tta.asset_type_id
		LEFT JOIN asset_management_sets ams ON ams.id = at.set_id
		WHERE tta.ticket_type_id = ?
		ORDER BY at.name`)
	if err != nil {
		return nil, nil, err
	}
	categories, err := load(`
		SELECT ac.id, ac.name, COALESCE(ams.name, '')
		FROM itsm_ticket_type_asset_categories tac
		JOIN asset_categories ac ON ac.id = tac.category_id
		LEFT JOIN asset_management_sets ams ON ams.id = ac.set_id
		WHERE tac.ticket_type_id = ?
		ORDER BY ac.name`)
	if err != nil {
		return nil, nil, err
	}
	return assetTypes, categories, nil
}

// validateITSMScopeRefs rejects references to asset types / categories that
// do not exist, so a ticket type can never be scoped to dangling ids.
func (h *ITSMHandler) validateITSMScopeRefs(ctx context.Context, assetTypeIDs, categoryIDs []int) error {
	check := func(table string, ids []int) (int, error) {
		if len(ids) == 0 {
			return 0, nil
		}
		placeholders := ""
		args := make([]any, 0, len(ids))
		for i, id := range ids {
			if i > 0 {
				placeholders += ", "
			}
			placeholders += "?"
			args = append(args, id)
		}
		var n int
		err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id IN (`+placeholders+`)`, args...).Scan(&n)
		return n, err
	}
	n, err := check("asset_types", assetTypeIDs)
	if err != nil {
		return err
	}
	if n != len(assetTypeIDs) {
		return fmt.Errorf("unknown asset_type_ids (%d of %d found)", n, len(assetTypeIDs))
	}
	n, err = check("asset_categories", categoryIDs)
	if err != nil {
		return err
	}
	if n != len(categoryIDs) {
		return fmt.Errorf("unknown asset_category_ids (%d of %d found)", n, len(categoryIDs))
	}
	return nil
}

// replaceITSMScopeRefs overwrites the CMDB scope attached to a ticket type
// (full replacement: both lists are rewritten from the request).
func (h *ITSMHandler) replaceITSMScopeRefs(ctx context.Context, ticketTypeID int, assetTypeIDs, categoryIDs []int) error {
	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_ticket_type_asset_types WHERE ticket_type_id = ?`, ticketTypeID); err != nil {
		return err
	}
	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_ticket_type_asset_categories WHERE ticket_type_id = ?`, ticketTypeID); err != nil {
		return err
	}
	for _, tid := range assetTypeIDs {
		if _, err := h.db.ExecContext(ctx, `INSERT INTO itsm_ticket_type_asset_types (ticket_type_id, asset_type_id) VALUES (?, ?)`, ticketTypeID, tid); err != nil {
			return err
		}
	}
	for _, cid := range categoryIDs {
		if _, err := h.db.ExecContext(ctx, `INSERT INTO itsm_ticket_type_asset_categories (ticket_type_id, category_id) VALUES (?, ?)`, ticketTypeID, cid); err != nil {
			return err
		}
	}
	return nil
}

// itsmUserExists reports whether the user id references an existing user.
func (h *ITSMHandler) itsmUserExists(ctx context.Context, id int) (bool, error) {
	var n int
	err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// itsmTicketComments loads a ticket's comment thread (authors joined, oldest
// first). System-authored entries (AI triage) carry a NULL author.
func (h *ITSMHandler) itsmTicketComments(ctx context.Context, ticketID int) ([]models.ITSMTicketComment, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT c.id, c.ticket_id, c.author_id, COALESCE(u.first_name || ' ' || u.last_name, ''), c.body, c.created_at
		FROM itsm_ticket_comments c
		LEFT JOIN users u ON u.id = c.author_id
		WHERE c.ticket_id = ?
		ORDER BY c.created_at ASC, c.id ASC`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	comments := make([]models.ITSMTicketComment, 0)
	for rows.Next() {
		var c models.ITSMTicketComment
		var authorID sql.NullInt64
		if err := rows.Scan(&c.ID, &c.TicketID, &authorID, &c.AuthorName, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		if authorID.Valid {
			id := int(authorID.Int64)
			c.AuthorID = &id
		}
		comments = append(comments, c)
	}
	return comments, rows.Err()
}

// ---------------------------------------------------------------------------
// Module summary
// ---------------------------------------------------------------------------

// GetSummary returns the module dashboard aggregates (landing page).
// ByStatus/ByPriority cover all tickets (zero-count entries omitted); ByType
// includes every ticket type even with zero tickets; UnassignedOpen counts
// tickets with no assignee still in the active triage states.
func (h *ITSMHandler) GetSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()

	countBy := func(query string) (map[string]int, error) {
		rows, err := h.db.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var key string
			var n int
			if err := rows.Scan(&key, &n); err != nil {
				return nil, err
			}
			out[key] = n
		}
		return out, rows.Err()
	}

	// orderedCounts renders the aggregate map in the canonical whitelist
	// order, omitting keys with no tickets.
	orderedCounts := func(counts map[string]int, order []string) []models.ITSMCount {
		out := make([]models.ITSMCount, 0, len(order))
		for _, key := range order {
			if n, ok := counts[key]; ok {
				out = append(out, models.ITSMCount{Key: key, Name: key, Count: n})
			}
		}
		return out
	}

	byStatus, err := countBy(`SELECT status, COUNT(*) FROM itsm_tickets GROUP BY status`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	byPriority, err := countBy(`SELECT priority, COUNT(*) FROM itsm_tickets GROUP BY priority`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	typeRows, err := h.db.QueryContext(ctx, `
		SELECT tt.name, COUNT(t.id)
		FROM itsm_ticket_types tt
		LEFT JOIN itsm_tickets t ON t.ticket_type_id = tt.id
		GROUP BY tt.id, tt.name, tt.display_order
		ORDER BY tt.display_order, tt.name`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	byType := make([]models.ITSMCount, 0)
	for typeRows.Next() {
		var c models.ITSMCount
		if err := typeRows.Scan(&c.Key, &c.Count); err != nil {
			typeRows.Close()
			respondInternalError(w, r, err)
			return
		}
		c.Name = c.Key
		byType = append(byType, c)
	}
	if err := typeRows.Err(); err != nil {
		typeRows.Close()
		respondInternalError(w, r, err)
		return
	}
	typeRows.Close()

	var summary models.ITSMSummary
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM itsm_tickets`).Scan(&summary.TotalTickets); err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM itsm_tickets
		WHERE assignee_id IS NULL AND status IN ('open', 'in_progress', 'pending')`).Scan(&summary.UnassignedOpen); err != nil {
		respondInternalError(w, r, err)
		return
	}

	summary.ByStatus = orderedCounts(byStatus, itsmStatuses)
	summary.ByPriority = orderedCounts(byPriority, itsmPriorities)
	summary.ByType = byType

	respondJSONOK(w, summary)
}

// ---------------------------------------------------------------------------
// Ticket types (catalogue)
// ---------------------------------------------------------------------------

// ListTicketTypes returns the catalogue with live ticket counts. Inactive
// types are included: the manage UI needs them (they keep their tickets).
func (h *ITSMHandler) ListTicketTypes(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT tt.id, tt.name, tt.description, tt.icon, tt.color, tt.is_active, tt.display_order,
			tt.created_at, tt.updated_at, COUNT(t.id)
		FROM itsm_ticket_types tt
		LEFT JOIN itsm_tickets t ON t.ticket_type_id = tt.id
		GROUP BY tt.id, tt.name, tt.description, tt.icon, tt.color, tt.is_active, tt.display_order, tt.created_at, tt.updated_at
		ORDER BY tt.display_order, tt.name`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()

	types := make([]models.ITSMTicketType, 0)
	for rows.Next() {
		var tt models.ITSMTicketType
		if err := rows.Scan(&tt.ID, &tt.Name, &tt.Description, &tt.Icon, &tt.Color, &tt.IsActive, &tt.DisplayOrder,
			&tt.CreatedAt, &tt.UpdatedAt, &tt.TicketCount); err != nil {
			respondInternalError(w, r, err)
			return
		}
		types = append(types, tt)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	for i := range types {
		at, ac, err := h.itsmTicketTypeAssetRefs(r.Context(), types[i].ID)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		types[i].AssetTypes = at
		types[i].AssetCategories = ac
	}
	respondJSONOK(w, types)
}

// CreateTicketType adds a catalogue entry. Duplicate names are rejected via
// the name unique constraint.
func (h *ITSMHandler) CreateTicketType(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	var in struct {
		Name             string `json:"name"`
		Description      string `json:"description"`
		Icon             string `json:"icon"`
		Color            string `json:"color"`
		DisplayOrder     *int   `json:"display_order,omitempty"`
		IsActive         *bool  `json:"is_active,omitempty"`
		AssetTypeIDs     []int  `json:"asset_type_ids"`
		AssetCategoryIDs []int  `json:"asset_category_ids"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		respondBadRequest(w, r, "name is required")
		return
	}
	displayOrder := 0
	if in.DisplayOrder != nil {
		displayOrder = *in.DisplayOrder
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	if err := h.validateITSMScopeRefs(r.Context(), in.AssetTypeIDs, in.AssetCategoryIDs); err != nil {
		respondBadRequest(w, r, err.Error())
		return
	}

	res, err := h.db.ExecContext(r.Context(), `
		INSERT INTO itsm_ticket_types (name, description, icon, color, is_active, display_order)
		VALUES (?, ?, ?, ?, ?, ?)`,
		in.Name, in.Description, in.Icon, in.Color, isActive, displayOrder)
	if err != nil {
		if database.IsUniqueConstraintError(err) {
			respondConflict(w, r, "Ticket type name already exists")
			return
		}
		respondInternalError(w, r, err)
		return
	}
	id, _ := res.LastInsertId()
	if len(in.AssetTypeIDs) > 0 || len(in.AssetCategoryIDs) > 0 {
		if err := h.replaceITSMScopeRefs(r.Context(), int(id), in.AssetTypeIDs, in.AssetCategoryIDs); err != nil {
			respondInternalError(w, r, err)
			return
		}
	}

	tt, err := h.getITSMTicketType(r.Context(), int(id))
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketTypeCreate, logger.ResourceITSMTicketType, &tt.ID, tt.Name, nil)
	respondJSONCreated(w, tt)
}

// UpdateTicketType edits catalogue fields (partial overlay). Renaming onto an
// existing name is rejected as a conflict.
func (h *ITSMHandler) UpdateTicketType(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	existing, err := h.getITSMTicketType(ctx, id)
	if isNotFound(err) {
		respondNotFound(w, r, "Ticket type")
		return
	}
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	var in struct {
		Name             *string `json:"name,omitempty"`
		Description      *string `json:"description,omitempty"`
		Icon             *string `json:"icon,omitempty"`
		Color            *string `json:"color,omitempty"`
		DisplayOrder     *int    `json:"display_order,omitempty"`
		IsActive         *bool   `json:"is_active,omitempty"`
		AssetTypeIDs     []int   `json:"asset_type_ids"`
		AssetCategoryIDs []int   `json:"asset_category_ids"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			respondBadRequest(w, r, "name cannot be empty")
			return
		}
		in.Name = &name
	}

	// Scope lists are full-replacement: when either is present both are
	// rewritten (the manage modal always sends both).
	if in.AssetTypeIDs != nil || in.AssetCategoryIDs != nil {
		if err := h.validateITSMScopeRefs(ctx, in.AssetTypeIDs, in.AssetCategoryIDs); err != nil {
			respondBadRequest(w, r, err.Error())
			return
		}
	}

	_, err = h.db.ExecContext(ctx, `
		UPDATE itsm_ticket_types SET
			name = ?, description = ?, icon = ?, color = ?, is_active = ?, display_order = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		orKeep(in.Name, existing.Name), orKeep(in.Description, existing.Description),
		orKeep(in.Icon, existing.Icon), orKeep(in.Color, existing.Color),
		boolOr(in.IsActive, existing.IsActive), intOr(in.DisplayOrder, existing.DisplayOrder), id)
	if err != nil {
		if database.IsUniqueConstraintError(err) {
			respondConflict(w, r, "Ticket type name already exists")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	if in.AssetTypeIDs != nil || in.AssetCategoryIDs != nil {
		if err := h.replaceITSMScopeRefs(ctx, id, in.AssetTypeIDs, in.AssetCategoryIDs); err != nil {
			respondInternalError(w, r, err)
			return
		}
	}

	tt, err := h.getITSMTicketType(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketTypeUpdate, logger.ResourceITSMTicketType, &tt.ID, tt.Name, nil)
	respondJSONOK(w, tt)
}

// DeleteTicketType removes a catalogue entry. Types still referenced by
// tickets are protected (deactivate via is_active instead).
func (h *ITSMHandler) DeleteTicketType(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	var name string
	if err := h.db.QueryRowContext(ctx, `SELECT name FROM itsm_ticket_types WHERE id = ?`, id).Scan(&name); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket type")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	var ticketCount int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM itsm_tickets WHERE ticket_type_id = ?`, id).Scan(&ticketCount); err != nil {
		respondInternalError(w, r, err)
		return
	}
	if ticketCount > 0 {
		respondConflict(w, r, "Ticket type is in use by existing tickets")
		return
	}

	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_ticket_types WHERE id = ?`, id); err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketTypeDelete, logger.ResourceITSMTicketType, &id, name, nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Tickets
// ---------------------------------------------------------------------------

// ListTickets returns tickets with joined display names. Query params:
// status, ticket_type_id, priority, assignee_id, unassigned=1 (no assignee),
// q (title / requester name / requester email substring). No pagination
// (SRM module precedent).
func (h *ITSMHandler) ListTickets(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	query := `SELECT ` + itsmTicketColumns + ` ` + itsmTicketJoins + ` WHERE 1=1`
	args := []any{}
	if status := r.URL.Query().Get("status"); status != "" {
		query += ` AND t.status = ?`
		args = append(args, status)
	}
	if v := r.URL.Query().Get("ticket_type_id"); v != "" {
		ticketTypeID, ok := parseQueryInt(v)
		if !ok {
			respondBadRequest(w, r, "ticket_type_id must be an integer")
			return
		}
		query += ` AND t.ticket_type_id = ?`
		args = append(args, ticketTypeID)
	}
	if priority := r.URL.Query().Get("priority"); priority != "" {
		query += ` AND t.priority = ?`
		args = append(args, priority)
	}
	if v := r.URL.Query().Get("assignee_id"); v != "" {
		assigneeID, ok := parseQueryInt(v)
		if !ok {
			respondBadRequest(w, r, "assignee_id must be an integer")
			return
		}
		query += ` AND t.assignee_id = ?`
		args = append(args, assigneeID)
	}
	if r.URL.Query().Get("unassigned") == "1" {
		query += ` AND t.assignee_id IS NULL`
	}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		query += ` AND (t.title LIKE ? OR t.requester_name LIKE ? OR t.requester_email LIKE ?)`
		args = append(args, "%"+q+"%", "%"+q+"%", "%"+q+"%")
	}
	// mine=1: the caller's own tickets — filed by them, or filed with their
	// email as requester (public intake records requester_email only).
	if r.URL.Query().Get("mine") == "1" {
		query += ` AND (LOWER(t.requester_email) = LOWER(?) OR t.created_by = ?)`
		args = append(args, user.Email, user.ID)
	}
	query += ` ORDER BY t.created_at DESC, t.id DESC`

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()

	tickets := make([]models.ITSMTicket, 0)
	for rows.Next() {
		t, err := scanITSMTicket(rows)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		tickets = append(tickets, *t)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	respondJSONOK(w, tickets)
}

// CreateTicket logs a new ticket. Status is server-set to "open" (never
// client-supplied); the type must exist and be active; priority defaults to
// medium; created_by is the authenticated caller.
func (h *ITSMHandler) CreateTicket(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var in struct {
		Title              string `json:"title"`
		Description        string `json:"description"`
		TicketTypeID       int    `json:"ticket_type_id"`
		Priority           string `json:"priority"`
		RequesterName      string `json:"requester_name"`
		RequesterEmail     string `json:"requester_email"`
		AssigneeID         *int   `json:"assignee_id,omitempty"`
		AssetID            *int   `json:"asset_id,omitempty"`
		AssigneeGroupID    *int   `json:"assignee_group_id,omitempty"`
		BacklogWorkspaceID *int   `json:"backlog_workspace_id,omitempty"`
		BacklogItemTypeID  *int   `json:"backlog_item_type_id,omitempty"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		respondBadRequest(w, r, "title is required")
		return
	}
	if in.TicketTypeID <= 0 {
		respondBadRequest(w, r, "ticket_type_id is required")
		return
	}

	var typeActive bool
	if err := h.db.QueryRowContext(ctx, `SELECT is_active FROM itsm_ticket_types WHERE id = ?`, in.TicketTypeID).Scan(&typeActive); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket type")
			return
		}
		respondInternalError(w, r, err)
		return
	}
	if !typeActive {
		respondBadRequest(w, r, "Ticket type is not active")
		return
	}

	if in.Priority == "" {
		in.Priority = models.ITMSPriorityMedium
	}
	if !itsmValidPriority(in.Priority) {
		respondBadRequest(w, r, "priority must be one of low, medium, high, critical")
		return
	}

	// Assignee is optional; a positive id must reference an existing user.
	// nil / 0 leave the ticket unassigned.
	var assigneeID any
	if in.AssigneeID != nil && *in.AssigneeID > 0 {
		exists, err := h.itsmUserExists(ctx, *in.AssigneeID)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "assignee_id does not reference an existing user")
			return
		}
		assigneeID = *in.AssigneeID
	}

	// The CMDB link is optional; a positive id must reference an existing asset.
	var assetID any
	if in.AssetID != nil && *in.AssetID > 0 {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assets WHERE id = ?)`, *in.AssetID).Scan(&exists); err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "asset_id does not reference an existing configuration item")
			return
		}
		assetID = *in.AssetID
	}

	// The owning group is optional; a positive id must reference an existing
	// group. nil / 0 leave the ticket without an owning group.
	var assigneeGroupID any
	if in.AssigneeGroupID != nil && *in.AssigneeGroupID > 0 {
		exists, err := h.itsmGroupExists(ctx, *in.AssigneeGroupID)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "assignee_group_id does not reference an existing group")
			return
		}
		assigneeGroupID = *in.AssigneeGroupID
	}

	// Backlog task filing (phase 5): gated by itsm.backlog_assignment_enabled;
	// the workspace must exist and (when given) the item type must be fileable
	// there.
	var backlogWSArg any
	if in.BacklogWorkspaceID != nil && *in.BacklogWorkspaceID > 0 {
		enabled, err := h.itsmBacklogEnabled(ctx)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !enabled {
			respondBadRequest(w, r, "backlog assignment is disabled")
			return
		}
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id = ?)`, *in.BacklogWorkspaceID).Scan(&exists); err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "backlog_workspace_id does not reference an existing workspace")
			return
		}
		if in.BacklogItemTypeID != nil && *in.BacklogItemTypeID > 0 {
			if err := h.itsmBacklogItemTypeAllowed(ctx, *in.BacklogWorkspaceID, *in.BacklogItemTypeID); err != nil {
				respondBadRequest(w, r, err.Error())
				return
			}
		}
		backlogWSArg = *in.BacklogWorkspaceID
	}

	// File the backlog task first (phase 5): validation failures then never
	// leave a ticket row without its link, and the returned id goes straight
	// into the INSERT.
	var backlogItemArg any
	if backlogWSArg != nil {
		itemID, err := h.createITSMBacklogItem(ctx, user.ID, *in.BacklogWorkspaceID, in.Title, in.Description, in.Priority, in.BacklogItemTypeID)
		if err != nil {
			h.respondITSMItemCreationError(w, r, err)
			return
		}
		backlogItemArg = itemID
	}

	res, err := h.db.ExecContext(ctx, `
		INSERT INTO itsm_tickets (title, description, ticket_type_id, status, priority, requester_name, requester_email, assignee_id, created_by, asset_id, assignee_group_id, backlog_workspace_id, backlog_item_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Title, in.Description, in.TicketTypeID, models.ITSMTicketStatusOpen, in.Priority,
		strings.TrimSpace(in.RequesterName), strings.TrimSpace(in.RequesterEmail), assigneeID, user.ID, assetID, assigneeGroupID, backlogWSArg, backlogItemArg)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	id, _ := res.LastInsertId()

	ticket, err := h.getITSMTicket(ctx, int(id))
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	auditCreate := map[string]any{
		"ticket_type_id": ticket.TicketTypeID,
		"priority":       ticket.Priority,
	}
	if ticket.AssetID != nil {
		auditCreate["asset_id"] = *ticket.AssetID
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketCreate, logger.ResourceITSMTicket, &ticket.ID, ticket.Title, auditCreate)
	h.itsmNotifyEvent(ctx, "created", ticket, "", "")
	respondJSONCreated(w, ticket)
}

// GetTicket returns one ticket with joined display names and its comment
// thread (oldest first).
func (h *ITSMHandler) GetTicket(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	ticket, err := h.getITSMTicket(ctx, id)
	if isNotFound(err) {
		respondNotFound(w, r, "Ticket")
		return
	}
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	comments, err := h.itsmTicketComments(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	ticket.Comments = comments

	respondJSONOK(w, ticket)
}

// UpdateTicket edits ticket fields (partial overlay). assignee_id is
// tri-state: JSON-absent leaves it unchanged, 0 clears it, a positive id
// assigns (the user must exist). Status changes are recorded in the audit
// entry's from/to details.
func (h *ITSMHandler) UpdateTicket(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	existing, err := h.getITSMTicket(ctx, id)
	if isNotFound(err) {
		respondNotFound(w, r, "Ticket")
		return
	}
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	var in struct {
		Title              *string `json:"title,omitempty"`
		Description        *string `json:"description,omitempty"`
		Status             *string `json:"status,omitempty"`
		Priority           *string `json:"priority,omitempty"`
		TicketTypeID       *int    `json:"ticket_type_id,omitempty"`
		RequesterName      *string `json:"requester_name,omitempty"`
		RequesterEmail     *string `json:"requester_email,omitempty"`
		AssigneeID         *int    `json:"assignee_id,omitempty"`
		AssetID            *int    `json:"asset_id,omitempty"`
		AssigneeGroupID    *int    `json:"assignee_group_id,omitempty"`
		BacklogWorkspaceID *int    `json:"backlog_workspace_id,omitempty"`
		BacklogItemTypeID  *int    `json:"backlog_item_type_id,omitempty"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}

	title := existing.Title
	if in.Title != nil {
		title = strings.TrimSpace(*in.Title)
		if title == "" {
			respondBadRequest(w, r, "title cannot be empty")
			return
		}
	}

	status := existing.Status
	if in.Status != nil {
		if !itsmValidStatus(*in.Status) {
			respondBadRequest(w, r, "status must be one of open, in_progress, pending, resolved, closed, cancelled")
			return
		}
		status = *in.Status
	}

	priority := existing.Priority
	if in.Priority != nil {
		if !itsmValidPriority(*in.Priority) {
			respondBadRequest(w, r, "priority must be one of low, medium, high, critical")
			return
		}
		priority = *in.Priority
	}

	ticketTypeID := existing.TicketTypeID
	if in.TicketTypeID != nil {
		if *in.TicketTypeID <= 0 {
			respondBadRequest(w, r, "ticket_type_id must be a positive integer")
			return
		}
		var typeActive bool
		if err := h.db.QueryRowContext(ctx, `SELECT is_active FROM itsm_ticket_types WHERE id = ?`, *in.TicketTypeID).Scan(&typeActive); err != nil {
			if isNotFound(err) {
				respondNotFound(w, r, "Ticket type")
				return
			}
			respondInternalError(w, r, err)
			return
		}
		if !typeActive {
			respondBadRequest(w, r, "Ticket type is not active")
			return
		}
		ticketTypeID = *in.TicketTypeID
	}

	// Tri-state assignee merge.
	newAssignee := existing.AssigneeID
	if in.AssigneeID != nil {
		switch {
		case *in.AssigneeID == 0:
			newAssignee = nil // explicit clear
		case *in.AssigneeID > 0:
			exists, err := h.itsmUserExists(ctx, *in.AssigneeID)
			if err != nil {
				respondInternalError(w, r, err)
				return
			}
			if !exists {
				respondBadRequest(w, r, "assignee_id does not reference an existing user")
				return
			}
			newAssignee = in.AssigneeID
		default:
			respondBadRequest(w, r, "assignee_id must be a positive integer")
			return
		}
	}

	// Tri-state CMDB link merge: absent = keep, 0 = clear, >0 = set.
	newAsset := existing.AssetID
	if in.AssetID != nil {
		switch {
		case *in.AssetID == 0:
			newAsset = nil // explicit clear
		case *in.AssetID > 0:
			var exists bool
			if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assets WHERE id = ?)`, *in.AssetID).Scan(&exists); err != nil {
				respondInternalError(w, r, err)
				return
			}
			if !exists {
				respondBadRequest(w, r, "asset_id does not reference an existing configuration item")
				return
			}
			newAsset = in.AssetID
		default:
			respondBadRequest(w, r, "asset_id must be a positive integer")
			return
		}
	}

	// Tri-state assignee-group merge: absent = keep, 0 = clear, >0 = set.
	newAssigneeGroup := existing.AssigneeGroupID
	if in.AssigneeGroupID != nil {
		switch {
		case *in.AssigneeGroupID == 0:
			newAssigneeGroup = nil // explicit clear
		case *in.AssigneeGroupID > 0:
			exists, err := h.itsmGroupExists(ctx, *in.AssigneeGroupID)
			if err != nil {
				respondInternalError(w, r, err)
				return
			}
			if !exists {
				respondBadRequest(w, r, "assignee_group_id does not reference an existing group")
				return
			}
			newAssigneeGroup = in.AssigneeGroupID
		default:
			respondBadRequest(w, r, "assignee_group_id must be a positive integer")
			return
		}
	}

	// Backlog task merge (phase 5). When itsm.backlog_assignment_enabled is
	// off the field is ignored entirely — existing links are kept. 0 clears
	// the link; a newly set or changed workspace files a fresh task (the
	// same workspace never duplicates).
	newBacklogWorkspace := existing.BacklogWorkspaceID
	newBacklogItem := existing.BacklogItemID
	fileBacklogTask := false
	if in.BacklogWorkspaceID != nil {
		enabled, err := h.itsmBacklogEnabled(ctx)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		if enabled {
			switch {
			case *in.BacklogWorkspaceID == 0:
				newBacklogWorkspace, newBacklogItem = nil, nil // explicit clear
			case *in.BacklogWorkspaceID > 0:
				var exists bool
				if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id = ?)`, *in.BacklogWorkspaceID).Scan(&exists); err != nil {
					respondInternalError(w, r, err)
					return
				}
				if !exists {
					respondBadRequest(w, r, "backlog_workspace_id does not reference an existing workspace")
					return
				}
				if existing.BacklogWorkspaceID == nil || *existing.BacklogWorkspaceID != *in.BacklogWorkspaceID {
					if in.BacklogItemTypeID != nil && *in.BacklogItemTypeID > 0 {
						if err := h.itsmBacklogItemTypeAllowed(ctx, *in.BacklogWorkspaceID, *in.BacklogItemTypeID); err != nil {
							respondBadRequest(w, r, err.Error())
							return
						}
					}
					newBacklogWorkspace = in.BacklogWorkspaceID
					fileBacklogTask = true
				}
				// Same workspace: keep the existing link (never duplicate).
			default:
				respondBadRequest(w, r, "backlog_workspace_id must be a positive integer")
				return
			}
		}
	}

	// File the backlog task before the row update so a validation failure
	// never leaves a half-linked ticket.
	if fileBacklogTask {
		desc := existing.Description
		if in.Description != nil {
			desc = *in.Description
		}
		itemID, err := h.createITSMBacklogItem(ctx, user.ID, *newBacklogWorkspace, title, desc, priority, in.BacklogItemTypeID)
		if err != nil {
			h.respondITSMItemCreationError(w, r, err)
			return
		}
		filed := int(itemID)
		newBacklogItem = &filed
	}

	_, err = h.db.ExecContext(ctx, `
		UPDATE itsm_tickets SET
			title = ?, description = ?, ticket_type_id = ?, status = ?, priority = ?,
			requester_name = ?, requester_email = ?, assignee_id = ?, asset_id = ?,
			assignee_group_id = ?, backlog_workspace_id = ?, backlog_item_id = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		title, orKeep(in.Description, existing.Description), ticketTypeID, status, priority,
		orKeep(in.RequesterName, existing.RequesterName), orKeep(in.RequesterEmail, existing.RequesterEmail),
		nullInt(newAssignee), nullInt(newAsset), nullInt(newAssigneeGroup), nullInt(newBacklogWorkspace), nullInt(newBacklogItem), id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	ticket, err := h.getITSMTicket(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	var auditDetails map[string]any
	if status != existing.Status {
		auditDetails = map[string]any{"from_status": existing.Status, "to_status": status}
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketUpdate, logger.ResourceITSMTicket, &ticket.ID, ticket.Title, auditDetails)
	if status != existing.Status {
		h.itsmNotifyEvent(ctx, "status_changed", ticket, existing.Status+" → "+status, "")
	}
	respondJSONOK(w, ticket)
}

// DeleteTicket removes a ticket; its comment thread cascades.
func (h *ITSMHandler) DeleteTicket(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	var title string
	if err := h.db.QueryRowContext(ctx, `SELECT title FROM itsm_tickets WHERE id = ?`, id).Scan(&title); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_tickets WHERE id = ?`, id); err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTicketDelete, logger.ResourceITSMTicket, &id, title, nil)
	w.WriteHeader(http.StatusNoContent)
}

// AddTicketComment posts a comment on a ticket. Author is the authenticated
// caller; no audit entry (the thread is visible in the ticket detail UI).
func (h *ITSMHandler) AddTicketComment(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	var in struct {
		Body string `json:"body"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" {
		respondBadRequest(w, r, "body is required")
		return
	}

	// The ticket must exist so the comment cannot orphan.
	if err := h.db.QueryRowContext(ctx, `SELECT id FROM itsm_tickets WHERE id = ?`, id).Scan(new(int)); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	res, err := h.db.ExecContext(ctx, `
		INSERT INTO itsm_ticket_comments (ticket_id, author_id, body)
		VALUES (?, ?, ?)`, id, user.ID, in.Body)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	commentID, _ := res.LastInsertId()

	var comment models.ITSMTicketComment
	var authorID sql.NullInt64
	err = h.db.QueryRowContext(ctx, `
		SELECT c.id, c.ticket_id, c.author_id, COALESCE(u.first_name || ' ' || u.last_name, ''), c.body, c.created_at
		FROM itsm_ticket_comments c
		LEFT JOIN users u ON u.id = c.author_id
		WHERE c.id = ?`, commentID).
		Scan(&comment.ID, &comment.TicketID, &authorID, &comment.AuthorName, &comment.Body, &comment.CreatedAt)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if authorID.Valid {
		id := int(authorID.Int64)
		comment.AuthorID = &id
	}
	// Notify the configured channels about the new comment (best effort;
	// delivery failures never fail the post).
	if ticket, terr := h.getITSMTicket(ctx, id); terr == nil {
		h.itsmNotifyEvent(ctx, "comment_added", ticket, itsmTruncateComment(in.Body), strings.TrimSpace(user.FirstName+" "+user.LastName))
	}

	respondJSONCreated(w, comment)
}

// ---------------------------------------------------------------------------
// Assignee picker
// ---------------------------------------------------------------------------

// ListUserOptions returns active non-agent users for the assignee picker.
// Served from the ITSM module (P3M-options precedent) so itsm.view holders
// do not need users:read.
func (h *ITSMHandler) ListUserOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT id, first_name, last_name, email
		FROM users
		WHERE COALESCE(is_active, true) = true AND COALESCE(is_agent, false) = false
		ORDER BY first_name, last_name`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()

	options := make([]models.ITSMUserOption, 0)
	for rows.Next() {
		var u models.ITSMUserOption
		if err := rows.Scan(&u.ID, &u.FirstName, &u.LastName, &u.Email); err != nil {
			respondInternalError(w, r, err)
			return
		}
		options = append(options, u)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	respondJSONOK(w, options)
}

// ---------------------------------------------------------------------------
// CMDB scope pickers (ticket-type configuration)
// ---------------------------------------------------------------------------

// AssetTypeOptions returns active asset types from the sets the caller may
// view, for the ticket-type CMDB scope picker; q filters on name.
func (h *ITSMHandler) AssetTypeOptions(w http.ResponseWriter, r *http.Request) {
	h.itsmScopeOptions(w, r, "asset_types", true)
}

// AssetCategoryOptions returns asset categories from the sets the caller may
// view, for the ticket-type CMDB scope picker; q filters on name.
func (h *ITSMHandler) AssetCategoryOptions(w http.ResponseWriter, r *http.Request) {
	h.itsmScopeOptions(w, r, "asset_categories", false)
}

// itsmScopeOptions serves both scope pickers: one keyword search over the
// asset types / categories of every set the caller has asset access to, so an
// itsm.view holder only ever configures scope against CIs they could pick.
func (h *ITSMHandler) itsmScopeOptions(w http.ResponseWriter, r *http.Request, table string, requireActive bool) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	options := make([]models.ITSMAssetRef, 0)
	if h.assetService == nil {
		respondJSONOK(w, options)
		return
	}
	sets, err := h.assetService.ListSets(user.ID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	for _, set := range sets {
		if len(options) >= 50 {
			break
		}
		query := `SELECT t.id, t.name, COALESCE(ams.name, '')
			FROM ` + table + ` t
			JOIN asset_management_sets ams ON ams.id = t.set_id
			WHERE t.set_id = ?`
		args := []any{set.ID}
		if requireActive {
			query += ` AND t.is_active = true`
		}
		if q != "" {
			query += ` AND t.name LIKE ?`
			args = append(args, "%"+q+"%")
		}
		query += ` ORDER BY t.name LIMIT ?`
		args = append(args, 50-len(options))
		rows, err := h.db.QueryContext(r.Context(), query, args...)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		for rows.Next() {
			var ref models.ITSMAssetRef
			if err := rows.Scan(&ref.ID, &ref.Name, &ref.SetName); err != nil {
				rows.Close()
				respondInternalError(w, r, err)
				return
			}
			options = append(options, ref)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
	}
	respondJSONOK(w, options)
}

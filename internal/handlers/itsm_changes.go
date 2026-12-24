// ITSM change management (phase 4): change requests with implementation
// windows, risk / impact / ownership and CI links, protected change windows,
// the month change calendar, and the availability / change-success KPIs.
//
// The approval lifecycle rides the shared workflow engine: the built-in
// itsm-change-management workflow is seeded into the workflow tables by the
// database layer and stays editable through /admin/workflows. Every handler
// here validates transitions against workflow_transitions of the change's own
// workflow — no edge is hardcoded — and applies the outcome rule when a
// change reaches "completed" (from implementing = success, from rolled_back =
// failed).
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"windshift/internal/logger"
	"windshift/internal/models"
	"windshift/internal/restapi"
)

// itsmChangeRecurrenceRe validates itsm_change_windows.recurrence.
var itsmChangeRecurrenceRe = regexp.MustCompile(`^(DAILY|WEEKLY:(MON|TUE|WED|THU|FRI|SAT|SUN)(,(MON|TUE|WED|THU|FRI|SAT|SUN))*|MONTHLY:([1-9]|[12][0-9]|3[01]))$`)

// itsmWeekdayCodes maps the recurrence DOW codes to time.Weekday.
var itsmWeekdayCodes = map[string]time.Weekday{
	"MON": time.Monday, "TUE": time.Tuesday, "WED": time.Wednesday,
	"THU": time.Thursday, "FRI": time.Friday, "SAT": time.Saturday, "SUN": time.Sunday,
}

// Enum whitelists mirroring the schema CHECK constraints.
var (
	itsmChangeTypeValues   = []string{models.ITSMChangeTypeStandard, models.ITSMChangeTypeNormal, models.ITSMChangeTypeEmergency}
	itsmChangeRiskValues   = []string{models.ITSMChangeRiskLow, models.ITSMChangeRiskMedium, models.ITSMChangeRiskHigh}
	itsmChangeImpactValues = []string{
		models.ITSMChangeImpactNone, models.ITSMChangeImpactDegraded,
		models.ITSMChangeImpactPartialOutage, models.ITSMChangeImpactFullOutage,
	}
	itsmChangeWindowKindValues = []string{
		models.ITSMChangeWindowKindMaintenance, models.ITSMChangeWindowKindBlackout,
		models.ITSMChangeWindowKindFreeze, models.ITSMChangeWindowKindBusinessEvent,
		models.ITSMChangeWindowKindVendorMaintenance, models.ITSMChangeWindowKindOutage,
	}
)

// itsmChangeColumns / itsmChangeJoins build the change SELECT with joined
// display names (owner, status, status category). workflow_id is selected but
// never serialized (models.ITSMChange.WorkflowID is json:"-").
const itsmChangeColumns = `c.id, c.reference, c.title, c.description, c.change_type, c.risk, c.impact,
	c.owner_id, COALESCE(u.first_name || ' ' || u.last_name, ''),
	c.team, c.approver, c.window_start, c.window_end, c.lead_minutes, c.buffer_minutes,
	c.release_name, c.ticket_id,
	c.status_id, c.workflow_id, s.name, sc.name, c.outcome,
	c.created_at, c.updated_at`

const itsmChangeJoins = `FROM itsm_changes c
	JOIN statuses s ON s.id = c.status_id
	JOIN status_categories sc ON sc.id = s.category_id
	LEFT JOIN users u ON u.id = c.owner_id`

func scanITSMChange(row interface{ Scan(...any) error }) (*models.ITSMChange, error) {
	var c models.ITSMChange
	var ownerID sql.NullInt64
	var ticketID sql.NullInt64
	var outcome sql.NullString
	err := row.Scan(&c.ID, &c.Reference, &c.Title, &c.Description, &c.ChangeType, &c.Risk, &c.Impact,
		&ownerID, &c.OwnerName,
		&c.Team, &c.Approver, &c.WindowStart, &c.WindowEnd, &c.LeadMinutes, &c.BufferMinutes,
		&c.ReleaseName, &ticketID,
		&c.StatusID, &c.WorkflowID, &c.StatusName, &c.StatusCategoryName, &outcome,
		&c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if ownerID.Valid {
		id := int(ownerID.Int64)
		c.OwnerID = &id
	}
	if ticketID.Valid {
		id := int(ticketID.Int64)
		c.TicketID = &id
		c.TicketReference = itsmTicketReference(id)
	}
	if outcome.Valid {
		o := outcome.String
		c.Outcome = &o
	}
	return &c, nil
}

// getITSMChange loads one change with joined display names
// (sql.ErrNoRows when absent).
func (h *ITSMHandler) getITSMChange(ctx context.Context, id int) (*models.ITSMChange, error) {
	row := h.db.QueryRowContext(ctx, `SELECT `+itsmChangeColumns+` `+itsmChangeJoins+` WHERE c.id = ?`, id)
	return scanITSMChange(row)
}

// itsmChangeAssets loads the CI links of one change.
func (h *ITSMHandler) itsmChangeAssets(ctx context.Context, changeID int) ([]models.ITSMChangeAssetRef, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT a.id, a.title, COALESCE(a.asset_tag, '')
		FROM itsm_change_cis cc
		JOIN assets a ON a.id = cc.asset_id
		WHERE cc.change_id = ?
		ORDER BY a.title, a.id`, changeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	assets := []models.ITSMChangeAssetRef{}
	for rows.Next() {
		var a models.ITSMChangeAssetRef
		if err := rows.Scan(&a.ID, &a.Title, &a.AssetTag); err != nil {
			return nil, err
		}
		assets = append(assets, a)
	}
	return assets, rows.Err()
}

// itsmChangeAllowedTransitions resolves the workflow edges leaving the
// change's current status (including from-all edges), read from the change's
// own workflow so /admin/workflows edits take effect immediately.
func (h *ITSMHandler) itsmChangeAllowedTransitions(ctx context.Context, workflowID, statusID int) ([]models.ITSMChangeTransitionRef, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id, t.name
		FROM workflow_transitions wt
		JOIN statuses t ON t.id = wt.to_status_id
		WHERE wt.workflow_id = ? AND (wt.from_status_id = ? OR wt.from_all_statuses)
		ORDER BY wt.display_order, wt.id`, workflowID, statusID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	transitions := []models.ITSMChangeTransitionRef{}
	for rows.Next() {
		var t models.ITSMChangeTransitionRef
		if err := rows.Scan(&t.ToStatusID, &t.ToStatusName); err != nil {
			return nil, err
		}
		transitions = append(transitions, t)
	}
	return transitions, rows.Err()
}

// attachITSMChangeExtras fills the CI links and allowed transitions of one
// change in place.
func (h *ITSMHandler) attachITSMChangeExtras(ctx context.Context, change *models.ITSMChange) error {
	assets, err := h.itsmChangeAssets(ctx, change.ID)
	if err != nil {
		return err
	}
	change.Assets = assets
	transitions, err := h.itsmChangeAllowedTransitions(ctx, change.WorkflowID, change.StatusID)
	if err != nil {
		return err
	}
	change.AllowedTransitions = transitions
	return nil
}

// itsmQueryChanges runs the change list query (joined where clauses ANDed)
// and attaches CI links and allowed transitions to every row.
func (h *ITSMHandler) itsmQueryChanges(ctx context.Context, where []string, args []any) ([]*models.ITSMChange, error) {
	query := `SELECT ` + itsmChangeColumns + ` ` + itsmChangeJoins
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY c.window_start, c.id`
	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := []*models.ITSMChange{}
	for rows.Next() {
		c, err := scanITSMChange(rows)
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range changes {
		if err := h.attachITSMChangeExtras(ctx, c); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// itsmResolveChangeWorkflow resolves the built-in change management workflow
// and its initial status (the transition with a NULL from_status_id that is
// not a from-all edge). Both are 0 when the workflow is missing / has no
// initial status — the callers report a clear 400 in that case.
func (h *ITSMHandler) itsmResolveChangeWorkflow(ctx context.Context) (workflowID, statusID int, err error) {
	err = h.db.QueryRowContext(ctx, `SELECT id FROM workflows WHERE builtin_key = ?`,
		models.ITSMChangeWorkflowBuiltinKey).Scan(&workflowID)
	if isNotFound(err) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	err = h.db.QueryRowContext(ctx, `
		SELECT to_status_id FROM workflow_transitions
		WHERE workflow_id = ? AND from_status_id IS NULL AND NOT from_all_statuses
		ORDER BY display_order, id LIMIT 1`, workflowID).Scan(&statusID)
	if isNotFound(err) {
		return workflowID, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return workflowID, statusID, nil
}

// itsmChangeIn reports whether v is one of the whitelisted enum values.
func itsmChangeIn(values []string, v string) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

// itsmChangeIntOr applies the create-time default when the client omitted an
// optional integer field.
func itsmChangeIntOr(v *int, def int) int {
	if v == nil {
		return def
	}
	return *v
}

// itsmParseFlexibleTime parses a client timestamp: RFC3339 (the API
// convention) plus the common date / naive datetime forms UIs emit.
func itsmParseFlexibleTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %q", s)
}

// itsmChangeInput is the shared create/update body for changes.
type itsmChangeInput struct {
	Title         string `json:"title"`
	Description   string `json:"description"`
	ChangeType    string `json:"change_type"`
	Risk          string `json:"risk"`
	Impact        string `json:"impact"`
	OwnerID       *int   `json:"owner_id"`
	Team          string `json:"team"`
	Approver      string `json:"approver"`
	WindowStart   string `json:"window_start"`
	WindowEnd     string `json:"window_end"`
	LeadMinutes   *int   `json:"lead_minutes"`
	BufferMinutes *int   `json:"buffer_minutes"`
	ReleaseName   string `json:"release_name"`
	TicketID      *int   `json:"ticket_id"`
	AssetIDs      []int  `json:"asset_ids"`
}

// itsmValidateChangeInput validates the shared change body and returns the
// parsed implementation window. The error string is empty when valid.
func itsmValidateChangeInput(in *itsmChangeInput) (time.Time, time.Time, string) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return time.Time{}, time.Time{}, "title is required"
	}
	if !itsmChangeIn(itsmChangeTypeValues, in.ChangeType) {
		return time.Time{}, time.Time{}, "change_type must be one of standard, normal, emergency"
	}
	if !itsmChangeIn(itsmChangeRiskValues, in.Risk) {
		return time.Time{}, time.Time{}, "risk must be one of low, medium, high"
	}
	if !itsmChangeIn(itsmChangeImpactValues, in.Impact) {
		return time.Time{}, time.Time{}, "impact must be one of none, degraded, partial_outage, full_outage"
	}
	starts, err := itsmParseFlexibleTime(in.WindowStart)
	if err != nil {
		return time.Time{}, time.Time{}, "window_start must be a valid timestamp"
	}
	ends, err := itsmParseFlexibleTime(in.WindowEnd)
	if err != nil {
		return time.Time{}, time.Time{}, "window_end must be a valid timestamp"
	}
	if ends.Before(starts) {
		return time.Time{}, time.Time{}, "window_end must not be before window_start"
	}
	if in.LeadMinutes != nil && *in.LeadMinutes < 0 {
		return time.Time{}, time.Time{}, "lead_minutes must be zero or positive"
	}
	if in.BufferMinutes != nil && *in.BufferMinutes < 0 {
		return time.Time{}, time.Time{}, "buffer_minutes must be zero or positive"
	}
	return starts, ends, ""
}

// itsmValidateChangeRefs checks the optional owner / ticket / CI references
// and normalizes them in place: non-positive ids become nil (cleared),
// positive ids must reference existing rows, and asset ids are deduped.
func (h *ITSMHandler) itsmValidateChangeRefs(ctx context.Context, in *itsmChangeInput) (string, error) {
	if in.OwnerID != nil && *in.OwnerID <= 0 {
		in.OwnerID = nil
	}
	if in.TicketID != nil && *in.TicketID <= 0 {
		in.TicketID = nil
	}
	if in.OwnerID != nil {
		exists, err := h.itsmUserExists(ctx, *in.OwnerID)
		if err != nil {
			return "", err
		}
		if !exists {
			return "owner_id does not reference an existing user", nil
		}
	}
	if in.TicketID != nil {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM itsm_tickets WHERE id = ?)`, *in.TicketID).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return "ticket_id does not reference an existing ticket", nil
		}
	}
	seen := map[int]bool{}
	ids := make([]int, 0, len(in.AssetIDs))
	for _, id := range in.AssetIDs {
		if id <= 0 {
			return "asset_ids must contain positive integers only", nil
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	in.AssetIDs = ids
	if len(ids) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		var found int
		if err := h.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT id) FROM assets WHERE id IN (`+placeholders+`)`, args...).Scan(&found); err != nil {
			return "", err
		}
		if found != len(ids) {
			return "asset_ids contains unknown configuration items", nil
		}
	}
	return "", nil
}

// ---------------------------------------------------------------------------
// Changes
// ---------------------------------------------------------------------------

// ListChanges returns change requests with joined display names, CI links and
// allowed transitions. Query params: from, to (YYYY-MM-DD, overlapping the
// implementation window), type (change_type), status (status builtin_key or
// name), q (title / reference / description substring). No pagination.
func (h *ITSMHandler) ListChanges(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()

	var where []string
	var args []any
	if raw := q.Get("from"); raw != "" {
		from, err := itsmChangeParseDay(raw)
		if err != nil {
			respondBadRequest(w, r, "from must be a date in YYYY-MM-DD format")
			return
		}
		where = append(where, "c.window_end >= ?")
		args = append(args, from)
	}
	if raw := q.Get("to"); raw != "" {
		to, err := itsmChangeParseDay(raw)
		if err != nil {
			respondBadRequest(w, r, "to must be a date in YYYY-MM-DD format")
			return
		}
		where = append(where, "c.window_start < ?")
		args = append(args, to.AddDate(0, 0, 1))
	}
	if typ := q.Get("type"); typ != "" {
		if !itsmChangeIn(itsmChangeTypeValues, typ) {
			respondBadRequest(w, r, "type must be one of standard, normal, emergency")
			return
		}
		where = append(where, "c.change_type = ?")
		args = append(args, typ)
	}
	if status := q.Get("status"); status != "" {
		where = append(where, "(s.builtin_key = ? OR s.name = ?)")
		args = append(args, status, status)
	}
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		like := "%" + term + "%"
		where = append(where, "(c.title LIKE ? OR c.reference LIKE ? OR c.description LIKE ?)")
		args = append(args, like, like, like)
	}

	changes, err := h.itsmQueryChanges(ctx, where, args)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, changes)
}

// itsmChangeParseDay parses a YYYY-MM-DD date parameter.
func itsmChangeParseDay(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// CreateChange files a new change request. The initial status is resolved
// from the seeded workflow's NULL-from transition (never client-supplied);
// reference is derived from the new id (CHG-%05d); CI links are validated
// before the transaction opens.
func (h *ITSMHandler) CreateChange(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var in itsmChangeInput
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	starts, ends, msg := itsmValidateChangeInput(&in)
	if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}
	if msg, err := h.itsmValidateChangeRefs(ctx, &in); err != nil {
		respondInternalError(w, r, err)
		return
	} else if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}

	workflowID, statusID, err := h.itsmResolveChangeWorkflow(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if workflowID == 0 {
		respondBadRequest(w, r, "the change management workflow is not configured")
		return
	}
	if statusID == 0 {
		respondBadRequest(w, r, "the change management workflow has no initial status")
		return
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		respondInternalError(w, r, fmt.Errorf("begin change transaction: %w", err))
		return
	}
	var nextID int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) + 1 FROM itsm_changes`).Scan(&nextID); err != nil {
		_ = tx.Rollback()
		respondInternalError(w, r, err)
		return
	}
	reference := fmt.Sprintf("CHG-%05d", nextID)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO itsm_changes (reference, title, description, change_type, risk, impact, owner_id, team, approver,
			window_start, window_end, lead_minutes, buffer_minutes, release_name, ticket_id, workflow_id, status_id, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		reference, in.Title, strings.TrimSpace(in.Description), in.ChangeType, in.Risk, in.Impact,
		nullInt(in.OwnerID), strings.TrimSpace(in.Team), strings.TrimSpace(in.Approver),
		starts, ends, itsmChangeIntOr(in.LeadMinutes, 0), itsmChangeIntOr(in.BufferMinutes, 0),
		strings.TrimSpace(in.ReleaseName), nullInt(in.TicketID), workflowID, statusID, user.ID)
	if err != nil {
		_ = tx.Rollback()
		respondInternalError(w, r, err)
		return
	}
	newID, _ := res.LastInsertId()
	id := int(newID)
	for _, assetID := range in.AssetIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO itsm_change_cis (change_id, asset_id) VALUES (?, ?)`, id, assetID); err != nil {
			_ = tx.Rollback()
			respondInternalError(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	logAuditWithDetails(h.db, r, user, logger.ActionITSMChangeCreate, logger.ResourceITSMChange, &id, in.Title, map[string]any{
		"reference":   reference,
		"change_type": in.ChangeType,
		"risk":        in.Risk,
		"impact":      in.Impact,
	})
	respondJSONCreated(w, map[string]any{"id": id, "reference": reference})
}

// GetChange returns one change with joined display names, CI links and
// allowed transitions.
func (h *ITSMHandler) GetChange(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	change, err := h.getITSMChange(ctx, id)
	if isNotFound(err) {
		respondNotFound(w, r, "Change")
		return
	}
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.attachITSMChangeExtras(ctx, change); err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, change)
}

// UpdateChange replaces the editable fields of a change (same body as
// create) and rewrites its CI links. Status and workflow are server-managed:
// move a change through TransitionChange instead.
func (h *ITSMHandler) UpdateChange(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	existing, err := h.getITSMChange(ctx, id)
	if isNotFound(err) {
		respondNotFound(w, r, "Change")
		return
	}
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	var in itsmChangeInput
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	starts, ends, msg := itsmValidateChangeInput(&in)
	if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}
	if msg, err := h.itsmValidateChangeRefs(ctx, &in); err != nil {
		respondInternalError(w, r, err)
		return
	} else if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		respondInternalError(w, r, fmt.Errorf("begin change transaction: %w", err))
		return
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE itsm_changes SET
			title = ?, description = ?, change_type = ?, risk = ?, impact = ?, owner_id = ?,
			team = ?, approver = ?, window_start = ?, window_end = ?, lead_minutes = ?,
			buffer_minutes = ?, release_name = ?, ticket_id = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		in.Title, strings.TrimSpace(in.Description), in.ChangeType, in.Risk, in.Impact, nullInt(in.OwnerID),
		strings.TrimSpace(in.Team), strings.TrimSpace(in.Approver), starts, ends,
		itsmChangeIntOr(in.LeadMinutes, 0), itsmChangeIntOr(in.BufferMinutes, 0),
		strings.TrimSpace(in.ReleaseName), nullInt(in.TicketID), id); err != nil {
		_ = tx.Rollback()
		respondInternalError(w, r, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM itsm_change_cis WHERE change_id = ?`, id); err != nil {
		_ = tx.Rollback()
		respondInternalError(w, r, err)
		return
	}
	for _, assetID := range in.AssetIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO itsm_change_cis (change_id, asset_id) VALUES (?, ?)`, id, assetID); err != nil {
			_ = tx.Rollback()
			respondInternalError(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	logAuditWithDetails(h.db, r, user, logger.ActionITSMChangeUpdate, logger.ResourceITSMChange, &id, in.Title, map[string]any{
		"reference":   existing.Reference,
		"change_type": in.ChangeType,
		"risk":        in.Risk,
		"impact":      in.Impact,
	})
	updated, err := h.getITSMChange(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.attachITSMChangeExtras(ctx, updated); err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, updated)
}

// DeleteChange removes a change; its CI links cascade and protected windows
// pinned to it keep their row with change_id cleared (SET NULL).
func (h *ITSMHandler) DeleteChange(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	var reference string
	if err := h.db.QueryRowContext(ctx, `SELECT reference FROM itsm_changes WHERE id = ?`, id).Scan(&reference); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Change")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_changes WHERE id = ?`, id); err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMChangeDelete, logger.ResourceITSMChange, &id, reference, map[string]any{
		"reference": reference,
	})
	w.WriteHeader(http.StatusNoContent)
}

// TransitionChange applies one workflow edge to a change. The edge must
// exist in the change's own workflow_transitions (400 with the allowed list
// otherwise). Reaching "completed" records the outcome: success from
// implementing, failed from rolled_back.
func (h *ITSMHandler) TransitionChange(w http.ResponseWriter, r *http.Request) {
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
		ToStatusID int `json:"to_status_id"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	if in.ToStatusID <= 0 {
		respondBadRequest(w, r, "to_status_id is required")
		return
	}

	var workflowID, statusID int
	var title string
	if err := h.db.QueryRowContext(ctx, `SELECT workflow_id, status_id, title FROM itsm_changes WHERE id = ?`, id).
		Scan(&workflowID, &statusID, &title); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Change")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	var targetKey string
	if err := h.db.QueryRowContext(ctx, `SELECT builtin_key FROM statuses WHERE id = ?`, in.ToStatusID).Scan(&targetKey); err != nil {
		if isNotFound(err) {
			respondBadRequest(w, r, "to_status_id does not reference an existing status")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	allowed, err := h.itsmChangeAllowedTransitions(ctx, workflowID, statusID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	allowedIDs := make(map[int]bool, len(allowed))
	for _, t := range allowed {
		allowedIDs[t.ToStatusID] = true
	}
	if !allowedIDs[in.ToStatusID] {
		restapi.RespondError(w, r, restapi.NewAPIError(http.StatusBadRequest, restapi.ErrCodeInvalidInput,
			"that transition is not allowed by the change workflow").
			WithDetails(map[string]any{"allowed_transitions": allowed}))
		return
	}

	// Outcome rule: reaching "completed" records success from implementing,
	// failure from rolled_back. Any other edge leaves the stored outcome
	// untouched (COALESCE keeps the current value when nil is passed).
	var outcome any
	if targetKey == models.ITSMChangeStatusCompleted {
		var fromKey string
		if err := h.db.QueryRowContext(ctx, `SELECT builtin_key FROM statuses WHERE id = ?`, statusID).Scan(&fromKey); err != nil {
			respondInternalError(w, r, err)
			return
		}
		switch fromKey {
		case models.ITSMChangeStatusImplementing:
			outcome = models.ITSMChangeOutcomeSuccess
		case models.ITSMChangeStatusRolledBack:
			outcome = models.ITSMChangeOutcomeFailed
		}
	}

	if _, err := h.db.ExecContext(ctx, `
		UPDATE itsm_changes SET status_id = ?, outcome = COALESCE(?, outcome), updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`, in.ToStatusID, outcome, id); err != nil {
		respondInternalError(w, r, err)
		return
	}

	updated, err := h.getITSMChange(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.attachITSMChangeExtras(ctx, updated); err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMChangeTransition, logger.ResourceITSMChange, &id, updated.Title, map[string]any{
		"from_status_id": statusID,
		"to_status_id":   in.ToStatusID,
	})
	respondJSONOK(w, updated)
}

// ---------------------------------------------------------------------------
// Change calendar
// ---------------------------------------------------------------------------

// ChangeCalendar returns the month change calendar for a YYYY-MM-DD range:
// changes whose implementation window overlaps the range, protected windows
// expanded server-side into their occurrences in the range, and open /
// in-progress high-priority tickets created in the range as incidents.
func (h *ITSMHandler) ChangeCalendar(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	fromRaw, toRaw := q.Get("from"), q.Get("to")
	if fromRaw == "" || toRaw == "" {
		respondBadRequest(w, r, "from and to query params are required (YYYY-MM-DD)")
		return
	}
	from, err := itsmChangeParseDay(fromRaw)
	if err != nil {
		respondBadRequest(w, r, "from must be a date in YYYY-MM-DD format")
		return
	}
	to, err := itsmChangeParseDay(toRaw)
	if err != nil {
		respondBadRequest(w, r, "to must be a date in YYYY-MM-DD format")
		return
	}
	toEnd := to.AddDate(0, 0, 1) // exclusive upper bound

	changes, err := h.itsmQueryChanges(ctx,
		[]string{"c.window_end >= ?", "c.window_start < ?", "COALESCE(s.builtin_key, '') <> 'itsm-chg-rejected'"},
		[]any{from, toEnd})
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	calendarChanges := make([]models.ITSMChange, 0, len(changes))
	for _, c := range changes {
		calendarChanges = append(calendarChanges, *c)
	}

	windowRows, err := h.db.QueryContext(ctx, `SELECT `+itsmChangeWindowColumns+` FROM itsm_change_windows w ORDER BY w.starts_at, w.id`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	windows := []models.ITSMChangeWindow{}
	for windowRows.Next() {
		win, err := scanITSMChangeWindow(windowRows)
		if err != nil {
			windowRows.Close()
			respondInternalError(w, r, err)
			return
		}
		windows = append(windows, itsmExpandWindowOccurrences(*win, from, toEnd)...)
	}
	if err := windowRows.Err(); err != nil {
		windowRows.Close()
		respondInternalError(w, r, err)
		return
	}
	windowRows.Close()

	incidentRows, err := h.db.QueryContext(ctx, `
		SELECT id, title, priority, status FROM itsm_tickets
		WHERE status IN ('open', 'in_progress') AND priority = 'high' AND created_at < ?
		ORDER BY id`, toEnd)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer incidentRows.Close()
	incidents := []models.ITSMChangeIncident{}
	for incidentRows.Next() {
		var inc models.ITSMChangeIncident
		if err := incidentRows.Scan(&inc.ID, &inc.Title, &inc.Priority, &inc.Status); err != nil {
			respondInternalError(w, r, err)
			return
		}
		inc.Reference = itsmTicketReference(inc.ID)
		incidents = append(incidents, inc)
	}
	if err := incidentRows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	respondJSONOK(w, models.ITSMChangeCalendar{
		Changes:   calendarChanges,
		Windows:   windows,
		Incidents: incidents,
	})
}

// itsmExpandWindowOccurrences expands a protected window into the occurrences
// overlapping [from, toEnd) (toEnd exclusive), preserving each occurrence's
// duration. One-off windows yield at most the base occurrence; recurring
// windows (DAILY / WEEKLY:DOW[,DOW] / MONTHLY:DD) are expanded here. Iteration
// caps keep a pathological anchor far in the past bounded.
func itsmExpandWindowOccurrences(win models.ITSMChangeWindow, from, toEnd time.Time) []models.ITSMChangeWindow {
	// Weekday / month-day matching happens in the server's local time: a
	// WEEKLY:FRI window must recur on the operator's Friday even when the
	// stored instants serialise as UTC (Z suffix).
	loc := time.Local
	dur := win.EndsAt.Sub(win.StartsAt)
	if dur < 0 {
		dur = 0
	}
	overlaps := func(s time.Time) bool {
		return s.Before(toEnd) && !s.Add(dur).Before(from)
	}
	occurrence := func(start time.Time) models.ITSMChangeWindow {
		out := win
		out.StartsAt = start
		out.EndsAt = start.Add(dur)
		return out
	}

	if win.Recurrence == nil || *win.Recurrence == "" {
		if overlaps(win.StartsAt) {
			return []models.ITSMChangeWindow{win}
		}
		return nil
	}

	const maxIterations = 2000
	const maxOccurrences = 1000
	var out []models.ITSMChangeWindow
	rec := *win.Recurrence
	switch {
	case rec == "DAILY":
		anchor := win.StartsAt.In(loc)
		for i := range maxIterations {
			s := anchor.AddDate(0, 0, i)
			if !s.Before(toEnd) {
				break
			}
			if overlaps(s) {
				out = append(out, occurrence(s))
				if len(out) >= maxOccurrences {
					break
				}
			}
		}
	case strings.HasPrefix(rec, "WEEKLY:"):
		days := map[time.Weekday]bool{}
		for _, code := range strings.Split(strings.TrimPrefix(rec, "WEEKLY:"), ",") {
			if wd, ok := itsmWeekdayCodes[code]; ok {
				days[wd] = true
			}
		}
		anchor := win.StartsAt.In(loc)
		for i := range maxIterations {
			s := anchor.AddDate(0, 0, i)
			if !s.Before(toEnd) {
				break
			}
			if !days[s.Weekday()] {
				continue
			}
			if overlaps(s) {
				out = append(out, occurrence(s))
				if len(out) >= maxOccurrences {
					break
				}
			}
		}
	default: // MONTHLY:DD
		monthDay, err := strconv.Atoi(strings.TrimPrefix(rec, "MONTHLY:"))
		if err != nil || monthDay < 1 || monthDay > 31 {
			return nil
		}
		anchor := win.StartsAt.In(loc)
		for i := range 240 {
			y, m, _ := anchor.AddDate(0, i, 0).Date()
			s := time.Date(y, m, monthDay,
				anchor.Hour(), anchor.Minute(), anchor.Second(), anchor.Nanosecond(),
				loc)
			if s.Day() != monthDay {
				continue // month shorter than DD: no occurrence that month
			}
			if !s.Before(toEnd) {
				break
			}
			if overlaps(s) {
				out = append(out, occurrence(s))
				if len(out) >= maxOccurrences {
					break
				}
			}
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Change metrics
// ---------------------------------------------------------------------------

// ChangeMetrics returns the module KPIs. Availability = 100 when no CI is
// linked; otherwise 100 * (1 - downtime / (tracked CIs * days * 24)) clamped
// to [0, 100], where downtime is the sum of overlap([now-days, now], window)
// over outage-impact changes in an implementation-side status. Success rate is
// success / (success + failed) * 100 over recorded outcomes, nil when none.
func (h *ITSMHandler) ChangeMetrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()
	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			respondBadRequest(w, r, "days must be a positive integer")
			return
		}
		days = n
	}
	now := time.Now().UTC()
	rangeStart := now.AddDate(0, 0, -days)

	metrics := models.ITSMChangeMetrics{}

	outcomeRows, err := h.db.QueryContext(ctx,
		`SELECT outcome, COUNT(*) FROM itsm_changes WHERE outcome IN (?, ?) GROUP BY outcome`,
		models.ITSMChangeOutcomeSuccess, models.ITSMChangeOutcomeFailed)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	var successCount, failedCount int
	for outcomeRows.Next() {
		var outcome string
		var n int
		if err := outcomeRows.Scan(&outcome, &n); err != nil {
			outcomeRows.Close()
			respondInternalError(w, r, err)
			return
		}
		switch outcome {
		case models.ITSMChangeOutcomeSuccess:
			successCount = n
		case models.ITSMChangeOutcomeFailed:
			failedCount = n
		}
	}
	if err := outcomeRows.Err(); err != nil {
		outcomeRows.Close()
		respondInternalError(w, r, err)
		return
	}
	outcomeRows.Close()
	if successCount+failedCount > 0 {
		rate := math.Round(float64(successCount)/float64(successCount+failedCount)*10000) / 100
		metrics.SuccessRatePct = &rate
	}

	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM itsm_changes`).Scan(&metrics.TotalChanges); err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM itsm_changes c JOIN statuses s ON s.id = c.status_id
		WHERE s.builtin_key = ?`, models.ITSMChangeStatusScheduled).Scan(&metrics.ScheduledChanges); err != nil {
		respondInternalError(w, r, err)
		return
	}
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT asset_id) FROM itsm_change_cis`).Scan(&metrics.TrackedCICount); err != nil {
		respondInternalError(w, r, err)
		return
	}

	downageRows, err := h.db.QueryContext(ctx, `
		SELECT c.window_start, c.window_end FROM itsm_changes c
		JOIN statuses s ON s.id = c.status_id
		WHERE c.impact IN (?, ?) AND s.builtin_key IN (?, ?, ?)`,
		models.ITSMChangeImpactPartialOutage, models.ITSMChangeImpactFullOutage,
		models.ITSMChangeStatusImplementing, models.ITSMChangeStatusCompleted, models.ITSMChangeStatusRolledBack)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	var downtimeHours float64
	for downageRows.Next() {
		var windowStart, windowEnd time.Time
		if err := downageRows.Scan(&windowStart, &windowEnd); err != nil {
			downageRows.Close()
			respondInternalError(w, r, err)
			return
		}
		start := windowStart
		if start.Before(rangeStart) {
			start = rangeStart
		}
		end := windowEnd
		if end.After(now) {
			end = now
		}
		if end.After(start) {
			downtimeHours += end.Sub(start).Hours()
		}
	}
	if err := downageRows.Err(); err != nil {
		downageRows.Close()
		respondInternalError(w, r, err)
		return
	}
	downageRows.Close()
	metrics.InWindowOutageHours = math.Round(downtimeHours*100) / 100

	metrics.AvailabilityPct = 100
	if metrics.TrackedCICount > 0 {
		denominator := float64(metrics.TrackedCICount) * float64(days) * 24
		availability := 100 * (1 - downtimeHours/denominator)
		if availability < 0 {
			availability = 0
		}
		if availability > 100 {
			availability = 100
		}
		metrics.AvailabilityPct = math.Round(availability*100) / 100
	}

	respondJSONOK(w, metrics)
}

// ---------------------------------------------------------------------------
// Protected windows
// ---------------------------------------------------------------------------

const itsmChangeWindowColumns = `w.id, w.name, w.kind, w.starts_at, w.ends_at, w.recurrence, w.change_id,
	w.description, w.created_by, w.created_at, w.updated_at`

func scanITSMChangeWindow(row interface{ Scan(...any) error }) (*models.ITSMChangeWindow, error) {
	var win models.ITSMChangeWindow
	var recurrence sql.NullString
	var changeID sql.NullInt64
	var createdBy sql.NullInt64
	err := row.Scan(&win.ID, &win.Name, &win.Kind, &win.StartsAt, &win.EndsAt, &recurrence, &changeID,
		&win.Description, &createdBy, &win.CreatedAt, &win.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if recurrence.Valid {
		rec := recurrence.String
		win.Recurrence = &rec
	}
	if changeID.Valid {
		id := int(changeID.Int64)
		win.ChangeID = &id
	}
	if createdBy.Valid {
		id := int(createdBy.Int64)
		win.CreatedBy = &id
	}
	return &win, nil
}

// getITSMChangeWindow loads one protected window (sql.ErrNoRows when absent).
func (h *ITSMHandler) getITSMChangeWindow(ctx context.Context, id int) (*models.ITSMChangeWindow, error) {
	row := h.db.QueryRowContext(ctx, `SELECT `+itsmChangeWindowColumns+` FROM itsm_change_windows w WHERE w.id = ?`, id)
	return scanITSMChangeWindow(row)
}

// itsmChangeWindowInput is the shared create/update body for protected
// windows.
type itsmChangeWindowInput struct {
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	StartsAt    string  `json:"starts_at"`
	EndsAt      string  `json:"ends_at"`
	Recurrence  *string `json:"recurrence"`
	ChangeID    *int    `json:"change_id"`
	Description string  `json:"description"`
}

// itsmValidateChangeWindowInput validates a window body and returns the
// parsed timestamps. The error string is empty when valid.
func itsmValidateChangeWindowInput(in *itsmChangeWindowInput) (time.Time, time.Time, string) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return time.Time{}, time.Time{}, "name is required"
	}
	if !itsmChangeIn(itsmChangeWindowKindValues, in.Kind) {
		return time.Time{}, time.Time{}, "kind must be one of maintenance, blackout, freeze, business_event, vendor_maintenance, outage"
	}
	starts, err := itsmParseFlexibleTime(in.StartsAt)
	if err != nil {
		return time.Time{}, time.Time{}, "starts_at must be a valid timestamp"
	}
	ends, err := itsmParseFlexibleTime(in.EndsAt)
	if err != nil {
		return time.Time{}, time.Time{}, "ends_at must be a valid timestamp"
	}
	if ends.Before(starts) {
		return time.Time{}, time.Time{}, "ends_at must not be before starts_at"
	}
	if in.Recurrence != nil {
		rec := strings.TrimSpace(*in.Recurrence)
		if rec == "" {
			in.Recurrence = nil
		} else if !itsmChangeRecurrenceRe.MatchString(rec) {
			return time.Time{}, time.Time{}, "recurrence must be DAILY, WEEKLY:DOW[,DOW], or MONTHLY:DD"
		} else {
			*in.Recurrence = rec
		}
	}
	return starts, ends, ""
}

// ListChangeWindows returns all protected windows, oldest first.
func (h *ITSMHandler) ListChangeWindows(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()
	rows, err := h.db.QueryContext(ctx, `SELECT `+itsmChangeWindowColumns+` FROM itsm_change_windows w ORDER BY w.starts_at, w.id`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()
	windows := []models.ITSMChangeWindow{}
	for rows.Next() {
		win, err := scanITSMChangeWindow(rows)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		windows = append(windows, *win)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, windows)
}

// CreateChangeWindow adds a protected window. recurrence (optional) must
// match the DAILY / WEEKLY:DOW / MONTHLY:DD grammar; change_id (optional)
// must reference an existing change.
func (h *ITSMHandler) CreateChangeWindow(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var in itsmChangeWindowInput
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	starts, ends, msg := itsmValidateChangeWindowInput(&in)
	if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}
	var changeID any
	if in.ChangeID != nil && *in.ChangeID > 0 {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM itsm_changes WHERE id = ?)`, *in.ChangeID).Scan(&exists); err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "change_id does not reference an existing change")
			return
		}
		changeID = *in.ChangeID
	} else {
		in.ChangeID = nil
	}

	res, err := h.db.ExecContext(ctx, `
		INSERT INTO itsm_change_windows (name, kind, starts_at, ends_at, recurrence, change_id, description, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.Kind, starts, ends, in.Recurrence, changeID, strings.TrimSpace(in.Description), user.ID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	newID, _ := res.LastInsertId()
	win, err := h.getITSMChangeWindow(ctx, int(newID))
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONCreated(w, win)
}

// UpdateChangeWindow replaces a protected window (same body as create).
func (h *ITSMHandler) UpdateChangeWindow(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	if _, err := h.getITSMChangeWindow(ctx, id); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Change window")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	var in itsmChangeWindowInput
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}
	starts, ends, msg := itsmValidateChangeWindowInput(&in)
	if msg != "" {
		respondBadRequest(w, r, msg)
		return
	}
	var changeID any
	if in.ChangeID != nil && *in.ChangeID > 0 {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM itsm_changes WHERE id = ?)`, *in.ChangeID).Scan(&exists); err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "change_id does not reference an existing change")
			return
		}
		changeID = *in.ChangeID
	} else {
		in.ChangeID = nil
	}

	if _, err := h.db.ExecContext(ctx, `
		UPDATE itsm_change_windows SET
			name = ?, kind = ?, starts_at = ?, ends_at = ?, recurrence = ?, change_id = ?,
			description = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		in.Name, in.Kind, starts, ends, in.Recurrence, changeID, strings.TrimSpace(in.Description), id); err != nil {
		respondInternalError(w, r, err)
		return
	}
	win, err := h.getITSMChangeWindow(ctx, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, win)
}

// DeleteChangeWindow removes a protected window; changes pinned to it keep
// their row with change_id cleared (SET NULL).
func (h *ITSMHandler) DeleteChangeWindow(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	if _, err := h.getITSMChangeWindow(ctx, id); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Change window")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	if _, err := h.db.ExecContext(ctx, `DELETE FROM itsm_change_windows WHERE id = ?`, id); err != nil {
		respondInternalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

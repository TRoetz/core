package handlers

// ITSM phase 2: public intake, module configuration, and AI triage.
//
// The public intake endpoints (GET /itsm/public/config, POST
// /itsm/public/tickets) are unauthenticated and rate-limited at the route
// level like the SMS grievance intake. Configuration (GET/PUT /itsm/config),
// the triage queue (GET /itsm/triage), and triage execution (POST
// /itsm/tickets/{id}/triage) are gated by itsm.view / itsm.manage at the
// route level. Triage runs the shared llmFeatureResolver ("itsm_triage"
// feature) and can relay each verdict to an external StepFlowBuilder webhook
// (itsm.stepflow_url). Settings live in system_settings under category
// 'itsm'; the StepFlow token is write-only (never serialized).

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"windshift/internal/llm"
	"windshift/internal/logger"
	"windshift/internal/models"
)

// itsmTriageFeatureKey is the LLM feature key for triage completions.
const itsmTriageFeatureKey = "itsm_triage"

// SetLLMManager wires the LLM connection manager for AI triage. Without it
// (or without a connection resolving for the feature), POST
// /itsm/tickets/{id}/triage answers 503 and the poller skips its passes.
func (h *ITSMHandler) SetLLMManager(m llmFeatureResolver) { h.llmManager = m }

// system_settings keys for the ITSM module (all category 'itsm', seeded by
// the schema files and the 20261224_itsm_public_intake migration).
const (
	itsmSettingPublicEnabled   = "itsm.public_enabled"
	itsmSettingAITriageEnabled = "itsm.ai_triage_enabled"
	itsmSettingAITriagePrompt  = "itsm.ai_triage_prompt"
	itsmSettingStepflowURL     = "itsm.stepflow_url"
	itsmSettingStepflowToken   = "itsm.stepflow_token"
	itsmSettingBacklogEnabled  = "itsm.backlog_assignment_enabled"

	// Notification channels (phase 6). The webhook URLs are secrets: stored
	// here but never serialized by GET /itsm/config.
	itsmSettingNotifyEmailEnabled = "itsm.notify_email_enabled"
	itsmSettingNotifyTeamsEnabled = "itsm.notify_teams_enabled"
	itsmSettingNotifyTeamsWebhook = "itsm.notify_teams_webhook"
	itsmSettingNotifySlackEnabled = "itsm.notify_slack_enabled"
	itsmSettingNotifySlackWebhook = "itsm.notify_slack_webhook"
)

// itsmTicketReference renders the human-facing ticket reference. Same format
// the frontend derives client-side (ITSM-00042).
func itsmTicketReference(id int) string {
	return fmt.Sprintf("ITSM-%05d", id)
}

// itsmPublicEmailRe is a deliberately lenient email shape check for the
// public intake form (not a deliverability guarantee).
var itsmPublicEmailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

const (
	itsmPublicTitleMaxLen = 200
	itsmStepflowTimeout   = 10 * time.Second
	itsmTriageErrorMaxLen = 500
)

// ---------------------------------------------------------------------------
// Triage state
// ---------------------------------------------------------------------------

// Ticket triage lifecycle states (itsm_tickets.triage_state).
var itsmTriageStates = []string{"none", "pending", "triaged", "failed"}

func itsmValidTriageState(s string) bool {
	for _, v := range itsmTriageStates {
		if v == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Configuration storage
// ---------------------------------------------------------------------------

// itsmGetSetting returns the stored value for key, or def when the row is
// absent or NULL.
func (h *ITSMHandler) itsmGetSetting(ctx context.Context, key, def string) (string, error) {
	var value sql.NullString
	err := h.db.QueryRowContext(ctx, `SELECT value FROM system_settings WHERE key = ?`, key).Scan(&value)
	if err != nil {
		if isNotFound(err) {
			return def, nil
		}
		return "", err
	}
	if !value.Valid {
		return def, nil
	}
	return value.String, nil
}

// itsmSetSetting upserts a module setting value. Existing rows keep their
// value_type/description (seeded); the insert path only runs for databases
// predating the seed.
func (h *ITSMHandler) itsmSetSetting(ctx context.Context, key, valueType, value string) error {
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO system_settings (key, value, value_type, description, category)
		VALUES (?, ?, ?, '', 'itsm')
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value, valueType)
	return err
}

// itsmLoadConfig reads all module settings in one query. The StepFlow token
// and the notification webhook URLs are only reported as presence flags —
// the values never leave this package except through the outbound POSTs.
func (h *ITSMHandler) itsmLoadConfig(ctx context.Context) (models.ITSMConfig, error) {
	var cfg models.ITSMConfig
	rows, err := h.db.QueryContext(ctx, `
		SELECT key, value FROM system_settings
		WHERE key IN (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		itsmSettingPublicEnabled, itsmSettingAITriageEnabled, itsmSettingAITriagePrompt,
		itsmSettingStepflowURL, itsmSettingStepflowToken, itsmSettingBacklogEnabled,
		itsmSettingNotifyEmailEnabled, itsmSettingNotifyTeamsEnabled, itsmSettingNotifyTeamsWebhook,
		itsmSettingNotifySlackEnabled, itsmSettingNotifySlackWebhook)
	if err != nil {
		return cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var value sql.NullString
		if err := rows.Scan(&key, &value); err != nil {
			return cfg, err
		}
		v := ""
		if value.Valid {
			v = value.String
		}
		switch key {
		case itsmSettingPublicEnabled:
			cfg.PublicEnabled = v == "true"
		case itsmSettingAITriageEnabled:
			cfg.AITriageEnabled = v == "true"
		case itsmSettingAITriagePrompt:
			cfg.AITriagePrompt = v
		case itsmSettingStepflowURL:
			cfg.StepflowURL = v
		case itsmSettingStepflowToken:
			cfg.StepflowTokenSet = v != ""
		case itsmSettingBacklogEnabled:
			cfg.BacklogAssignmentEnabled = v == "true"
		case itsmSettingNotifyEmailEnabled:
			cfg.NotifyEmailEnabled = v == "true"
		case itsmSettingNotifyTeamsEnabled:
			cfg.NotifyTeamsEnabled = v == "true"
		case itsmSettingNotifyTeamsWebhook:
			cfg.NotifyTeamsWebhook = v
			cfg.NotifyTeamsWebhookSet = v != ""
		case itsmSettingNotifySlackEnabled:
			cfg.NotifySlackEnabled = v == "true"
		case itsmSettingNotifySlackWebhook:
			cfg.NotifySlackWebhook = v
			cfg.NotifySlackWebhookSet = v != ""
		}
	}
	return cfg, rows.Err()
}

// ---------------------------------------------------------------------------
// Configuration endpoints
// ---------------------------------------------------------------------------

// GetConfig returns the module configuration (itsm.view at route level). The
// StepFlow webhook token is never serialized; stepflow_token_set only reports
// whether one is stored.
func (h *ITSMHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	cfg, err := h.itsmLoadConfig(r.Context())
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, cfg)
}

// UpdateConfig applies a partial configuration update (itsm.manage at route
// level, audited). Only the six whitelisted module keys are writable.
// stepflow_token: absent or empty keeps the stored secret; a non-empty token
// overwrites it; stepflow_token_clear wipes it. The audit entry records which
// keys changed — never the token value.
func (h *ITSMHandler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var in models.ITSMConfigUpdate
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}

	details := map[string]any{}
	if in.PublicEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingPublicEnabled, "boolean", itsmBoolSetting(*in.PublicEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["public_enabled"] = *in.PublicEnabled
	}
	if in.AITriageEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingAITriageEnabled, "boolean", itsmBoolSetting(*in.AITriageEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["ai_triage_enabled"] = *in.AITriageEnabled
	}
	if in.BacklogAssignmentEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingBacklogEnabled, "boolean", itsmBoolSetting(*in.BacklogAssignmentEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["backlog_assignment_enabled"] = *in.BacklogAssignmentEnabled
	}
	if in.AITriagePrompt != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingAITriagePrompt, "string", *in.AITriagePrompt); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["ai_triage_prompt"] = "set"
	}
	if in.StepflowURL != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingStepflowURL, "string", strings.TrimSpace(*in.StepflowURL)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["stepflow_url"] = "set"
	}
	switch {
	case in.StepflowTokenClear:
		if err := h.itsmSetSetting(ctx, itsmSettingStepflowToken, "string", ""); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["stepflow_token_cleared"] = true
	case in.StepflowToken != nil && *in.StepflowToken != "":
		if err := h.itsmSetSetting(ctx, itsmSettingStepflowToken, "string", *in.StepflowToken); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["stepflow_token_updated"] = true
	}
	if in.NotifyEmailEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingNotifyEmailEnabled, "boolean", itsmBoolSetting(*in.NotifyEmailEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_email_enabled"] = *in.NotifyEmailEnabled
	}
	if in.NotifyTeamsEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingNotifyTeamsEnabled, "boolean", itsmBoolSetting(*in.NotifyTeamsEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_teams_enabled"] = *in.NotifyTeamsEnabled
	}
	switch {
	case in.NotifyTeamsWebhookClr:
		if err := h.itsmSetSetting(ctx, itsmSettingNotifyTeamsWebhook, "string", ""); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_teams_webhook_cleared"] = true
	case in.NotifyTeamsWebhook != nil && *in.NotifyTeamsWebhook != "":
		if err := h.itsmSetSetting(ctx, itsmSettingNotifyTeamsWebhook, "string", strings.TrimSpace(*in.NotifyTeamsWebhook)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_teams_webhook_updated"] = true
	}
	if in.NotifySlackEnabled != nil {
		if err := h.itsmSetSetting(ctx, itsmSettingNotifySlackEnabled, "boolean", itsmBoolSetting(*in.NotifySlackEnabled)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_slack_enabled"] = *in.NotifySlackEnabled
	}
	switch {
	case in.NotifySlackWebhookClr:
		if err := h.itsmSetSetting(ctx, itsmSettingNotifySlackWebhook, "string", ""); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_slack_webhook_cleared"] = true
	case in.NotifySlackWebhook != nil && *in.NotifySlackWebhook != "":
		if err := h.itsmSetSetting(ctx, itsmSettingNotifySlackWebhook, "string", strings.TrimSpace(*in.NotifySlackWebhook)); err != nil {
			respondInternalError(w, r, err)
			return
		}
		details["notify_slack_webhook_updated"] = true
	}

	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMConfigUpdate, logger.ResourceITSMConfig, nil, "ITSM configuration", details)
	respondJSONOK(w, cfg)
}

func itsmBoolSetting(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// ---------------------------------------------------------------------------
// Public intake (unauthenticated)
// ---------------------------------------------------------------------------

// PublicConfig serves the unauthenticated public intake page. When the public
// page is disabled only {"enabled":false} is returned (no type list).
func (h *ITSMHandler) PublicConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.itsmLoadConfig(r.Context())
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if !cfg.PublicEnabled {
		respondJSONOK(w, models.ITSMPublicConfig{})
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT id, name, description, icon FROM itsm_ticket_types
		WHERE is_active = true
		ORDER BY display_order, id`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()
	types := make([]models.ITSMPublicTicketType, 0)
	for rows.Next() {
		var t models.ITSMPublicTicketType
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.Icon); err != nil {
			respondInternalError(w, r, err)
			return
		}
		types = append(types, t)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}
	// Attach the CMDB scope names per type so the public form can hint which
	// configuration items apply (names only; no IDs beyond what the scoped
	// search endpoint already exposes).
	for i := range types {
		at, ac, err := h.itsmTicketTypeAssetRefs(r.Context(), types[i].ID)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		scope := make([]string, 0, len(at)+len(ac))
		for _, ref := range at {
			scope = append(scope, ref.Name)
		}
		for _, ref := range ac {
			scope = append(scope, ref.Name)
		}
		if len(scope) > 0 {
			types[i].AssetScope = scope
		}
	}
	respondJSONOK(w, models.ITSMPublicConfig{Enabled: true, Types: types})
}

// PublicCreateTicket files a ticket from the unauthenticated public intake
// page (rate-limited at the route level). The ticket is recorded with
// created_by NULL, source 'public', triage_state 'pending', status 'open',
// and joins the AI triage queue. Returns 201 {id, reference}; 404 while the
// public page is disabled.
func (h *ITSMHandler) PublicCreateTicket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if !cfg.PublicEnabled {
		respondNotFound(w, r, "public ITSM intake")
		return
	}

	var in struct {
		Title          string `json:"title"`
		Description    string `json:"description"`
		TicketTypeID   int    `json:"ticket_type_id"`
		AssetID        int    `json:"asset_id"`
		RequesterName  string `json:"requester_name"`
		RequesterEmail string `json:"requester_email"`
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
	if len(in.Title) > itsmPublicTitleMaxLen {
		respondBadRequest(w, r, fmt.Sprintf("title must be at most %d characters", itsmPublicTitleMaxLen))
		return
	}
	if in.TicketTypeID <= 0 {
		respondBadRequest(w, r, "ticket_type_id is required")
		return
	}
	in.RequesterName = strings.TrimSpace(in.RequesterName)
	if in.RequesterName == "" {
		respondBadRequest(w, r, "requester_name is required")
		return
	}
	in.RequesterEmail = strings.TrimSpace(in.RequesterEmail)
	if in.RequesterEmail == "" {
		respondBadRequest(w, r, "requester_email is required")
		return
	}
	if !itsmPublicEmailRe.MatchString(in.RequesterEmail) {
		respondBadRequest(w, r, "requester_email is not a valid email address")
		return
	}

	// The CMDB link is optional; a positive id must reference an existing
	// asset (same contract as the staff ticket form).
	var assetID any
	if in.AssetID > 0 {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assets WHERE id = ?)`, in.AssetID).Scan(&exists); err != nil {
			respondInternalError(w, r, err)
			return
		}
		if !exists {
			respondBadRequest(w, r, "asset_id does not reference an existing configuration item")
			return
		}
		assetID = in.AssetID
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

	res, err := h.db.ExecContext(ctx, `
		INSERT INTO itsm_tickets (title, description, ticket_type_id, status, priority,
			requester_name, requester_email, asset_id, created_by, source, triage_state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, 'public', 'pending')`,
		in.Title, in.Description, in.TicketTypeID, models.ITSMTicketStatusOpen, models.ITMSPriorityMedium,
		in.RequesterName, in.RequesterEmail, assetID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	id, _ := res.LastInsertId()
	// Notify the configured channels about the new public ticket (best
	// effort; delivery failures never fail the intake).
	if ticket, terr := h.getITSMTicket(ctx, int(id)); terr == nil {
		h.itsmNotifyEvent(ctx, "created", ticket, "", "")
	}
	respondJSONCreated(w, map[string]any{
		"id":        id,
		"reference": itsmTicketReference(int(id)),
	})
}

// ---------------------------------------------------------------------------
// Triage queue
// ---------------------------------------------------------------------------

// TriageQueue returns the AI triage queue: public-source tickets with their
// triage outcome and display joins (itsm.manage at route level). ?state=
// filters to one of none|pending|triaged|failed.
func (h *ITSMHandler) TriageQueue(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()

	query := `
		SELECT t.id, t.title, tt.name, t.source, t.triage_state, t.triage_summary,
			t.triage_stepflow_status, t.triage_error,
			COALESCE(a.first_name || ' ' || a.last_name, ''), t.created_at
		FROM itsm_tickets t
		JOIN itsm_ticket_types tt ON tt.id = t.ticket_type_id
		LEFT JOIN users a ON a.id = t.assignee_id
		WHERE t.source = 'public'`
	var args []any
	if state := strings.TrimSpace(r.URL.Query().Get("state")); state != "" {
		if !itsmValidTriageState(state) {
			respondBadRequest(w, r, "state must be one of none, pending, triaged, failed")
			return
		}
		query += ` AND t.triage_state = ?`
		args = append(args, state)
	}
	query += ` ORDER BY t.created_at DESC, t.id DESC`

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()

	items := make([]models.ITSMTriageQueueItem, 0)
	for rows.Next() {
		var item models.ITSMTriageQueueItem
		if err := rows.Scan(&item.ID, &item.Title, &item.TypeName, &item.Source, &item.TriageState,
			&item.TriageSummary, &item.TriageStepflowStatus, &item.TriageError, &item.AssigneeName, &item.CreatedAt); err != nil {
			respondInternalError(w, r, err)
			return
		}
		item.Reference = itsmTicketReference(item.ID)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, items)
}

// ---------------------------------------------------------------------------
// AI triage
// ---------------------------------------------------------------------------

// RunTriage runs AI triage synchronously for one ticket (itsm.manage at route
// level, audited). Answers 503 when AI triage is disabled or no LLM connection
// resolves for the "itsm_triage" feature; LLM/parse/validation failures mark
// the ticket triage_state='failed' with triage_error set and answer 503.
func (h *ITSMHandler) RunTriage(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	ticket, err := h.getITSMTicket(ctx, id)
	if err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if !cfg.AITriageEnabled {
		respondServiceUnavailable(w, r, "AI triage is disabled. Enable it under ITSM → Configuration.")
		return
	}
	if h.llmManager == nil {
		respondServiceUnavailable(w, r, "AI triage is not configured.")
		return
	}
	extendWriteDeadline(w)
	client := requireLLMClientForFeature(w, r, h.llmManager, itsmTriageFeatureKey, 0)
	if client == nil {
		return
	}

	result, err := h.runITSMTriage(ctx, ticket, client, cfg)
	if err != nil {
		respondLLMError(w, r, err, nil)
		return
	}
	logAuditWithDetails(h.db, r, user, logger.ActionITSMTriageRun, logger.ResourceITSMTicket, &result.ID, result.Title, map[string]any{
		"ticket_type_id": result.TicketTypeID,
		"priority":       result.Priority,
		"assignee_id":    result.AssigneeID,
	})
	respondJSONOK(w, result)
}

// itsmResolveTriageClient resolves the triage LLM client for background use.
// A nil client with a nil error means "triage unavailable right now" (toggle
// off, manager unwired, or no usable connection); callers skip the pass.
func (h *ITSMHandler) itsmResolveTriageClient(ctx context.Context) (llm.Client, models.ITSMConfig, error) {
	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		return nil, cfg, err
	}
	if !cfg.AITriageEnabled || h.llmManager == nil {
		return nil, cfg, nil
	}
	client, err := h.llmManager.ResolveForFeatureWithOverride(itsmTriageFeatureKey, 0)
	if err != nil {
		return nil, cfg, err
	}
	if client == nil || !client.Available() {
		return nil, cfg, nil
	}
	return client, cfg, nil
}

// itsmActiveTypeName is one active catalogue entry offered to the triage LLM.
type itsmActiveTypeName struct {
	ID          int
	Name        string
	Description string
}

// itsmActiveTypeNames loads the active catalogue (the prompt offers these
// names and the verdict is validated against them).
func (h *ITSMHandler) itsmActiveTypeNames(ctx context.Context) ([]itsmActiveTypeName, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT id, name, description FROM itsm_ticket_types
		WHERE is_active = true
		ORDER BY display_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make([]itsmActiveTypeName, 0)
	for rows.Next() {
		var n itsmActiveTypeName
		if err := rows.Scan(&n.ID, &n.Name, &n.Description); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

// itsmMatchTypeName resolves a verdict type name against the active
// catalogue (trimmed, case-insensitive).
func itsmMatchTypeName(types []itsmActiveTypeName, name string) (int, bool) {
	trimmed := strings.TrimSpace(name)
	for _, t := range types {
		if strings.EqualFold(t.Name, trimmed) {
			return t.ID, true
		}
	}
	return 0, false
}

// itsmResolveDecisionAssignee maps a suggested username to an active
// non-agent user id. An unresolvable suggestion is ignored (the ticket keeps
// its current assignee) rather than failing the run; a query error propagates.
func (h *ITSMHandler) itsmResolveDecisionAssignee(ctx context.Context, username string) (int, bool, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return 0, false, nil
	}
	var id int
	err := h.db.QueryRowContext(ctx, `
		SELECT id FROM users
		WHERE username = ? AND COALESCE(is_active, true) = true AND COALESCE(is_agent, false) = false`,
		username).Scan(&id)
	if err != nil {
		if isNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return id, true, nil
}

// defaultITSMTriagePrompt is the system prompt used when no configured prompt
// is stored. The JSON output contract is always appended to whatever prompt
// is used.
const defaultITSMTriagePrompt = "You are an ITSM triage agent for an IT helpdesk. Classify the incoming ticket: pick exactly one of the allowed ticket types, set a priority, optionally suggest an assignee by username, and write a concise summary for the triage queue."

const itsmTriageOutputContract = `Respond with ONLY a JSON object: {"type_name": string, "priority": "low" | "medium" | "high" | "critical", "assignee_username": string (optional; omit when unsure), "summary": string}.`

// runITSMTriage executes one AI triage pass for an already-loaded ticket:
// prompt the LLM with the configured prompt plus the ticket fields and the
// allowed active type names, validate the structured verdict, apply
// type/priority/assignee, record the summary as a system comment (author
// NULL), and relay the verdict to the StepFlow webhook when configured.
//
// LLM/parse/validation failures mark the ticket triage_state='failed' with
// triage_error set and return the error. Webhook delivery failures never fail
// the triage itself: they only set triage_stepflow_status='failed' (with the
// delivery error in triage_error) while the ticket stays 'triaged'.
func (h *ITSMHandler) runITSMTriage(ctx context.Context, ticket *models.ITSMTicket, client llm.Client, cfg models.ITSMConfig) (*models.ITSMTicket, error) {
	fail := func(err error) error {
		h.markITSMTriageFailed(ctx, ticket.ID, err.Error())
		return err
	}

	typeNames, err := h.itsmActiveTypeNames(ctx)
	if err != nil {
		return nil, err // catalogue read failed; nothing was written, no need to mark failed
	}

	decision, err := h.askITSMTriageLLM(ctx, client, ticket, typeNames, cfg.AITriagePrompt)
	if err != nil {
		return nil, fail(err)
	}

	typeID, ok := itsmMatchTypeName(typeNames, decision.TypeName)
	if !ok {
		return nil, fail(fmt.Errorf("triage decision type %q does not match any active ticket type", strings.TrimSpace(decision.TypeName)))
	}
	priority := strings.ToLower(strings.TrimSpace(decision.Priority))
	if !itsmValidPriority(priority) {
		priority = models.ITMSPriorityMedium // advisory field: fall back rather than fail the run
	}
	assigneeID, hasAssignee, err := h.itsmResolveDecisionAssignee(ctx, decision.AssigneeUsername)
	if err != nil {
		return nil, fail(err)
	}
	_ = hasAssignee // assigneeID == 0 means "keep current"; the flag is implicit

	summary := strings.TrimSpace(decision.Summary)
	now := time.Now().UTC()
	// assignee_id = COALESCE(?, assignee_id): a zero (unresolved) suggestion
	// keeps the ticket's current assignee.
	if _, err := h.db.ExecContext(ctx, `
		UPDATE itsm_tickets
		SET ticket_type_id = ?, priority = ?, assignee_id = COALESCE(?, assignee_id),
			triage_state = 'triaged', triage_summary = ?, triage_at = ?, triage_error = '',
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		typeID, priority, assigneeID, summary, now, ticket.ID); err != nil {
		return nil, err
	}
	// System comment (author NULL) so the thread explains the verdict.
	if _, err := h.db.ExecContext(ctx, `
		INSERT INTO itsm_ticket_comments (ticket_id, author_id, body)
		VALUES (?, NULL, ?)`,
		ticket.ID, "[AI triage] "+summary); err != nil {
		return nil, err
	}

	// StepFlow relay: best-effort, never fails the triage.
	if cfg.StepflowURL != "" {
		token, terr := h.itsmGetSetting(ctx, itsmSettingStepflowToken, "")
		if terr != nil {
			slog.Warn("itsm triage: stepflow token read failed", "ticket_id", ticket.ID, "error", terr)
		}
		updated, uerr := h.getITSMTicket(ctx, ticket.ID)
		if uerr != nil {
			return nil, uerr
		}
		if werr := h.postITSMStepflowEvent(ctx, updated, decision, cfg.StepflowURL, token); werr != nil {
			slog.Warn("itsm triage: stepflow webhook delivery failed", "ticket_id", ticket.ID, "error", werr)
			if _, uerr := h.db.ExecContext(ctx, `
				UPDATE itsm_tickets SET triage_stepflow_status = 'failed', triage_error = ?, updated_at = CURRENT_TIMESTAMP
				WHERE id = ?`,
				"stepflow: "+werr.Error(), ticket.ID); uerr != nil {
				slog.Warn("itsm triage: failed to record webhook failure", "ticket_id", ticket.ID, "error", uerr)
			}
		} else {
			if _, uerr := h.db.ExecContext(ctx, `
				UPDATE itsm_tickets SET triage_stepflow_status = 'sent', updated_at = CURRENT_TIMESTAMP
				WHERE id = ?`, ticket.ID); uerr != nil {
				slog.Warn("itsm triage: failed to record webhook success", "ticket_id", ticket.ID, "error", uerr)
			}
		}
	}

	result, err := h.getITSMTicket(ctx, ticket.ID)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// markITSMTriageFailed records a failed triage run (state + error detail).
func (h *ITSMHandler) markITSMTriageFailed(ctx context.Context, ticketID int, msg string) {
	if len(msg) > itsmTriageErrorMaxLen {
		msg = msg[:itsmTriageErrorMaxLen]
	}
	if _, err := h.db.ExecContext(ctx, `
		UPDATE itsm_tickets SET triage_state = 'failed', triage_error = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`, msg, ticketID); err != nil {
		slog.Warn("itsm triage: failed to record triage failure", "ticket_id", ticketID, "error", err)
	}
}

// askITSMTriageLLM builds the triage prompt and parses the structured
// verdict. Fenced JSON is tolerated by llm.CompleteStructured.
func (h *ITSMHandler) askITSMTriageLLM(ctx context.Context, client llm.Client, ticket *models.ITSMTicket, typeNames []itsmActiveTypeName, configuredPrompt string) (*models.ITSMDecision, error) {
	ctx, cancel := context.WithTimeout(ctx, llm.DefaultRequestTimeout)
	defer cancel()

	systemPrompt := strings.TrimSpace(configuredPrompt)
	if systemPrompt == "" {
		systemPrompt = defaultITSMTriagePrompt
	}
	systemPrompt += "\n\n" + itsmTriageOutputContract

	var builder strings.Builder
	builder.WriteString("Ticket to triage:\n")
	builder.WriteString("- title: " + ticket.Title + "\n")
	if ticket.Description != "" {
		builder.WriteString("- description: " + ticket.Description + "\n")
	}
	builder.WriteString(fmt.Sprintf("- requester: %s <%s>\n", ticket.RequesterName, ticket.RequesterEmail))
	builder.WriteString("\nAllowed ticket types (choose exactly one name):\n")
	for _, t := range typeNames {
		builder.WriteString("- " + t.Name)
		if t.Description != "" {
			builder.WriteString(": " + t.Description)
		}
		builder.WriteString("\n")
	}

	result, err := llm.CompleteStructured[models.ITSMDecision](ctx, client, llm.CompletionRequest{
		Messages: []llm.Message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: builder.String()},
		},
		Temperature: 0.2,
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, llm.ErrNoResponse
	}
	return result, nil
}

// itsmStepflowPayload is the event body POSTed to the configured StepFlow
// webhook when a triage succeeds.
type itsmStepflowPayload struct {
	Event    string         `json:"event"`
	Ticket   map[string]any `json:"ticket"`
	Decision map[string]any `json:"decision"`
}

// postITSMStepflowEvent relays a triage verdict to the external StepFlow
// webhook (itsm.stepflow_url) with Bearer auth and a 10s deadline. Delivery is
// best-effort: callers record the outcome but never fail the triage over it.
func (h *ITSMHandler) postITSMStepflowEvent(ctx context.Context, ticket *models.ITSMTicket, decision *models.ITSMDecision, webhookURL, token string) error {
	payload := itsmStepflowPayload{
		Event: "itsm.ticket.triaged",
		Ticket: map[string]any{
			"id":               ticket.ID,
			"reference":        itsmTicketReference(ticket.ID),
			"title":            ticket.Title,
			"description":      ticket.Description,
			"ticket_type_id":   ticket.TicketTypeID,
			"ticket_type_name": ticket.TicketTypeName,
			"status":           ticket.Status,
			"priority":         ticket.Priority,
			"requester_name":   ticket.RequesterName,
			"requester_email":  ticket.RequesterEmail,
			"source":           ticket.Source,
			"created_at":       ticket.CreatedAt,
		},
		Decision: map[string]any{
			"type_name":         decision.TypeName,
			"priority":          decision.Priority,
			"assignee_username": decision.AssigneeUsername,
			"summary":           decision.Summary,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, itsmStepflowTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("stepflow webhook returned %d", resp.StatusCode)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Background poller
// ---------------------------------------------------------------------------

const (
	itsmTriagePollInterval = 20 * time.Second
	itsmTriagePollBatch    = 5
)

// itsmTriagePoller is the background worker that runs AI triage against
// pending public tickets (source 'public', triage_state 'pending'), oldest
// first, one batch per tick. Passes skip entirely while AI triage is disabled
// or no LLM client resolves — the queue then simply waits for an operator.
type itsmTriagePoller struct {
	h       *ITSMHandler
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	wg      sync.WaitGroup
	running bool
}

// StartTriagePoller launches the background triage poller against ctx. The
// first pass runs one interval after start (no startup sweep), so a server
// boot never races pending writes. Calling Start twice is a no-op.
func (h *ITSMHandler) StartTriagePoller(ctx context.Context) {
	p := &itsmTriagePoller{h: h}
	h.triagePoller = p
	p.start(ctx)
}

// StopTriagePoller cancels the poller and waits for the in-flight pass (any
// running LLM call is aborted via the derived context). Safe before Start.
func (h *ITSMHandler) StopTriagePoller() {
	if h.triagePoller != nil {
		h.triagePoller.stop()
	}
}

func (p *itsmTriagePoller) start(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.done = make(chan struct{})
	p.running = true
	p.wg.Add(1)
	go p.run(runCtx)
}

func (p *itsmTriagePoller) stop() {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	p.running = false
	cancel := p.cancel
	p.mu.Unlock()
	cancel()
	<-p.done
}

func (p *itsmTriagePoller) run(ctx context.Context) {
	defer p.wg.Done()
	defer close(p.done)
	ticker := time.NewTicker(itsmTriagePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.pass(ctx)
		}
	}
}

// pass triages one batch of pending public tickets. The poller and the
// manual POST endpoint can overlap on one ticket; the overlap is benign
// (last writer wins), so the re-check below only guards against tickets that
// already left the pending state or were deleted.
func (p *itsmTriagePoller) pass(ctx context.Context) {
	h := p.h
	client, cfg, err := h.itsmResolveTriageClient(ctx)
	if err != nil {
		slog.Warn("itsm triage poller: LLM client resolution failed", "error", err)
		return
	}
	if client == nil {
		return // toggle off, manager unwired, or no usable connection
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT id FROM itsm_tickets
		WHERE source = 'public' AND triage_state = 'pending'
		ORDER BY created_at ASC, id ASC
		LIMIT ?`, itsmTriagePollBatch)
	if err != nil {
		slog.Warn("itsm triage poller: pending query failed", "error", err)
		return
	}
	ids := make([]int, 0, itsmTriagePollBatch)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		slog.Warn("itsm triage poller: pending query iteration failed", "error", err)
		return
	}
	rows.Close()

	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		ticket, err := h.getITSMTicket(ctx, id)
		if err != nil {
			slog.Warn("itsm triage poller: ticket load failed", "ticket_id", id, "error", err)
			continue
		}
		if ticket.Source != "public" || ticket.TriageState != "pending" {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, llm.DefaultRequestTimeout)
		result, err := h.runITSMTriage(callCtx, ticket, client, cfg)
		cancel()
		if err != nil {
			slog.Warn("itsm triage poller: triage failed", "ticket_id", id, "error", err)
			continue
		}
		slog.Info("itsm triage poller: ticket triaged",
			"ticket_id", result.ID, "reference", itsmTicketReference(result.ID))
	}
}

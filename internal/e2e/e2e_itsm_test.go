// e2e_itsm_test.go covers the ITSM (IT Service Management) ticket module:
// UC-I1 the seeded ticket catalogue, ITSM group and module grants exist on a
// fresh install, UC-I2 the ticket lifecycle (log → list → comment → triage),
// and UC-I3 delete protection for a ticket type still in use.
package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestITSMTicketLifecycle(t *testing.T) {
	// UC-I1: the built-in ITSM group carries both module grants.
	if n := dbCount(t, "groups", "name = 'ITSM'"); n != 1 {
		t.Fatalf("expected exactly 1 ITSM group, got %d", n)
	}
	row := dbQueryOne(t, `
		SELECT COUNT(*) AS n
		FROM group_global_permissions ggp
		JOIN groups g ON g.id = ggp.group_id
		JOIN permissions p ON p.id = ggp.permission_id
		WHERE g.name = 'ITSM' AND p.permission_key IN ('itsm.view', 'itsm.manage')`)
	if n := cfInt(row["n"]); n != 2 {
		t.Fatalf("expected 2 ITSM group grants (itsm.view, itsm.manage), got %d", n)
	}

	// The seeded ticket catalogue is present.
	st, b := e2eEnv.admin.Get(t, "/api/itsm/ticket-types")
	wantStatus(t, "GET", "/api/itsm/ticket-types", st, b, http.StatusOK)
	var types []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &types); err != nil {
		t.Fatalf("invalid ticket types JSON: %v: %s", err, snippet(b))
	}
	if len(types) < 5 {
		t.Fatalf("expected at least 5 seeded ticket types, got %d: %s", len(types), snippet(b))
	}
	typeID := types[0].ID

	// UC-I2: log a ticket (status is server-set to open).
	st, b = e2eEnv.admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":          "E2E ITSM laptop swap",
		"ticket_type_id": typeID,
		"priority":       "high",
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusCreated)
	assertJSONField(t, b, "status", "open")
	assertJSONField(t, b, "priority", "high")
	var ticket struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &ticket); err != nil || ticket.ID <= 0 {
		t.Fatalf("created ticket has no id: %s", b)
	}
	ticketPath := "/api/itsm/tickets/" + strconv.Itoa(ticket.ID)

	// The ticket shows up in filtered lists and the summary.
	st, b = e2eEnv.admin.Get(t, "/api/itsm/tickets?status=open&unassigned=1")
	wantStatus(t, "GET", "/api/itsm/tickets", st, b, http.StatusOK)
	// The list endpoint returns a top-level JSON array, which
	// assertJSONField (object-rooted) cannot index into; unmarshal locally.
	var list []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 1 || list[0].ID != ticket.ID {
		t.Fatalf("filtered list did not return exactly the created ticket: %s", snippet(b))
	}

	st, b = e2eEnv.admin.Get(t, "/api/itsm/summary")
	wantStatus(t, "GET", "/api/itsm/summary", st, b, http.StatusOK)
	assertJSONField(t, b, "total_tickets", 1)
	assertJSONField(t, b, "unassigned_open", 1)

	// Comment on the ticket; the detail view carries the thread.
	st, b = e2eEnv.admin.Post(t, ticketPath+"/comments", map[string]any{
		"body": "E2E triage note",
	})
	wantStatus(t, "POST", ticketPath+"/comments", st, b, http.StatusCreated)
	assertJSONField(t, b, "body", "E2E triage note")

	st, b = e2eEnv.admin.Get(t, ticketPath)
	wantStatus(t, "GET", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "comments.0.body", "E2E triage note")

	// Triage: status update via partial PUT.
	st, b = e2eEnv.admin.Put(t, ticketPath, map[string]any{
		"status": "in_progress",
	})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "status", "in_progress")

	// UC-I3: deleting a type still in use is rejected with 409.
	typePath := "/api/itsm/ticket-types/" + strconv.Itoa(typeID)
	st, b = e2eEnv.admin.Delete(t, typePath)
	wantStatus(t, "DELETE", typePath, st, b, http.StatusConflict)
}

// TestITSMOpenIntakeAndAITriage covers ITSM phase 2: the public intake page
// gating, the configuration surface, the triage queue, and AI triage runs
// against a fake LLM and a fake StepFlow webhook.
func TestITSMOpenIntakeAndAITriage(t *testing.T) {
	admin := e2eEnv.admin
	pub := newClient(e2eEnv.baseURL) // unauthenticated: the public intake client.

	// 1. Public page disabled (default): config reports disabled and
	// submission answers 404.
	st, b := pub.Get(t, "/api/itsm/public/config")
	wantStatus(t, "GET", "/api/itsm/public/config", st, b, http.StatusOK)
	assertJSONField(t, b, "enabled", false)

	st, b = pub.Post(t, "/api/itsm/public/tickets", map[string]any{
		"title":           "Should not be accepted",
		"ticket_type_id":  1,
		"requester_name":  "Anonymous",
		"requester_email": "anon@example.test",
	})
	wantStatus(t, "POST", "/api/itsm/public/tickets (disabled)", st, b, http.StatusNotFound)

	// 2. Enable the public page through the configuration surface.
	st, b = admin.Put(t, "/api/itsm/config", map[string]any{"public_enabled": true})
	wantStatus(t, "PUT", "/api/itsm/config (enable)", st, b, http.StatusOK)
	assertJSONField(t, b, "public_enabled", true)
	assertJSONField(t, b, "ai_triage_enabled", false)
	assertJSONField(t, b, "stepflow_token_set", false)

	st, b = pub.Get(t, "/api/itsm/public/config")
	wantStatus(t, "GET", "/api/itsm/public/config (enabled)", st, b, http.StatusOK)
	var pubCfg struct {
		Enabled bool `json:"enabled"`
		Types   []struct {
			ID          int    `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Icon        string `json:"icon"`
		} `json:"types"`
	}
	if err := json.Unmarshal(b, &pubCfg); err != nil {
		t.Fatalf("decode public config: %v", err)
	}
	if !pubCfg.Enabled || len(pubCfg.Types) < 5 {
		t.Fatalf("public config: enabled=%v types=%d", pubCfg.Enabled, len(pubCfg.Types))
	}
	typeID, typeName := pubCfg.Types[0].ID, pubCfg.Types[0].Name

	// 3. Public submission: 201 with the standard reference format;
	// validation rejects bad bodies with 400.
	st, b = pub.Post(t, "/api/itsm/public/tickets", map[string]any{
		"title":           "E2E public laptop request",
		"description":     "New starter needs a laptop",
		"ticket_type_id":  typeID,
		"requester_name":  "Public Requester",
		"requester_email": "public.requester@example.test",
	})
	wantStatus(t, "POST", "/api/itsm/public/tickets (create)", st, b, http.StatusCreated)
	var created struct {
		ID        int    `json:"id"`
		Reference string `json:"reference"`
	}
	if err := json.Unmarshal(b, &created); err != nil {
		t.Fatalf("decode public ticket: %v", err)
	}
	if created.ID <= 0 || created.Reference != fmt.Sprintf("ITSM-%05d", created.ID) {
		t.Fatalf("public ticket: id=%d reference=%q", created.ID, created.Reference)
	}
	ticketPath := "/api/itsm/tickets/" + strconv.Itoa(created.ID)

	for _, bad := range []map[string]any{
		{"ticket_type_id": typeID, "requester_name": "X", "requester_email": "x@example.test"},
		{"title": "No type", "requester_name": "X", "requester_email": "x@example.test"},
		{"title": "Bad email", "ticket_type_id": typeID, "requester_name": "X", "requester_email": "not-an-email"},
	} {
		st, b = pub.Post(t, "/api/itsm/public/tickets", bad)
		wantStatus(t, "POST", "/api/itsm/public/tickets (invalid)", st, b, http.StatusBadRequest)
	}

	// 4. The ticket is recorded as public/pending with created_by NULL and
	// appears in the triage queue.
	row := dbQueryOne(t, "SELECT created_by, source, triage_state, status FROM itsm_tickets WHERE id = ?", created.ID)
	if row["created_by"] != nil {
		t.Fatalf("public ticket created_by = %v, want NULL", row["created_by"])
	}
	if cfStr(row["source"]) != "public" || cfStr(row["triage_state"]) != "pending" || cfStr(row["status"]) != "open" {
		t.Fatalf("public ticket: source=%q triage_state=%q status=%q", cfStr(row["source"]), cfStr(row["triage_state"]), cfStr(row["status"]))
	}

	st, b = admin.Get(t, "/api/itsm/triage")
	wantStatus(t, "GET", "/api/itsm/triage", st, b, http.StatusOK)
	var queue []struct {
		ID          int    `json:"id"`
		Reference   string `json:"reference"`
		Source      string `json:"source"`
		TriageState string `json:"triage_state"`
	}
	if err := json.Unmarshal(b, &queue); err != nil {
		t.Fatalf("decode triage queue: %v", err)
	}
	var queued bool
	for _, item := range queue {
		if item.ID == created.ID {
			queued = true
			if item.Reference != created.Reference || item.Source != "public" || item.TriageState != "pending" {
				t.Fatalf("queue item: %+v", item)
			}
		}
	}
	if !queued {
		t.Fatalf("public ticket %d missing from triage queue: %s", created.ID, snippet(b))
	}

	// The authenticated detail view reports the same state and keeps
	// created_by null.
	st, b = admin.Get(t, ticketPath)
	wantStatus(t, "GET", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "source", "public")
	assertJSONField(t, b, "triage_state", "pending")
	assertJSONField(t, b, "created_by", nil)

	// 5. An itsm.view-only user can read the configuration but not write it.
	viewerID := createUser(t, "e2e-itsm-viewer2@example.test", "e2eitsmviewer2", "ViewerPass123!")
	grantGlobalPermission(t, viewerID, "itsm.view")
	viewer := login(t, "e2eitsmviewer2", "ViewerPass123!", "e2eitsmviewer2")
	st, b = viewer.Get(t, "/api/itsm/config")
	wantStatus(t, "GET", "/api/itsm/config (viewer)", st, b, http.StatusOK)
	st, b = viewer.Put(t, "/api/itsm/config", map[string]any{"public_enabled": false})
	wantStatus(t, "PUT", "/api/itsm/config (viewer write)", st, b, http.StatusForbidden)

	// 6. AI triage: a fake LLM (claiming the default connection) and a fake
	// StepFlow webhook.
	var failMode atomic.Int32
	decision := `{"type_name": ` + strconv.Quote(typeName) + `, "priority": "high", "assignee_username": "eeadmin", "summary": "E2E triage summary"}`
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" && r.Method == http.MethodPost {
			content := "```json\n" + decision + "\n```"
			if failMode.Load() == 1 {
				content = "I cannot classify this ticket."
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "chatcmpl-itsm-e2e",
				"object":  "chat.completion",
				"created": time.Now().Unix(),
				"model":   "e2e-model",
				"choices": []map[string]any{{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": content},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
			})
			return
		}
		http.Error(w, "no route", http.StatusNotFound)
	}))
	t.Cleanup(fakeLLM.Close)

	var mu sync.Mutex
	var webhookAuth string
	var webhookPayload struct {
		Event    string         `json:"event"`
		Ticket   map[string]any `json:"ticket"`
		Decision map[string]any `json:"decision"`
	}
	stepflow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		webhookAuth = r.Header.Get("Authorization")
		_ = json.Unmarshal(body, &webhookPayload)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(stepflow.Close)

	st, b = admin.Post(t, "/api/admin/llm-connections", map[string]any{
		"name": "E2E ITSM Triage LLM", "provider_type": "local", "model": "e2e-model",
		"api_key": "sk-e2e-itsm", "base_url": fakeLLM.URL, "is_default": true, "is_enabled": true,
	})
	wantStatus(t, "POST", "/api/admin/llm-connections (itsm fake)", st, b, http.StatusCreated)
	var conn struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &conn); err != nil || conn.ID <= 0 {
		t.Fatalf("decode llm connection: %v (%s)", err, snippet(b))
	}

	st, b = admin.Put(t, "/api/itsm/config", map[string]any{
		"ai_triage_enabled": true,
		"stepflow_url":      stepflow.URL,
		"stepflow_token":    "e2e-stepflow-token",
	})
	wantStatus(t, "PUT", "/api/itsm/config (ai)", st, b, http.StatusOK)
	assertJSONField(t, b, "ai_triage_enabled", true)
	assertJSONField(t, b, "stepflow_token_set", true)
	var cfgBody map[string]any
	if err := json.Unmarshal(b, &cfgBody); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if _, ok := cfgBody["stepflow_token"]; ok {
		t.Fatalf("config response leaks stepflow_token: %s", snippet(b))
	}

	// Triage run: verdict applied, webhook delivered.
	st, b = admin.Post(t, ticketPath+"/triage", nil)
	wantStatus(t, "POST", ticketPath+"/triage", st, b, http.StatusOK)
	assertJSONField(t, b, "triage_state", "triaged")
	assertJSONField(t, b, "priority", "high")
	assertJSONField(t, b, "triage_summary", "E2E triage summary")
	assertJSONField(t, b, "triage_stepflow_status", "sent")
	assertJSONField(t, b, "ticket_type_name", typeName)
	assertJSONField(t, b, "assignee_name", "E2E Admin")

	mu.Lock()
	gotAuth, gotEvent := webhookAuth, webhookPayload.Event
	gotRef, gotType := cfStr(webhookPayload.Ticket["reference"]), cfStr(webhookPayload.Decision["type_name"])
	mu.Unlock()
	if gotAuth != "Bearer e2e-stepflow-token" {
		t.Fatalf("webhook auth = %q", gotAuth)
	}
	if gotEvent != "itsm.ticket.triaged" || gotRef != created.Reference || gotType != typeName {
		t.Fatalf("webhook payload: event=%q ref=%q type=%q", gotEvent, gotRef, gotType)
	}

	// The summary lands as a system comment with a NULL author.
	st, b = admin.Get(t, ticketPath)
	wantStatus(t, "GET", ticketPath, st, b, http.StatusOK)
	var detail struct {
		Comments []struct {
			AuthorID *int   `json:"author_id"`
			Body     string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(b, &detail); err != nil {
		t.Fatalf("decode ticket detail: %v", err)
	}
	if len(detail.Comments) == 0 || detail.Comments[0].Body != "[AI triage] E2E triage summary" || detail.Comments[0].AuthorID != nil {
		t.Fatalf("AI comment: %+v", detail.Comments)
	}

	// The queue reflects the outcome and the state filter works.
	st, b = admin.Get(t, "/api/itsm/triage?state=triaged")
	wantStatus(t, "GET", "/api/itsm/triage?state=triaged", st, b, http.StatusOK)
	var done []struct {
		ID                   int    `json:"id"`
		TriageState          string `json:"triage_state"`
		TriageStepflowStatus string `json:"triage_stepflow_status"`
	}
	if err := json.Unmarshal(b, &done); err != nil {
		t.Fatalf("decode triage queue: %v", err)
	}
	var doneFound bool
	for _, item := range done {
		if item.ID == created.ID {
			doneFound = true
			if item.TriageState != "triaged" || item.TriageStepflowStatus != "sent" {
				t.Fatalf("queue item after triage: %+v", item)
			}
		}
	}
	if !doneFound {
		t.Fatalf("ticket %d missing from triaged queue: %s", created.ID, snippet(b))
	}

	// 7. LLM parse failure: the ticket is marked failed with triage_error
	// and the endpoint answers 503.
	failMode.Store(1)
	st, b = admin.Post(t, ticketPath+"/triage", nil)
	wantStatus(t, "POST", ticketPath+"/triage (parse failure)", st, b, http.StatusServiceUnavailable)
	row = dbQueryOne(t, "SELECT triage_state, triage_error FROM itsm_tickets WHERE id = ?", created.ID)
	if cfStr(row["triage_state"]) != "failed" || cfStr(row["triage_error"]) == "" {
		t.Fatalf("failed triage: state=%q error=%q", cfStr(row["triage_state"]), cfStr(row["triage_error"]))
	}

	// Restoring the stub lets the next run succeed again.
	failMode.Store(0)
	st, b = admin.Post(t, ticketPath+"/triage", nil)
	wantStatus(t, "POST", ticketPath+"/triage (retry)", st, b, http.StatusOK)
	assertJSONField(t, b, "triage_state", "triaged")

	// Restore the environment: stop the poller from firing at the closed
	// fake, wipe the webhook token, drop the fake connection.
	st, b = admin.Put(t, "/api/itsm/config", map[string]any{
		"ai_triage_enabled":    false,
		"public_enabled":       false,
		"stepflow_url":         "",
		"stepflow_token_clear": true,
	})
	wantStatus(t, "PUT", "/api/itsm/config (cleanup)", st, b, http.StatusOK)
	assertJSONField(t, b, "stepflow_token_set", false)
	st, b = admin.Delete(t, "/api/admin/llm-connections/"+strconv.Itoa(conn.ID))
	wantStatus(t, "DELETE", "/api/admin/llm-connections/{id}", st, b, http.StatusNoContent)
}

// TestITSMTicketAssetLink covers the CMDB integration (phase 3): the
// ticket-form CI picker searches assets the caller may view, tickets can be
// linked to a configuration item, the link round-trips through the joined
// list/detail reads, invalid links are rejected, and clearing works.
func TestITSMTicketAssetLink(t *testing.T) {
	admin := e2eEnv.admin

	// Seed a CMDB set + type + asset directly; the picker reads through the
	// asset application service and the e2e admin sees every set.
	setRes, err := e2eEnv.db.Exec(`INSERT INTO asset_management_sets (name) VALUES (?)`, "E2E CMDB Set")
	if err != nil {
		t.Fatalf("insert asset set: %v", err)
	}
	setID, _ := setRes.LastInsertId()
	typeRes, err := e2eEnv.db.Exec(`INSERT INTO asset_types (set_id, name) VALUES (?, ?)`, setID, "Laptop")
	if err != nil {
		t.Fatalf("insert asset type: %v", err)
	}
	typeID, _ := typeRes.LastInsertId()
	assetRes, err := e2eEnv.db.Exec(`INSERT INTO assets (set_id, asset_type_id, title, asset_tag) VALUES (?, ?, ?, ?)`,
		setID, typeID, "ThinkPad X1 E2E", "E2E-CI-001")
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	assetID, _ := assetRes.LastInsertId()
	defer func() {
		if _, err := e2eEnv.db.Exec(`DELETE FROM assets WHERE id = ?`, assetID); err != nil {
			t.Errorf("cleanup asset: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_types WHERE id = ?`, typeID); err != nil {
			t.Errorf("cleanup asset type: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_management_sets WHERE id = ?`, setID); err != nil {
			t.Errorf("cleanup asset set: %v", err)
		}
	}()

	// The picker finds the asset by keyword.
	st, b := admin.Get(t, "/api/itsm/asset-search?q=ThinkPad")
	wantStatus(t, "GET", "/api/itsm/asset-search", st, b, http.StatusOK)
	var options []struct {
		ID       int    `json:"id"`
		AssetTag string `json:"asset_tag"`
	}
	if err := json.Unmarshal(b, &options); err != nil {
		t.Fatalf("invalid asset search JSON: %v: %s", err, snippet(b))
	}
	if len(options) != 1 || options[0].ID != int(assetID) || options[0].AssetTag != "E2E-CI-001" {
		t.Fatalf("asset search did not return the seeded asset: %s", snippet(b))
	}

	// A ticket type for the linked ticket.
	st, b = admin.Get(t, "/api/itsm/ticket-types")
	wantStatus(t, "GET", "/api/itsm/ticket-types", st, b, http.StatusOK)
	var types []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &types); err != nil || len(types) == 0 {
		t.Fatalf("no ticket types available: %s", snippet(b))
	}

	// Create a ticket linked to the CI; the joined display fields come back.
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":          "E2E ITSM asset link",
		"ticket_type_id": types[0].ID,
		"asset_id":       assetID,
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusCreated)
	assertJSONField(t, b, "asset_title", "ThinkPad X1 E2E")
	assertJSONField(t, b, "asset_tag", "E2E-CI-001")
	var ticket struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &ticket); err != nil || ticket.ID <= 0 {
		t.Fatalf("created ticket has no id: %s", snippet(b))
	}
	ticketPath := "/api/itsm/tickets/" + strconv.Itoa(ticket.ID)
	defer func() {
		st, b := admin.Delete(t, ticketPath)
		if st != http.StatusNoContent {
			t.Errorf("cleanup ticket: got %d: %s", st, snippet(b))
		}
	}()

	// The link survives a detail read.
	st, b = admin.Get(t, ticketPath)
	wantStatus(t, "GET", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "asset_id", int(assetID))

	// An unknown asset is rejected.
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":          "E2E ITSM bad asset",
		"ticket_type_id": types[0].ID,
		"asset_id":       999999,
	})
	if st != http.StatusBadRequest {
		t.Fatalf("unknown asset_id: got %d want 400: %s", st, snippet(b))
	}

	// Updating to 0 clears the link (asset_id is omitted when null).
	st, b = admin.Put(t, ticketPath, map[string]any{"asset_id": 0})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	var upd map[string]any
	if err := json.Unmarshal(b, &upd); err != nil {
		t.Fatalf("invalid update JSON: %v: %s", err, snippet(b))
	}
	if v, ok := upd["asset_id"]; ok && v != nil {
		t.Fatalf("asset_id should be cleared, got %v", v)
	}

	// CMDB scope (phase 3b): a ticket type attached to asset types /
	// categories only offers matching CIs in the picker.
	routerRes, err := e2eEnv.db.Exec(`INSERT INTO asset_types (set_id, name) VALUES (?, ?)`, setID, "Router")
	if err != nil {
		t.Fatalf("insert router asset type: %v", err)
	}
	routerTypeID, _ := routerRes.LastInsertId()
	defer func() {
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_types WHERE id = ?`, routerTypeID); err != nil {
			t.Errorf("cleanup router asset type: %v", err)
		}
	}()

	var scopedType struct {
		ID int `json:"id"`
	}
	st, b = admin.Post(t, "/api/itsm/ticket-types", map[string]any{
		"name":           "E2E Scoped Hardware",
		"asset_type_ids": []int{int(typeID)},
	})
	wantStatus(t, "POST", "/api/itsm/ticket-types (scoped)", st, b, http.StatusCreated)
	if err := json.Unmarshal(b, &scopedType); err != nil || scopedType.ID <= 0 {
		t.Fatalf("scoped ticket type has no id: %s", snippet(b))
	}
	defer func() {
		if st, b := admin.Delete(t, "/api/itsm/ticket-types/"+strconv.Itoa(scopedType.ID)); st != http.StatusNoContent {
			t.Errorf("cleanup scoped type: got %d: %s", st, snippet(b))
		}
	}()

	// The create response carries the attached scope.
	var created struct {
		AssetTypes []struct {
			ID int `json:"id"`
		} `json:"asset_types"`
	}
	if err := json.Unmarshal(b, &created); err != nil || len(created.AssetTypes) != 1 || created.AssetTypes[0].ID != int(typeID) {
		t.Fatalf("create did not attach the asset type scope: %s", snippet(b))
	}

	// Scoped search: the matching type finds the CI.
	st, b = admin.Get(t, "/api/itsm/asset-search?q=ThinkPad&ticket_type_id="+strconv.Itoa(scopedType.ID))
	wantStatus(t, "GET", "/api/itsm/asset-search (scoped)", st, b, http.StatusOK)
	var scopedOptions []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &scopedOptions); err != nil {
		t.Fatalf("invalid scoped search JSON: %v", err)
	}
	if len(scopedOptions) != 1 || scopedOptions[0].ID != int(assetID) {
		t.Fatalf("scoped search did not return the matching CI: %s", snippet(b))
	}

	// A type scoped to a different asset type must not leak the CI.
	var routerType struct {
		ID int `json:"id"`
	}
	st, b = admin.Post(t, "/api/itsm/ticket-types", map[string]any{
		"name":           "E2E Scoped Network",
		"asset_type_ids": []int{int(routerTypeID)},
	})
	wantStatus(t, "POST", "/api/itsm/ticket-types (router scope)", st, b, http.StatusCreated)
	if err := json.Unmarshal(b, &routerType); err != nil || routerType.ID <= 0 {
		t.Fatalf("router scoped type has no id: %s", snippet(b))
	}
	defer func() {
		if st, b := admin.Delete(t, "/api/itsm/ticket-types/"+strconv.Itoa(routerType.ID)); st != http.StatusNoContent {
			t.Errorf("cleanup router scoped type: got %d: %s", st, snippet(b))
		}
	}()
	st, b = admin.Get(t, "/api/itsm/asset-search?q=ThinkPad&ticket_type_id="+strconv.Itoa(routerType.ID))
	wantStatus(t, "GET", "/api/itsm/asset-search (router scope)", st, b, http.StatusOK)
	var routerOptions []any
	if err := json.Unmarshal(b, &routerOptions); err != nil {
		t.Fatalf("invalid router search JSON: %v", err)
	}
	if len(routerOptions) != 0 {
		t.Fatalf("router-scoped search leaked a Laptop CI: %s", snippet(b))
	}

	// Scope option pickers list the seeded type / category sources.
	st, b = admin.Get(t, "/api/itsm/asset-type-options?q=Laptop")
	wantStatus(t, "GET", "/api/itsm/asset-type-options", st, b, http.StatusOK)
	var typeOptions []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &typeOptions); err != nil || len(typeOptions) == 0 {
		t.Fatalf("asset type options empty: %s", snippet(b))
	}
	st, b = admin.Get(t, "/api/itsm/asset-category-options")
	wantStatus(t, "GET", "/api/itsm/asset-category-options", st, b, http.StatusOK)

	// Updating with empty lists clears the scope.
	st, b = admin.Put(t, "/api/itsm/ticket-types/"+strconv.Itoa(scopedType.ID), map[string]any{
		"asset_type_ids":     []int{},
		"asset_category_ids": []int{},
	})
	wantStatus(t, "PUT", "/api/itsm/ticket-types (clear scope)", st, b, http.StatusOK)
	var cleared struct {
		AssetTypes []any `json:"asset_types"`
	}
	if err := json.Unmarshal(b, &cleared); err != nil || len(cleared.AssetTypes) != 0 {
		t.Fatalf("scope not cleared: %s", snippet(b))
	}

	// Unknown scope references are rejected.
	st, b = admin.Post(t, "/api/itsm/ticket-types", map[string]any{
		"name":           "E2E Bad Scope",
		"asset_type_ids": []int{999999},
	})
	if st != http.StatusBadRequest {
		t.Fatalf("unknown asset_type_ids: got %d want 400: %s", st, snippet(b))
	}
}

// TestITSMOpenAssetSearch covers the unauthenticated CMDB picker on the
// public intake form: scope-gated search, minimal payload, and the disabled
// gate.
func TestITSMOpenAssetSearch(t *testing.T) {
	admin := e2eEnv.admin
	pub := newClient(e2eEnv.baseURL)

	// Fixtures: a CMDB set with a Laptop type, one matching CI and one
	// out-of-scope CI.
	setRes, err := e2eEnv.db.Exec(`INSERT INTO asset_management_sets (name) VALUES (?)`, "E2E Public CMDB Set")
	if err != nil {
		t.Fatalf("insert asset set: %v", err)
	}
	setID, _ := setRes.LastInsertId()
	typeRes, err := e2eEnv.db.Exec(`INSERT INTO asset_types (set_id, name) VALUES (?, ?)`, setID, "Laptop")
	if err != nil {
		t.Fatalf("insert asset type: %v", err)
	}
	laptopTypeID, _ := typeRes.LastInsertId()
	assetRes, err := e2eEnv.db.Exec(`INSERT INTO assets (set_id, asset_type_id, title, asset_tag) VALUES (?, ?, ?, ?)`,
		setID, laptopTypeID, "Public Scope ThinkPad", "PUB-CI-001")
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	assetID, _ := assetRes.LastInsertId()
	otherRes, err := e2eEnv.db.Exec(`INSERT INTO assets (set_id, asset_type_id, title, asset_tag) VALUES (?, ?, ?, ?)`,
		setID, laptopTypeID, "Public Scope ThinkPad Other", "PUB-CI-002")
	if err != nil {
		t.Fatalf("insert other asset: %v", err)
	}
	otherID, _ := otherRes.LastInsertId()
	defer func() {
		for _, id := range []int64{assetID, otherID} {
			if _, err := e2eEnv.db.Exec(`DELETE FROM assets WHERE id = ?`, id); err != nil {
				t.Errorf("cleanup asset %d: %v", id, err)
			}
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_types WHERE id = ?`, laptopTypeID); err != nil {
			t.Errorf("cleanup asset type: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_management_sets WHERE id = ?`, setID); err != nil {
			t.Errorf("cleanup asset set: %v", err)
		}
	}()

	// Ticket type scoped to the Laptop type; leave the public page enabled.
	st, b := admin.Post(t, "/api/itsm/ticket-types", map[string]any{
		"name":           "E2E Public Scope",
		"asset_type_ids": []int{int(laptopTypeID)},
	})
	wantStatus(t, "POST", "/api/itsm/ticket-types (public scope)", st, b, http.StatusCreated)
	var scopedType struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &scopedType); err != nil || scopedType.ID <= 0 {
		t.Fatalf("scoped type has no id: %s", snippet(b))
	}
	defer func() {
		if st, b := admin.Delete(t, "/api/itsm/ticket-types/"+strconv.Itoa(scopedType.ID)); st != http.StatusNoContent {
			t.Errorf("cleanup scoped type: got %d: %s", st, snippet(b))
		}
	}()
	if st, b := admin.Put(t, "/api/itsm/config", map[string]any{"public_enabled": true}); st != http.StatusOK {
		t.Fatalf("enable public page: got %d: %s", st, snippet(b))
	}

	// An unscoped type never exposes the CMDB anonymously.
	st, b = pub.Get(t, "/api/itsm/public/asset-search?q=ThinkPad")
	wantStatus(t, "GET", "/api/itsm/public/asset-search (no type)", st, b, http.StatusBadRequest)
	unscopedID := 0
	st, b = pub.Get(t, "/api/itsm/public/config")
	var cfg struct {
		Types []struct {
			ID int `json:"id"`
		} `json:"types"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("decode public config: %v", err)
	}
	for _, ty := range cfg.Types {
		if ty.ID != scopedType.ID {
			unscopedID = ty.ID
			break
		}
	}
	if unscopedID == 0 {
		t.Fatal("no unscoped type available for the leak check")
	}
	st, b = pub.Get(t, "/api/itsm/public/asset-search?q=ThinkPad&ticket_type_id="+strconv.Itoa(unscopedID))
	wantStatus(t, "GET", "/api/itsm/public/asset-search (unscoped type)", st, b, http.StatusOK)
	var leaked []any
	if err := json.Unmarshal(b, &leaked); err != nil || len(leaked) != 0 {
		t.Fatalf("unscoped type leaked CIs anonymously: %s", snippet(b))
	}

	// The scoped type finds matching CIs; the payload stays minimal.
	st, b = pub.Get(t, "/api/itsm/public/asset-search?q=ThinkPad&ticket_type_id="+strconv.Itoa(scopedType.ID))
	wantStatus(t, "GET", "/api/itsm/public/asset-search (scoped)", st, b, http.StatusOK)
	var raw []map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("invalid public search JSON: %v: %s", err, snippet(b))
	}
	if len(raw) != 2 {
		t.Fatalf("scoped public search: want 2 CIs, got %d: %s", len(raw), snippet(b))
	}
	for _, opt := range raw {
		if _, ok := opt["set_name"]; ok {
			t.Fatalf("public search leaked set metadata: %s", snippet(b))
		}
		if _, ok := opt["asset_tag"]; !ok {
			t.Fatalf("public search missing asset_tag: %s", snippet(b))
		}
	}

	// A different keyword filters by title / tag, and the scope still holds.
	st, b = pub.Get(t, "/api/itsm/public/asset-search?q=PUB-CI-002&ticket_type_id="+strconv.Itoa(scopedType.ID))
	wantStatus(t, "GET", "/api/itsm/public/asset-search (by tag)", st, b, http.StatusOK)
	var byTag []map[string]any
	if err := json.Unmarshal(b, &byTag); err != nil || len(byTag) != 1 || byTag[0]["id"] != float64(otherID) {
		t.Fatalf("tag search mismatch: %s", snippet(b))
	}

	// Submitting a public ticket with asset_id links the CI.
	st, b = pub.Post(t, "/api/itsm/public/tickets", map[string]any{
		"title":           "Public ticket with CI",
		"ticket_type_id":  scopedType.ID,
		"asset_id":        int(assetID),
		"requester_name":  "Public Requester",
		"requester_email": "public.ci@example.test",
	})
	wantStatus(t, "POST", "/api/itsm/public/tickets (with asset)", st, b, http.StatusCreated)
	var linked struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &linked); err != nil {
		t.Fatalf("decode linked ticket: %v", err)
	}
	defer func() {
		if st, b := admin.Delete(t, "/api/itsm/tickets/"+strconv.Itoa(linked.ID)); st != http.StatusNoContent && st != http.StatusOK {
			t.Errorf("cleanup linked ticket: got %d: %s", st, snippet(b))
		}
	}()
	row := dbQueryOne(t, "SELECT asset_id FROM itsm_tickets WHERE id = ?", linked.ID)
	if fmt.Sprintf("%v", row["asset_id"]) != fmt.Sprint(int(assetID)) {
		t.Fatalf("public ticket asset_id = %v, want %d", row["asset_id"], assetID)
	}

	// A dangling asset reference is rejected like on the staff form.
	st, b = pub.Post(t, "/api/itsm/public/tickets", map[string]any{
		"title":           "Public ticket bad CI",
		"ticket_type_id":  scopedType.ID,
		"asset_id":        999999,
		"requester_name":  "Public Requester",
		"requester_email": "public.ci@example.test",
	})
	wantStatus(t, "POST", "/api/itsm/public/tickets (bad asset)", st, b, http.StatusBadRequest)

	// The public config carries the scope names for the hint line.
	st, b = pub.Get(t, "/api/itsm/public/config")
	wantStatus(t, "GET", "/api/itsm/public/config (scope)", st, b, http.StatusOK)
	var scopedCfg struct {
		Types []struct {
			ID         int      `json:"id"`
			AssetScope []string `json:"asset_scope"`
		} `json:"types"`
	}
	if err := json.Unmarshal(b, &scopedCfg); err != nil {
		t.Fatalf("decode scope config: %v", err)
	}
	var found bool
	for _, ty := range scopedCfg.Types {
		if ty.ID == scopedType.ID {
			found = len(ty.AssetScope) == 1 && ty.AssetScope[0] == "Laptop"
		}
	}
	if !found {
		t.Fatalf("public config missing the Laptop scope hint: %s", snippet(b))
	}

	// Disabling the public page 404s the picker too; re-enable for later tests.
	if st, b := admin.Put(t, "/api/itsm/config", map[string]any{"public_enabled": false}); st != http.StatusOK {
		t.Fatalf("disable public page: got %d: %s", st, snippet(b))
	}
	st, b = pub.Get(t, "/api/itsm/public/asset-search?q=ThinkPad&ticket_type_id="+strconv.Itoa(scopedType.ID))
	wantStatus(t, "GET", "/api/itsm/public/asset-search (disabled)", st, b, http.StatusNotFound)
	if st, b := admin.Put(t, "/api/itsm/config", map[string]any{"public_enabled": true}); st != http.StatusOK {
		t.Fatalf("re-enable public page: got %d: %s", st, snippet(b))
	}
}

// TestITSMChangeManagement covers the change management module: the seeded
// itsm-change-management workflow matches the contract exactly, change
// creation lands in the workflow's initial status with a generated
// reference, transitions validate against workflow_transitions (400 + the
// allowed list otherwise), the outcome rule records success from
// implementing and failed from rolled_back, CI links validate against the
// asset table, the change calendar expands recurrences server-side and
// surfaces open high-priority tickets as incidents, the KPI metrics match
// hand-computed fixtures, and protected windows CRUD with strict validation.
func TestITSMChangeManagement(t *testing.T) {
	admin := e2eEnv.admin

	// --- the seeded workflow matches the contract exactly -------------------
	type chgEdge struct{ from, to string }
	contractEdges := []chgEdge{
		{"", "itsm-chg-identified"}, // NULL from-status = the initial state
		{"itsm-chg-identified", "itsm-chg-triaged"},
		{"itsm-chg-triaged", "itsm-chg-cab_review"},
		{"itsm-chg-triaged", "itsm-chg-approval"},
		{"itsm-chg-triaged", "itsm-chg-rejected"},
		{"itsm-chg-cab_review", "itsm-chg-scheduled"},
		{"itsm-chg-cab_review", "itsm-chg-rejected"},
		{"itsm-chg-approval", "itsm-chg-scheduled"},
		{"itsm-chg-approval", "itsm-chg-rejected"},
		{"itsm-chg-scheduled", "itsm-chg-build_test"},
		{"itsm-chg-build_test", "itsm-chg-build_test"}, // retest loop
		{"itsm-chg-build_test", "itsm-chg-implementing"},
		{"itsm-chg-implementing", "itsm-chg-completed"},
		{"itsm-chg-implementing", "itsm-chg-rolled_back"},
		{"itsm-chg-rolled_back", "itsm-chg-completed"},
		{"itsm-chg-completed", "itsm-chg-reviewed"},
	}
	rows, err := e2eEnv.db.Query(`
		SELECT COALESCE(f.builtin_key, ''), t.builtin_key
		FROM workflow_transitions wt
		JOIN workflows wf ON wf.id = wt.workflow_id
		JOIN statuses t ON t.id = wt.to_status_id
		LEFT JOIN statuses f ON f.id = wt.from_status_id
		WHERE wf.builtin_key = 'itsm-change-management'`)
	if err != nil {
		t.Fatalf("query seeded change workflow: %v", err)
	}
	seeded := map[chgEdge]bool{}
	for rows.Next() {
		var e chgEdge
		if err := rows.Scan(&e.from, &e.to); err != nil {
			rows.Close()
			t.Fatalf("scan seeded transition: %v", err)
		}
		seeded[e] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("iterate seeded transitions: %v", err)
	}
	rows.Close()
	if len(seeded) != len(contractEdges) {
		t.Fatalf("seeded change workflow has %d transitions, want %d", len(seeded), len(contractEdges))
	}
	for _, e := range contractEdges {
		if !seeded[e] {
			t.Fatalf("seeded change workflow is missing transition %q -> %q", e.from, e.to)
		}
	}
	if n := dbCount(t, "workflows", "builtin_key = 'itsm-change-management'"); n != 1 {
		t.Fatalf("change workflow count = %d, want 1", n)
	}
	if n := dbCount(t, "status_categories", "builtin_key = 'itsm-change'"); n != 1 {
		t.Fatalf("change status category count = %d, want 1", n)
	}
	if n := dbCount(t, "statuses", "builtin_key LIKE 'itsm-chg-%'"); n != 11 {
		t.Fatalf("change status count = %d, want 11", n)
	}
	catRow := dbQueryOne(t, `SELECT color FROM status_categories WHERE builtin_key = 'itsm-change'`)
	if got := cfStr(catRow["color"]); got != "#8b5cf6" {
		t.Fatalf("change category color = %q, want #8b5cf6", got)
	}

	// Resolve the seeded status ids once.
	ids := map[string]int{}
	for _, key := range []string{
		"itsm-chg-identified", "itsm-chg-triaged", "itsm-chg-cab_review",
		"itsm-chg-approval", "itsm-chg-rejected", "itsm-chg-scheduled",
		"itsm-chg-build_test", "itsm-chg-implementing", "itsm-chg-rolled_back",
		"itsm-chg-completed", "itsm-chg-reviewed",
	} {
		row := dbQueryOne(t, `SELECT id FROM statuses WHERE builtin_key = ?`, key)
		if cfInt(row["id"]) <= 0 {
			t.Fatalf("seeded status %q missing", key)
		}
		ids[key] = cfInt(row["id"])
	}

	// --- seed one CI for links + metrics (cleanup deferred) -----------------
	setRes, err := e2eEnv.db.Exec(`INSERT INTO asset_management_sets (name) VALUES (?)`, "E2E Change CI Set")
	if err != nil {
		t.Fatalf("seed change CI set: %v", err)
	}
	setID, _ := setRes.LastInsertId()
	typeRes, err := e2eEnv.db.Exec(`INSERT INTO asset_types (set_id, name) VALUES (?, ?)`, setID, "Server")
	if err != nil {
		t.Fatalf("seed change CI type: %v", err)
	}
	typeID, _ := typeRes.LastInsertId()
	assetRes, err := e2eEnv.db.Exec(`INSERT INTO assets (set_id, asset_type_id, title, asset_tag) VALUES (?, ?, ?, ?)`,
		setID, typeID, "E2E Change DB Server", "E2E-CHG-001")
	if err != nil {
		t.Fatalf("seed change CI asset: %v", err)
	}
	assetID, _ := assetRes.LastInsertId()
	t.Cleanup(func() {
		if _, err := e2eEnv.db.Exec(`DELETE FROM itsm_change_cis WHERE asset_id = ?`, assetID); err != nil {
			t.Errorf("cleanup change CI links: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM assets WHERE id = ?`, assetID); err != nil {
			t.Errorf("cleanup change CI asset: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_types WHERE id = ?`, typeID); err != nil {
			t.Errorf("cleanup change CI type: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`DELETE FROM asset_management_sets WHERE id = ?`, setID); err != nil {
			t.Errorf("cleanup change CI set: %v", err)
		}
	})

	now := time.Now().UTC()
	changeBody := func(impact string, ws, we time.Time) map[string]any {
		return map[string]any{
			"title":        "E2E change",
			"change_type":  "normal",
			"risk":         "medium",
			"impact":       impact,
			"window_start": ws.Format(time.RFC3339),
			"window_end":   we.Format(time.RFC3339),
		}
	}
	createChange := func(body map[string]any) int {
		st, b := admin.Post(t, "/api/itsm/changes", body)
		wantStatus(t, "POST", "/api/itsm/changes", st, b, http.StatusCreated)
		var created struct {
			ID        int    `json:"id"`
			Reference string `json:"reference"`
		}
		if err := json.Unmarshal(b, &created); err != nil || created.ID <= 0 {
			t.Fatalf("created change has no id: %s", snippet(b))
		}
		if want := fmt.Sprintf("CHG-%05d", created.ID); created.Reference != want {
			t.Fatalf("reference %q, want %q", created.Reference, want)
		}
		return created.ID
	}
	transition := func(changeID int, toKey string) []byte {
		path := fmt.Sprintf("/api/itsm/changes/%d/transition", changeID)
		st, b := admin.Post(t, path, map[string]any{"to_status_id": ids[toKey]})
		wantStatus(t, "POST", path, st, b, http.StatusOK)
		return b
	}

	// --- create lands in the initial status with the generated reference ----
	baselineID := createChange(changeBody("none", now.Add(24*time.Hour), now.Add(26*time.Hour)))
	st, b := admin.Get(t, fmt.Sprintf("/api/itsm/changes/%d", baselineID))
	wantStatus(t, "GET", "GET /api/itsm/changes/{id}", st, b, http.StatusOK)
	assertJSONField(t, b, "reference", fmt.Sprintf("CHG-%05d", baselineID))
	assertJSONField(t, b, "status_name", "Identified")
	assertJSONField(t, b, "status_category_name", "ITSM Change")
	assertJSONField(t, b, "allowed_transitions.0.to_status_name", "Triaged")

	// --- an illegal transition 400s with the allowed list -------------------
	st, b = admin.Post(t, fmt.Sprintf("/api/itsm/changes/%d/transition", baselineID), map[string]any{
		"to_status_id": ids["itsm-chg-completed"],
	})
	if st != http.StatusBadRequest {
		t.Fatalf("illegal transition: got %d: %s", st, snippet(b))
	}
	var errBody struct {
		Details struct {
			Allowed []struct {
				ToStatusID   int    `json:"to_status_id"`
				ToStatusName string `json:"to_status_name"`
			} `json:"allowed_transitions"`
		} `json:"details"`
	}
	if err := json.Unmarshal(b, &errBody); err != nil {
		t.Fatalf("parse transition error: %v: %s", err, snippet(b))
	}
	if len(errBody.Details.Allowed) != 1 || errBody.Details.Allowed[0].ToStatusName != "Triaged" {
		t.Fatalf("transition error allowed list = %+v, want exactly [Triaged]", errBody.Details.Allowed)
	}

	// --- happy path: …→build_test (retest)→implementing→completed = success -
	happyID := createChange(changeBody("full_outage", now.AddDate(0, 0, -5), now.AddDate(0, 0, -2)))
	for _, key := range []string{"itsm-chg-triaged", "itsm-chg-approval", "itsm-chg-scheduled", "itsm-chg-build_test", "itsm-chg-build_test", "itsm-chg-implementing", "itsm-chg-completed"} {
		transition(happyID, key)
	}
	happyPath := fmt.Sprintf("/api/itsm/changes/%d", happyID)
	st, b = admin.Get(t, happyPath)
	wantStatus(t, "GET", happyPath, st, b, http.StatusOK)
	assertJSONField(t, b, "status_name", "Completed")
	assertJSONField(t, b, "outcome", "success")

	// --- rollback path: …→rolled_back→completed = failed --------------------
	rollbackID := createChange(changeBody("full_outage", now.AddDate(0, 0, -5), now.AddDate(0, 0, -2)))
	for _, key := range []string{"itsm-chg-triaged", "itsm-chg-cab_review", "itsm-chg-scheduled", "itsm-chg-build_test", "itsm-chg-implementing", "itsm-chg-rolled_back", "itsm-chg-completed"} {
		transition(rollbackID, key)
	}
	st, b = admin.Get(t, fmt.Sprintf("/api/itsm/changes/%d", rollbackID))
	wantStatus(t, "GET", "GET rollback change", st, b, http.StatusOK)
	assertJSONField(t, b, "status_name", "Completed")
	assertJSONField(t, b, "outcome", "failed")

	// --- unknown CI reference 400s ------------------------------------------
	badBody := changeBody("none", now.Add(48*time.Hour), now.Add(50*time.Hour))
	badBody["asset_ids"] = []int{999999}
	st, b = admin.Post(t, "/api/itsm/changes", badBody)
	if st != http.StatusBadRequest {
		t.Fatalf("unknown CI create: got %d: %s", st, snippet(b))
	}

	// --- update replaces fields + CI links ----------------------------------
	updBody := changeBody("full_outage", now.AddDate(0, 0, -5), now.AddDate(0, 0, -2))
	updBody["title"] = "E2E change updated"
	updBody["team"] = "Platform"
	updBody["approver"] = "e2e-admin"
	updBody["release_name"] = "r-2026.12"
	updBody["asset_ids"] = []int{int(assetID)}
	st, b = admin.Put(t, happyPath, updBody)
	wantStatus(t, "PUT", happyPath, st, b, http.StatusOK)
	assertJSONField(t, b, "title", "E2E change updated")
	assertJSONField(t, b, "team", "Platform")
	assertJSONField(t, b, "assets.0.title", "E2E Change DB Server")

	// --- delete --------------------------------------------------------------
	st, b = admin.Delete(t, fmt.Sprintf("/api/itsm/changes/%d", baselineID))
	wantStatus(t, "DELETE", "DELETE /api/itsm/changes/{id}", st, b, http.StatusNoContent)
	st, b = admin.Get(t, fmt.Sprintf("/api/itsm/changes/%d", baselineID))
	wantStatus(t, "GET", "GET deleted change", st, b, http.StatusNotFound)

	// --- calendar: recurrence expansion + incident rows ----------------------
	typeRes2, err := e2eEnv.db.Query(`SELECT id FROM itsm_ticket_types WHERE is_active = TRUE ORDER BY id LIMIT 1`)
	if err != nil {
		t.Fatalf("query ticket types: %v", err)
	}
	var ticketTypeID int
	if !typeRes2.Next() {
		typeRes2.Close()
		t.Fatal("no active ticket type for incident fixtures")
	}
	if err := typeRes2.Scan(&ticketTypeID); err != nil {
		typeRes2.Close()
		t.Fatalf("scan ticket type: %v", err)
	}
	typeRes2.Close()

	var highID, medID int
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":          "E2E change incident (high)",
		"ticket_type_id": ticketTypeID,
		"priority":       "high",
	})
	wantStatus(t, "POST", "POST /api/itsm/tickets (high)", st, b, http.StatusCreated)
	var highTicket struct {
		ID int `json:"id"`
	}
	json.Unmarshal(b, &highTicket)
	highID = highTicket.ID
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":          "E2E change non-incident (medium)",
		"ticket_type_id": ticketTypeID,
		"priority":       "medium",
	})
	wantStatus(t, "POST", "POST /api/itsm/tickets (medium)", st, b, http.StatusCreated)
	var medTicket struct {
		ID int `json:"id"`
	}
	json.Unmarshal(b, &medTicket)
	medID = medTicket.ID

	today := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.UTC)
	st, b = admin.Post(t, "/api/itsm/change-windows", map[string]any{
		"name":       "E2E nightly blackout",
		"kind":       "blackout",
		"starts_at":  today.Format(time.RFC3339),
		"ends_at":    today.Add(time.Hour).Format(time.RFC3339),
		"recurrence": "DAILY",
	})
	wantStatus(t, "POST", "POST /api/itsm/change-windows", st, b, http.StatusCreated)

	calFrom := today.AddDate(0, 0, -7).Format("2006-01-02")
	calTo := today.AddDate(0, 0, 6).Format("2006-01-02")
	st, b = admin.Get(t, "/api/itsm/change-calendar?from="+calFrom+"&to="+calTo)
	wantStatus(t, "GET", "GET /api/itsm/change-calendar", st, b, http.StatusOK)
	var cal struct {
		Changes []struct {
			ID int `json:"id"`
		} `json:"changes"`
		Windows []struct {
			ID         int     `json:"id"`
			Name       string  `json:"name"`
			Kind       string  `json:"kind"`
			Recurrence *string `json:"recurrence"`
			StartsAt   string  `json:"starts_at"`
		} `json:"windows"`
		Incidents []struct {
			ID        int    `json:"id"`
			Reference string `json:"reference"`
			Priority  string `json:"priority"`
			Status    string `json:"status"`
		} `json:"incidents"`
	}
	if err := json.Unmarshal(b, &cal); err != nil {
		t.Fatalf("parse calendar: %v: %s", err, snippet(b))
	}
	blackoutOccurrences := 0
	for _, win := range cal.Windows {
		if win.Name == "E2E nightly blackout" {
			blackoutOccurrences++
		}
	}
	if blackoutOccurrences != 7 {
		t.Fatalf("recurring blackout expanded to %d occurrences in [%s, %s], want 7", blackoutOccurrences, calFrom, calTo)
	}
	changeIDs := map[int]bool{}
	for _, chg := range cal.Changes {
		changeIDs[chg.ID] = true
	}
	if !changeIDs[happyID] || !changeIDs[rollbackID] {
		t.Fatalf("calendar changes missing fixtures: %s", snippet(b))
	}
	highSeen, medSeen := false, false
	for _, inc := range cal.Incidents {
		switch inc.ID {
		case highID:
			highSeen = true
			if inc.Priority != "high" || inc.Status != "open" {
				t.Fatalf("incident row %+v, want high/open", inc)
			}
			if want := fmt.Sprintf("ITSM-%05d", highID); inc.Reference != want {
				t.Fatalf("incident reference %q, want %q", inc.Reference, want)
			}
		case medID:
			medSeen = true
		}
	}
	if !highSeen {
		t.Fatalf("calendar incidents missing the high-priority ticket: %s", snippet(b))
	}
	if medSeen {
		t.Fatalf("calendar incidents must not include non-high tickets: %s", snippet(b))
	}

	// --- metrics on the controlled fixtures ---------------------------------
	// Two full-outage changes with 72h windows inside the last 30 days, both
	// completed, linked to the same single CI:
	//   downtime = 2 × 72h = 144h; denominator = 1 CI × 30 days × 24h = 720h
	//   availability = 100 × (1 − 144/720) = 80
	//   success = 1 of (1 success + 1 failed) = 50%
	st, b = admin.Get(t, "/api/itsm/change-metrics?days=30")
	wantStatus(t, "GET", "GET /api/itsm/change-metrics", st, b, http.StatusOK)
	assertJSONField(t, b, "availability_pct", 80)
	assertJSONField(t, b, "success_rate_pct", 50)
	assertJSONField(t, b, "total_changes", 2)
	assertJSONField(t, b, "scheduled_changes", 0)
	assertJSONField(t, b, "in_window_outage_hours", 144)
	assertJSONField(t, b, "tracked_ci_count", 1)

	// --- windows CRUD + validation 400s --------------------------------------
	invalidBodies := []map[string]any{
		{"name": "bad recurrence", "kind": "blackout", "starts_at": today.Format(time.RFC3339), "ends_at": today.Add(time.Hour).Format(time.RFC3339), "recurrence": "WEEKLY:MONDAY"},
		{"name": "bad kind", "kind": "vacation", "starts_at": today.Format(time.RFC3339), "ends_at": today.Add(time.Hour).Format(time.RFC3339)},
		{"name": "inverted window", "kind": "freeze", "starts_at": today.Add(2 * time.Hour).Format(time.RFC3339), "ends_at": today.Format(time.RFC3339)},
	}
	for i, body := range invalidBodies {
		st, b = admin.Post(t, "/api/itsm/change-windows", body)
		if st != http.StatusBadRequest {
			t.Fatalf("invalid window body #%d: got %d: %s", i, st, snippet(b))
		}
	}
	st, b = admin.Post(t, "/api/itsm/change-windows", map[string]any{
		"name":       "E2E weekly maintenance",
		"kind":       "maintenance",
		"starts_at":  today.Add(48 * time.Hour).Format(time.RFC3339),
		"ends_at":    today.Add(50 * time.Hour).Format(time.RFC3339),
		"recurrence": "WEEKLY:MON,WED",
	})
	wantStatus(t, "POST", "POST /api/itsm/change-windows (valid)", st, b, http.StatusCreated)
	var weeklyWin struct {
		ID int `json:"id"`
	}
	json.Unmarshal(b, &weeklyWin)
	st, b = admin.Get(t, "/api/itsm/change-windows")
	wantStatus(t, "GET", "GET /api/itsm/change-windows", st, b, http.StatusOK)
	var winList []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &winList); err != nil {
		t.Fatalf("parse windows list: %v: %s", err, snippet(b))
	}
	foundWeekly := false
	for _, win := range winList {
		if win.ID == weeklyWin.ID {
			foundWeekly = true
		}
	}
	if !foundWeekly {
		t.Fatalf("windows list missing the created window: %s", snippet(b))
	}
	st, b = admin.Put(t, fmt.Sprintf("/api/itsm/change-windows/%d", weeklyWin.ID), map[string]any{
		"name":       "E2E weekly maintenance (renamed)",
		"kind":       "maintenance",
		"starts_at":  today.Add(48 * time.Hour).Format(time.RFC3339),
		"ends_at":    today.Add(50 * time.Hour).Format(time.RFC3339),
		"recurrence": "MONTHLY:15",
	})
	wantStatus(t, "PUT", "PUT /api/itsm/change-windows/{id}", st, b, http.StatusOK)
	assertJSONField(t, b, "name", "E2E weekly maintenance (renamed)")
	st, b = admin.Delete(t, fmt.Sprintf("/api/itsm/change-windows/%d", weeklyWin.ID))
	wantStatus(t, "DELETE", "DELETE /api/itsm/change-windows/{id}", st, b, http.StatusNoContent)
	st, b = admin.Delete(t, fmt.Sprintf("/api/itsm/change-windows/%d", weeklyWin.ID))
	wantStatus(t, "DELETE", "DELETE deleted window", st, b, http.StatusNotFound)
}

// TestITSMTicketGroupBacklogAssignment covers ITSM phase 5: the
// assignee-group / backlog picker source, group assignment on tickets, and
// the gated backlog-task assignment (config toggle, item filing on create
// and on workspace change, 400 when the toggle is off).
func TestITSMTicketGroupBacklogAssignment(t *testing.T) {
	admin := e2eEnv.admin

	// Seed a group with two active members (direct SQL: the cookie API has
	// no members-for-caller endpoint), a member-less group that must stay
	// out of the assignee picker, and a workspace to file backlog tasks in.
	memberA := createUser(t, "e2e-itsm-agr1@example.test", "e2eitsmagr1", "E2eItsMAgr1!1")
	memberB := createUser(t, "e2e-itsm-agr2@example.test", "e2eitsmagr2", "E2eItsMAgr2!1")
	groupRes, err := e2eEnv.db.Exec(`INSERT INTO groups (name, description, is_active) VALUES ('E2E Assign Group', 'e2e assignee group', true)`)
	if err != nil {
		t.Fatalf("seed assign group: %v", err)
	}
	groupID, _ := groupRes.LastInsertId()
	for _, uid := range []int{memberA, memberB} {
		if _, err := e2eEnv.db.Exec(`INSERT INTO group_members (group_id, user_id) VALUES (?, ?)`, groupID, uid); err != nil {
			t.Fatalf("seed group member: %v", err)
		}
	}
	emptyGroupRes, err := e2eEnv.db.Exec(`INSERT INTO groups (name, description, is_active) VALUES ('E2E Empty Group', 'no members', true)`)
	if err != nil {
		t.Fatalf("seed empty group: %v", err)
	}
	emptyGroupID, _ := emptyGroupRes.LastInsertId()
	wsKey := wscfgWSKey(t)
	wsID := createWorkspace(t, admin, wsKey)

	var ticketIDs, itemIDs []int
	t.Cleanup(func() {
		// LIFO: tickets (comments cascade) -> filed items -> group (members
		// cascade) -> reset the module toggle so later tests see the default.
		deleteByIDs := func(table string, ids []int) {
			if len(ids) == 0 {
				return
			}
			ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
			args := make([]any, len(ids))
			for i, id := range ids {
				args[i] = id
			}
			if _, err := e2eEnv.db.Exec(`DELETE FROM `+table+` WHERE id IN (`+ph+`)`, args...); err != nil {
				t.Errorf("cleanup %s: %v", table, err)
			}
		}
		deleteByIDs("itsm_tickets", ticketIDs)
		deleteByIDs("items", itemIDs)
		if _, err := e2eEnv.db.Exec(`DELETE FROM groups WHERE id IN (?, ?)`, groupID, emptyGroupID); err != nil {
			t.Errorf("cleanup assign groups: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`UPDATE system_settings SET value = 'false' WHERE key = 'itsm.backlog_assignment_enabled'`); err != nil {
			t.Errorf("reset backlog toggle: %v", err)
		}
	})

	typeIDRow := dbQueryOne(t, `SELECT id FROM itsm_ticket_types ORDER BY id LIMIT 1`)
	if typeIDRow == nil {
		t.Fatal("no ticket types seeded")
	}
	typeID := cfInt(typeIDRow["id"])

	// 1. Assign-options: the seeded group is listed with both members; the
	// backlog toggle defaults to off; the caller's workspace and item types
	// are offered.
	st, b := admin.Get(t, "/api/itsm/assign-options")
	wantStatus(t, "GET", "/api/itsm/assign-options", st, b, http.StatusOK)
	var opts struct {
		Groups []struct {
			ID      int    `json:"id"`
			Name    string `json:"name"`
			Members []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"members"`
		} `json:"groups"`
		Backlog struct {
			Enabled    bool `json:"enabled"`
			Workspaces []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"workspaces"`
			ItemTypes []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"item_types"`
		} `json:"backlog"`
	}
	if err := json.Unmarshal(b, &opts); err != nil {
		t.Fatalf("assign-options JSON: %v: %s", err, snippet(b))
	}
	groupSeen, wsSeen, memberASeen, memberBSeen := false, false, false, false
	for _, g := range opts.Groups {
		if int64(g.ID) != groupID {
			continue
		}
		groupSeen = true
		if g.Name != "E2E Assign Group" {
			t.Errorf("group name = %q, want %q", g.Name, "E2E Assign Group")
		}
		for _, m := range g.Members {
			if m.ID == memberA {
				memberASeen = true
			}
			if m.ID == memberB {
				memberBSeen = true
			}
		}
	}
	if !groupSeen {
		t.Fatalf("assign-options missing group %d: %s", groupID, snippet(b))
	}
	if !memberASeen || !memberBSeen {
		t.Errorf("group members missing seeded users %d/%d: %s", memberA, memberB, snippet(b))
	}
	for _, g := range opts.Groups {
		if int64(g.ID) == emptyGroupID {
			t.Error("assign-options should not offer groups without members")
			break
		}
	}
	if opts.Backlog.Enabled {
		t.Error("backlog assignment should be disabled by default")
	}
	for _, w := range opts.Backlog.Workspaces {
		if w.ID == wsID {
			wsSeen = true
		}
	}
	if !wsSeen {
		t.Errorf("assign-options workspaces missing %d: %s", wsID, snippet(b))
	}
	if len(opts.Backlog.ItemTypes) == 0 {
		t.Error("assign-options missing item types")
	}

	// 2. Group-only assignment: the detail carries the group name.
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":             "E2E ITSM group ticket",
		"ticket_type_id":    typeID,
		"assignee_group_id": groupID,
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusCreated)
	var groupTicket struct {
		ID                int    `json:"id"`
		AssigneeGroupName string `json:"assignee_group_name"`
	}
	if err := json.Unmarshal(b, &groupTicket); err != nil {
		t.Fatalf("created ticket JSON: %v: %s", err, snippet(b))
	}
	ticketIDs = append(ticketIDs, groupTicket.ID)
	assertJSONField(t, b, "assignee_group_id", int(groupID))
	assertJSONField(t, b, "assignee_group_name", "E2E Assign Group")
	ticketPath := fmt.Sprintf("/api/itsm/tickets/%d", groupTicket.ID)
	st, b = admin.Get(t, ticketPath)
	wantStatus(t, "GET", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "assignee_group_name", "E2E Assign Group")

	// 3. Assign to a group member: both the assignee and the group stay set.
	st, b = admin.Put(t, ticketPath, map[string]any{"assignee_id": memberA})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	assertJSONField(t, b, "assignee_id", memberA)
	assertJSONField(t, b, "assignee_group_id", int(groupID))

	// 4. Enable backlog; create a ticket with workspace + item type: the
	// task is filed in the workspace and linked to the ticket.
	st, b = admin.Put(t, "/api/itsm/config", map[string]any{"backlog_assignment_enabled": true})
	wantStatus(t, "PUT", "/api/itsm/config", st, b, http.StatusOK)
	assertJSONField(t, b, "backlog_assignment_enabled", true)

	itemTypeID := cfAnyItemType(t)
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":                "E2E ITSM backlog ticket",
		"ticket_type_id":       typeID,
		"priority":             "high",
		"backlog_workspace_id": wsID,
		"backlog_item_type_id": itemTypeID,
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusCreated)
	var backlogTicket struct {
		ID                   int    `json:"id"`
		BacklogItemID        *int   `json:"backlog_item_id"`
		BacklogItemReference string `json:"backlog_item_reference"`
	}
	if err := json.Unmarshal(b, &backlogTicket); err != nil {
		t.Fatalf("backlog ticket JSON: %v: %s", err, snippet(b))
	}
	ticketIDs = append(ticketIDs, backlogTicket.ID)
	if backlogTicket.BacklogItemID == nil {
		t.Fatalf("backlog ticket missing backlog_item_id: %s", snippet(b))
	}
	itemIDs = append(itemIDs, *backlogTicket.BacklogItemID)
	if !strings.HasPrefix(backlogTicket.BacklogItemReference, wsKey+"-") {
		t.Errorf("backlog_item_reference = %q, want prefix %q", backlogTicket.BacklogItemReference, wsKey+"-")
	}
	itemRow := dbQueryOne(t, `
		SELECT i.workspace_id, i.title, p.name AS priority
		FROM items i JOIN priorities p ON p.id = i.priority_id
		WHERE i.id = ?`, *backlogTicket.BacklogItemID)
	if itemRow == nil {
		t.Fatalf("filed item %d not found", *backlogTicket.BacklogItemID)
	}
	if cfInt(itemRow["workspace_id"]) != wsID {
		t.Errorf("filed item workspace = %v, want %d", itemRow["workspace_id"], wsID)
	}
	if itemRow["title"] != "E2E ITSM backlog ticket" {
		t.Errorf("filed item title = %v", itemRow["title"])
	}
	if !strings.EqualFold(fmt.Sprint(itemRow["priority"]), "high") {
		t.Errorf("filed item priority = %v, want High", itemRow["priority"])
	}

	// 5. Update: setting a backlog workspace on a ticket that had none files
	// one task; repeating the same workspace never duplicates.
	st, b = admin.Put(t, ticketPath, map[string]any{"backlog_workspace_id": wsID})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	var linkedTicket struct {
		BacklogItemID *int `json:"backlog_item_id"`
	}
	if err := json.Unmarshal(b, &linkedTicket); err != nil {
		t.Fatalf("linked ticket JSON: %v: %s", err, snippet(b))
	}
	if linkedTicket.BacklogItemID == nil {
		t.Fatalf("updated ticket missing backlog_item_id: %s", snippet(b))
	}
	itemIDs = append(itemIDs, *linkedTicket.BacklogItemID)
	if *linkedTicket.BacklogItemID == *backlogTicket.BacklogItemID {
		t.Error("workspace change should file a fresh item")
	}
	itemsBefore := dbCount(t, "items", "workspace_id = ?", wsID)
	st, b = admin.Put(t, ticketPath, map[string]any{"backlog_workspace_id": wsID})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	var sameTicket struct {
		BacklogItemID *int `json:"backlog_item_id"`
	}
	if err := json.Unmarshal(b, &sameTicket); err != nil {
		t.Fatalf("same-workspace ticket JSON: %v: %s", err, snippet(b))
	}
	if sameTicket.BacklogItemID == nil || *sameTicket.BacklogItemID != *linkedTicket.BacklogItemID {
		t.Errorf("same-workspace update changed the item link: %v", sameTicket.BacklogItemID)
	}
	if after := dbCount(t, "items", "workspace_id = ?", wsID); after != itemsBefore {
		t.Errorf("same-workspace update filed a duplicate: %d -> %d", itemsBefore, after)
	}

	// 6. Backlog disabled: create is rejected; update ignores the field and
	// keeps the existing link.
	st, b = admin.Put(t, "/api/itsm/config", map[string]any{"backlog_assignment_enabled": false})
	wantStatus(t, "PUT", "/api/itsm/config", st, b, http.StatusOK)
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":                "E2E ITSM disabled backlog ticket",
		"ticket_type_id":       typeID,
		"backlog_workspace_id": wsID,
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusBadRequest)

	backlogPath := fmt.Sprintf("/api/itsm/tickets/%d", backlogTicket.ID)
	st, b = admin.Put(t, backlogPath, map[string]any{"backlog_workspace_id": 0})
	wantStatus(t, "PUT", backlogPath, st, b, http.StatusOK)
	assertJSONField(t, b, "backlog_workspace_id", wsID)
	assertJSONField(t, b, "backlog_item_id", *backlogTicket.BacklogItemID)
}

func TestITSMTicketNotifications(t *testing.T) {
	admin := e2eEnv.admin

	// Fake Teams/Slack incoming-webhook endpoints: capture every POST body.
	var mu sync.Mutex
	var teamsPayloads, slackPayloads []string
	newCapture := func(dst *[]string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			*dst = append(*dst, string(body))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
	}
	teamsSrv := newCapture(&teamsPayloads)
	defer teamsSrv.Close()
	slackSrv := newCapture(&slackPayloads)
	defer slackSrv.Close()

	var ticketIDs []int
	t.Cleanup(func() {
		// LIFO: tickets (comments cascade) first, then reset the five
		// notification settings so later tests see the defaults.
		if len(ticketIDs) > 0 {
			ph := strings.TrimSuffix(strings.Repeat("?,", len(ticketIDs)), ",")
			args := make([]any, len(ticketIDs))
			for i, id := range ticketIDs {
				args[i] = id
			}
			if _, err := e2eEnv.db.Exec(`DELETE FROM itsm_tickets WHERE id IN (`+ph+`)`, args...); err != nil {
				t.Errorf("cleanup notify tickets: %v", err)
			}
		}
		if _, err := e2eEnv.db.Exec(`UPDATE system_settings SET value = 'false' WHERE key IN ('itsm.notify_email_enabled', 'itsm.notify_teams_enabled', 'itsm.notify_slack_enabled')`); err != nil {
			t.Errorf("reset notify toggles: %v", err)
		}
		if _, err := e2eEnv.db.Exec(`UPDATE system_settings SET value = '' WHERE key IN ('itsm.notify_teams_webhook', 'itsm.notify_slack_webhook')`); err != nil {
			t.Errorf("reset notify webhooks: %v", err)
		}
	})

	// 1. Config round-trip: enable all three channels. The webhook URLs are
	// write-only — GET must not leak them, only the presence flags.
	st, b := admin.Put(t, "/api/itsm/config", map[string]any{
		"notify_email_enabled": true,
		"notify_teams_enabled": true,
		"notify_teams_webhook": teamsSrv.URL,
		"notify_slack_enabled": true,
		"notify_slack_webhook": slackSrv.URL,
	})
	wantStatus(t, "PUT", "/api/itsm/config", st, b, http.StatusOK)
	st, b = admin.Get(t, "/api/itsm/config")
	wantStatus(t, "GET", "/api/itsm/config", st, b, http.StatusOK)
	if strings.Contains(string(b), teamsSrv.URL) || strings.Contains(string(b), slackSrv.URL) {
		t.Fatalf("config GET leaked a webhook URL: %s", b)
	}
	var cfg struct {
		NotifyEmailEnabled    bool `json:"notify_email_enabled"`
		NotifyTeamsEnabled    bool `json:"notify_teams_enabled"`
		NotifyTeamsWebhookSet bool `json:"notify_teams_webhook_set"`
		NotifySlackEnabled    bool `json:"notify_slack_enabled"`
		NotifySlackWebhookSet bool `json:"notify_slack_webhook_set"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfg.NotifyEmailEnabled || !cfg.NotifyTeamsEnabled || !cfg.NotifyTeamsWebhookSet || !cfg.NotifySlackEnabled || !cfg.NotifySlackWebhookSet {
		t.Fatalf("config flags not persisted: %+v", cfg)
	}

	// 2. Test endpoint exercises the enabled channels.
	st, b = admin.Post(t, "/api/itsm/notifications/test", map[string]any{})
	wantStatus(t, "POST", "/api/itsm/notifications/test", st, b, http.StatusOK)
	var testRes struct {
		Results map[string]string `json:"results"`
	}
	if err := json.Unmarshal(b, &testRes); err != nil {
		t.Fatalf("decode test results: %v", err)
	}
	if testRes.Results["teams"] != "sent" || testRes.Results["slack"] != "sent" {
		t.Fatalf("expected teams/slack sent, got %+v", testRes.Results)
	}
	// The email channel is enabled, so it must appear in the results; the
	// exact outcome depends on whether the instance has SMTP configured.
	if testRes.Results["email"] == "" {
		t.Fatalf("email channel missing from test results: %+v", testRes.Results)
	}
	mu.Lock()
	teamsHits, slackHits := len(teamsPayloads), len(slackPayloads)
	mu.Unlock()
	if teamsHits != 1 || slackHits != 1 {
		t.Fatalf("expected 1 test delivery per webhook, got teams=%d slack=%d", teamsHits, slackHits)
	}

	// 3. Ticket creation fires the created event on both webhooks.
	typeIDRow := dbQueryOne(t, `SELECT id FROM itsm_ticket_types ORDER BY id LIMIT 1`)
	if typeIDRow == nil {
		t.Fatal("no ticket types seeded")
	}
	typeID := cfInt(typeIDRow["id"])
	st, b = admin.Post(t, "/api/itsm/tickets", map[string]any{
		"title":           "Notify e2e ticket",
		"ticket_type_id":  typeID,
		"requester_email": "notify-requester@example.test",
	})
	wantStatus(t, "POST", "/api/itsm/tickets", st, b, http.StatusCreated)
	var created struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(b, &created); err != nil {
		t.Fatalf("decode created ticket: %v", err)
	}
	ticketIDs = append(ticketIDs, created.ID)
	ref := fmt.Sprintf("ITSM-%05d", created.ID)
	mu.Lock()
	teamsBody, slackBody := teamsPayloads[len(teamsPayloads)-1], slackPayloads[len(slackPayloads)-1]
	mu.Unlock()
	for name, payload := range map[string]string{"teams": teamsBody, "slack": slackBody} {
		var msg struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(payload), &msg); err != nil {
			t.Fatalf("decode %s payload %q: %v", name, payload, err)
		}
		if !strings.Contains(msg.Text, ref) || !strings.Contains(msg.Text, "created") {
			t.Fatalf("%s created notification missing ref/event: %q", name, msg.Text)
		}
	}

	// 4. Status change fires status_changed.
	ticketPath := fmt.Sprintf("/api/itsm/tickets/%d", created.ID)
	st, b = admin.Put(t, ticketPath, map[string]any{"status": "in_progress"})
	wantStatus(t, "PUT", ticketPath, st, b, http.StatusOK)
	mu.Lock()
	teamsBody = teamsPayloads[len(teamsPayloads)-1]
	mu.Unlock()
	if !strings.Contains(teamsBody, "in_progress") {
		t.Fatalf("status notification missing new status: %q", teamsBody)
	}

	// 5. Comment fires comment_added.
	st, b = admin.Post(t, ticketPath+"/comments", map[string]any{"body": "notify e2e comment"})
	wantStatus(t, "POST", ticketPath+"/comments", st, b, http.StatusCreated)
	mu.Lock()
	teamsBody = teamsPayloads[len(teamsPayloads)-1]
	mu.Unlock()
	if !strings.Contains(teamsBody, "new comment") {
		t.Fatalf("comment notification missing: %q", teamsBody)
	}

	// 6. mine=1 matches by requester email even when created_by is NULL
	// (the public-intake case), and excludes other requesters.
	mineRes, err := e2eEnv.db.Exec(`
		INSERT INTO itsm_tickets (title, description, ticket_type_id, status, priority, requester_name, requester_email, created_by, source, triage_state)
		VALUES ('Mine by email', '', ?, 'open', 'medium', 'E2E Requester', ?, NULL, 'public', 'none')`, typeID, adminEmail)
	if err != nil {
		t.Fatalf("seed mine ticket: %v", err)
	}
	mineID, _ := mineRes.LastInsertId()
	ticketIDs = append(ticketIDs, int(mineID))
	otherRes, err := e2eEnv.db.Exec(`
		INSERT INTO itsm_tickets (title, description, ticket_type_id, status, priority, requester_name, requester_email, created_by, source, triage_state)
		VALUES ('Not mine', '', ?, 'open', 'medium', 'Other Requester', 'other-requester@example.test', NULL, 'public', 'none')`, typeID)
	if err != nil {
		t.Fatalf("seed other ticket: %v", err)
	}
	otherID, _ := otherRes.LastInsertId()
	ticketIDs = append(ticketIDs, int(otherID))

	st, b = admin.Get(t, "/api/itsm/tickets?mine=1")
	wantStatus(t, "GET", "/api/itsm/tickets?mine=1", st, b, http.StatusOK)
	var mineList []struct {
		ID             int    `json:"id"`
		RequesterEmail string `json:"requester_email"`
	}
	if err := json.Unmarshal(b, &mineList); err != nil {
		t.Fatalf("decode mine list: %v", err)
	}
	hasMine, hasOther := false, false
	for _, row := range mineList {
		if row.ID == int(mineID) {
			hasMine = true
		}
		if row.ID == int(otherID) {
			hasOther = true
		}
	}
	if !hasMine {
		t.Fatal("mine=1 did not include the ticket matching the caller's requester email")
	}
	if hasOther {
		t.Fatal("mine=1 leaked a ticket belonging to another requester")
	}
}

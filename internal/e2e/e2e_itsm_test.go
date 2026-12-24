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

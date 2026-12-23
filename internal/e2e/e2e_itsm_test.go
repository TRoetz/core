// e2e_itsm_test.go covers the ITSM (IT Service Management) ticket module:
// UC-I1 the seeded ticket catalogue, ITSM group and module grants exist on a
// fresh install, UC-I2 the ticket lifecycle (log → list → comment → triage),
// and UC-I3 delete protection for a ticket type still in use.
package e2e

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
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

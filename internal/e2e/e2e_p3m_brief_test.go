package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestP3MProjectBrief covers the project delivery brief: the fixed 15-section
// tree with per-section page links, the built-in page template, link/unlink
// validation, and cascade on project deletion.
func TestP3MProjectBrief(t *testing.T) {
	admin := e2eEnv.admin

	wsID := createWorkspace(t, admin, "e2epbrief")
	status, body := admin.Post(t, fmt.Sprintf("/api/v2/workspaces/%d/pages", wsID), map[string]any{
		"title":   "E2E Brief Page",
		"content": "# E2E brief",
	})
	wantStatus(t, "POST", "/api/v2/workspaces/{id}/pages", status, body, http.StatusCreated)
	pageID := cfExtractID(t, body)

	pfID := p3mE2eCreatePortfolio(t, admin, "E2E Brief Portfolio")
	prID := p3mE2eCreateProject(t, admin, "E2E Brief Project", map[string]any{"portfolio_id": pfID})
	briefPath := fmt.Sprintf("/api/p3m/projects/%d/brief", prID)

	t.Run("GetReturnsAllFifteenSectionsUnlinked", func(t *testing.T) {
		status, body := admin.Get(t, briefPath)
		wantStatus(t, "GET", "/api/p3m/projects/{id}/brief", status, body, http.StatusOK)
		root := mustJSON(t, body).(map[string]any)

		sections, ok := root["sections"].([]any)
		if !ok {
			t.Fatalf("sections missing or not an array: %s", snippet(body))
		}
		if len(sections) != 15 {
			t.Fatalf("sections length = %d, want 15", len(sections))
		}
		first := sections[0].(map[string]any)
		if got := cfStr(first["section_key"]); got != "scope_in" {
			t.Fatalf("first section_key = %q, want scope_in", got)
		}
		if first["page_id"] != nil {
			t.Fatalf("scope_in page_id = %v, want nil (unlinked)", first["page_id"])
		}

		tmpl, ok := root["template"].(map[string]any)
		if !ok {
			t.Fatalf("template missing: %s", snippet(body))
		}
		if got := cfStr(tmpl["title_format"]); got != "Delivery Brief — {project} — {section}" {
			t.Fatalf("title_format = %q, want the brief title format", got)
		}
		if !strings.Contains(cfStr(tmpl["body_template"]), "Are we deliberately not doing it?") {
			t.Fatalf("body_template missing the simple-rule rows: %s", snippet(body))
		}
		guidance, ok := tmpl["guidance"].(map[string]any)
		if !ok {
			t.Fatalf("guidance missing: %s", snippet(body))
		}
		if cfStr(guidance["scope_out"]) == "" {
			t.Fatalf("guidance[scope_out] empty, want section guidance")
		}
	})

	t.Run("LinkSectionToPage", func(t *testing.T) {
		status, body := admin.Put(t, briefPath+"/scope_in", map[string]any{"page_id": pageID})
		wantStatus(t, "PUT", "/api/p3m/projects/{id}/brief/{section_key} (link)", status, body, http.StatusOK)

		status, body = admin.Get(t, briefPath)
		wantStatus(t, "GET", "/api/p3m/projects/{id}/brief (after link)", status, body, http.StatusOK)
		root := mustJSON(t, body).(map[string]any)
		sections := root["sections"].([]any)
		for _, sV := range sections {
			s := sV.(map[string]any)
			if cfStr(s["section_key"]) != "scope_in" {
				continue
			}
			if got := cfInt(s["page_id"]); got != pageID {
				t.Fatalf("scope_in page_id = %d, want %d", got, pageID)
			}
			if got := cfStr(s["page_title"]); got != "E2E Brief Page" {
				t.Fatalf("scope_in page_title = %q, want E2E Brief Page", got)
			}
			if got := cfInt(s["page_workspace_id"]); got != wsID {
				t.Fatalf("scope_in page_workspace_id = %d, want %d", got, wsID)
			}
			return
		}
		t.Fatalf("scope_in section not in response")
	})

	t.Run("InvalidSectionKeyRejected", func(t *testing.T) {
		status, body := admin.Put(t, briefPath+"/bogus", map[string]any{"page_id": pageID})
		wantStatus(t, "PUT", "/api/p3m/projects/{id}/brief/{section_key} (bogus key)", status, body, http.StatusBadRequest)
	})

	t.Run("MissingPageRejected", func(t *testing.T) {
		status, body := admin.Put(t, briefPath+"/scope_out", map[string]any{"page_id": 99999999})
		wantStatus(t, "PUT", "/api/p3m/projects/{id}/brief/{section_key} (missing page)", status, body, http.StatusNotFound)
	})

	t.Run("UnlinkSection", func(t *testing.T) {
		status, body := admin.Put(t, briefPath+"/scope_in", map[string]any{"page_id": nil})
		wantStatus(t, "PUT", "/api/p3m/projects/{id}/brief/{section_key} (unlink)", status, body, http.StatusOK)

		status, body = admin.Get(t, briefPath)
		wantStatus(t, "GET", "/api/p3m/projects/{id}/brief (after unlink)", status, body, http.StatusOK)
		root := mustJSON(t, body).(map[string]any)
		sections := root["sections"].([]any)
		for _, sV := range sections {
			s := sV.(map[string]any)
			if cfStr(s["section_key"]) != "scope_in" {
				continue
			}
			if s["page_id"] != nil {
				t.Fatalf("scope_in page_id = %v after unlink, want nil", s["page_id"])
			}
			if s["page_title"] != nil {
				t.Fatalf("scope_in page_title = %v after unlink, want nil", s["page_title"])
			}
			return
		}
		t.Fatalf("scope_in section not in response")
	})

	t.Run("UnknownProject404", func(t *testing.T) {
		status, body := admin.Get(t, "/api/p3m/projects/99999999/brief")
		wantStatus(t, "GET", "/api/p3m/projects/{id}/brief (unknown project)", status, body, http.StatusNotFound)
	})

	t.Run("DeleteProjectCascadesBriefRows", func(t *testing.T) {
		status, body := admin.Put(t, briefPath+"/risks", map[string]any{"page_id": pageID})
		wantStatus(t, "PUT", "/api/p3m/projects/{id}/brief/{section_key} (before delete)", status, body, http.StatusOK)

		status, body = admin.Delete(t, fmt.Sprintf("/api/p3m/projects/%d", prID))
		wantStatus(t, "DELETE", "/api/p3m/projects/{id}", status, body, http.StatusNoContent)

		row := dbQueryOne(t, "SELECT COUNT(*) AS n FROM p3m_brief_sections WHERE project_id = ?", prID)
		if got := cfInt(row["n"]); got != 0 {
			t.Fatalf("brief rows after project delete = %d, want 0 (cascade)", got)
		}
	})
}

package handlers

import (
	"net/http"
	"time"

	"windshift/internal/models"
)

// ---------------------------------------------------------------------------
// Project delivery brief: a fixed 15-section tree per project whose narrative
// content lives in workspace pages. Each section either links an existing
// page or gets one created from the built-in template below, which embeds
// the "simple rule" decision table and the
// assumption/dependency/constraint/risk distinction.
// ---------------------------------------------------------------------------

const p3mBriefTitleFormat = "Delivery Brief — {project} — {section}"

const p3mBriefBodyTemplate = `# Delivery Brief — {project} — {section}

## The simple rule

When reviewing a statement, ask:

| Question | Where it belongs |
|---|---|
| Are we doing it? | Scope |
| Are we deliberately not doing it? | Out of Scope |
| Are we relying on it being true? | Assumption |
| Is it a restriction we cannot change? | Constraint |
| Must the delivered solution do it? | Requirement |
| Can we prove it has been delivered? | Acceptance criterion |

## The distinction

- **Assumption** = something we believe to be true for planning/design purposes but have not yet established or controlled.
- **Dependency** = something external that the delivery relies on and which must exist, happen, or be delivered.
- **Constraint** = a condition we must work within.
- **Risk** = what could happen if an assumption proves false or a dependency fails.

## {section}

{guidance}
`

var p3mBriefGuidance = map[string]string{
	"scope_in":            "List what we are doing. This defines the boundary of the work.",
	"scope_out":           "List what we are explicitly not doing. Prevents adjacent work being assumed to be included.",
	"req_functional":      "Functional requirements: what the delivered solution must do. Measurable obligations only.",
	"req_nonfunctional":   "Non-functional requirements: performance, usability, reliability and maintainability targets.",
	"req_security":        "Security requirements: confidentiality, integrity, availability and compliance obligations.",
	"req_data":            "Data requirements: data that must be handled, stored, migrated or retained.",
	"req_integration":     "Integration requirements: systems and interfaces the solution must connect with.",
	"dep_internal":        "Internal dependencies: things within our own organisation that must exist, happen, or be delivered first.",
	"dep_external":        "External dependencies: things owned outside our organisation that the delivery relies on.",
	"dep_technical":       "Technical dependencies: platforms, services or tooling the solution depends on.",
	"dep_delivery":        "Delivery dependencies: sequencing, releases or deliveries on which this work depends.",
	"constraints":         "List the conditions we must work within: fixed dates, budget caps, standards, staffing limits.",
	"assumptions":         "List what we are treating as true but have not yet established or controlled. Each item should be checkable.",
	"risks":               "List what could happen if an assumption proves false or a dependency fails. Score and track each risk in the RAID register.",
	"acceptance_criteria": "List the observable criteria that prove the delivery is complete. Each must be checkable against the delivered solution.",
}

type p3mBriefSectionResponse struct {
	SectionKey      string  `json:"section_key"`
	Label           string  `json:"label"`
	Group           string  `json:"group"`
	PageID          *int    `json:"page_id"`
	PageTitle       *string `json:"page_title"`
	PageWorkspaceID *int    `json:"page_workspace_id"`
}

type p3mBriefTemplateResponse struct {
	TitleFormat  string            `json:"title_format"`
	BodyTemplate string            `json:"body_template"`
	Guidance     map[string]string `json:"guidance"`
}

type p3mBriefResponse struct {
	ProjectID int                        `json:"project_id"`
	Sections  []p3mBriefSectionResponse  `json:"sections"`
	Template  p3mBriefTemplateResponse   `json:"template"`
}

// p3mBriefSectionDefByKey looks up the fixed section definition for key.
func p3mBriefSectionDefByKey(key string) (models.P3MBriefSectionDef, bool) {
	for _, def := range models.P3MBriefSectionDefs {
		if def.Key == key {
			return def, true
		}
	}
	return models.P3MBriefSectionDef{}, false
}

// p3mBriefSectionResp builds the response row for one (project, section_key)
// from the LEFT JOIN with pages; missing page values stay nil.
func p3mBriefSectionResp(def models.P3MBriefSectionDef, pageID *int, pageTitle *string, pageWorkspaceID *int) p3mBriefSectionResponse {
	return p3mBriefSectionResponse{
		SectionKey:      def.Key,
		Label:           def.Label,
		Group:           def.Group,
		PageID:          pageID,
		PageTitle:       pageTitle,
		PageWorkspaceID: pageWorkspaceID,
	}
}

// GetProjectBrief handles GET /api/p3m/projects/{id}/brief. All 15 sections
// are always returned in tree order, linked or not, plus the built-in page
// template for seeding new section pages.
func (h *P3MHandler) GetProjectBrief(w http.ResponseWriter, r *http.Request) {
	if _, ok := RequireAuth(w, r); !ok {
		return
	}
	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}

	var exists int
	if err := h.db.QueryRowContext(r.Context(), `SELECT 1 FROM p3m_projects WHERE id = ?`, id).Scan(&exists); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "p3m_project")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	linked := map[string]p3mBriefSectionResponse{}
	rows, err := h.db.QueryContext(r.Context(), `SELECT s.section_key, s.page_id, p.title, p.workspace_id
		FROM p3m_brief_sections s
		LEFT JOIN pages p ON p.id = s.page_id
		WHERE s.project_id = ?`, id)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var pageID *int
		var pageTitle *string
		var pageWorkspaceID *int
		if err := rows.Scan(&key, &pageID, &pageTitle, &pageWorkspaceID); err != nil {
			respondInternalError(w, r, err)
			return
		}
		linked[key] = p3mBriefSectionResponse{
			SectionKey:      key,
			PageID:          pageID,
			PageTitle:       pageTitle,
			PageWorkspaceID: pageWorkspaceID,
		}
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	sections := make([]p3mBriefSectionResponse, 0, len(models.P3MBriefSectionDefs))
	for _, def := range models.P3MBriefSectionDefs {
		resp := p3mBriefSectionResp(def, nil, nil, nil)
		if row, ok := linked[def.Key]; ok {
			resp.PageID = row.PageID
			resp.PageTitle = row.PageTitle
			resp.PageWorkspaceID = row.PageWorkspaceID
		}
		sections = append(sections, resp)
	}

	respondJSONOK(w, p3mBriefResponse{
		ProjectID: id,
		Sections:  sections,
		Template: p3mBriefTemplateResponse{
			TitleFormat:  p3mBriefTitleFormat,
			BodyTemplate: p3mBriefBodyTemplate,
			Guidance:     p3mBriefGuidance,
		},
	})
}

// SetProjectBriefSection handles PUT /api/p3m/projects/{id}/brief/{section_key}.
// Links (page_id) or unlinks (page_id null) the workspace page carrying one
// section's narrative; the row is upserted on (project, section).
func (h *P3MHandler) SetProjectBriefSection(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	id, ok := requireIDParam(w, r, "id")
	if !ok {
		return
	}
	key := r.PathValue("section_key")

	var in struct {
		PageID *int `json:"page_id"`
	}
	if err := newJSONDecoder(w, r).Decode(&in); err != nil {
		respondBadRequest(w, r, "Invalid request body")
		return
	}

	var exists int
	if err := h.db.QueryRowContext(ctx, `SELECT 1 FROM p3m_projects WHERE id = ?`, id).Scan(&exists); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "p3m_project")
			return
		}
		respondInternalError(w, r, err)
		return
	}

	if !models.P3MValidBriefSectionKey(key) {
		respondValidationError(w, r, "section_key must be one of: scope_in, scope_out, req_functional, req_nonfunctional, req_security, req_data, req_integration, dep_internal, dep_external, dep_technical, dep_delivery, constraints, assumptions, risks, acceptance_criteria")
		return
	}

	if in.PageID != nil {
		var pageExists int
		if err := h.db.QueryRowContext(ctx, `SELECT 1 FROM pages WHERE id = ?`, *in.PageID).Scan(&pageExists); err != nil {
			if isNotFound(err) {
				respondNotFound(w, r, "page")
				return
			}
			respondInternalError(w, r, err)
			return
		}
	}

	now := time.Now().UTC()
	_, err := h.db.ExecContext(ctx, `INSERT INTO p3m_brief_sections (project_id, section_key, page_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (project_id, section_key) DO UPDATE SET page_id = excluded.page_id, updated_at = excluded.updated_at`,
		id, key, nullInt(in.PageID), now, now)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	var rowID int
	var pageID *int
	var pageTitle *string
	var pageWorkspaceID *int
	if err := h.db.QueryRowContext(ctx, `SELECT s.id, s.page_id, p.title, p.workspace_id
		FROM p3m_brief_sections s
		LEFT JOIN pages p ON p.id = s.page_id
		WHERE s.project_id = ? AND s.section_key = ?`, id, key).
		Scan(&rowID, &pageID, &pageTitle, &pageWorkspaceID); err != nil {
		respondInternalError(w, r, err)
		return
	}
	logAudit(h.db, r, user, "p3m_brief_section_updated", "p3m_brief_section", &rowID, key)

	def, _ := p3mBriefSectionDefByKey(key) // validated above
	respondJSONOK(w, p3mBriefSectionResp(def, pageID, pageTitle, pageWorkspaceID))
}

# Plan: delivery-brief-mapping

## Context

The delivery team has a governance question tree for **any** delivery project — Scope (In / Out of Scope), Requirements (Functional / Non-functional / Security / Data / Integration), Dependencies (Internal / External / Technical / Delivery), Constraints, Assumptions, Risks, Acceptance Criteria — and needs to know where in Windshift each question is defined or asked. Chosen deliverable: a single reference document in the repo, `docs/delivery-brief-mapping.md`. **No code changes.** The doc maps every node of the tree to the concrete Windshift feature that holds it (first-class, configuration-based, or gap), gives the setup steps for the configuration-only parts, and includes a "where does this statement go" decision table.

## Approach

One step: create `docs/delivery-brief-mapping.md` with exactly the sections below. Every route, field, enum, label, and file path cited in the sections was verified against the codebase during planning; the doc must use them verbatim and must not invent additional routes/fields/labels. If a cited fact no longer matches the code at implementation time, the code is authoritative — correct the doc line to match.

### Section 1 — "Where each question lives" (table)

Columns: `Question | Where it is defined in Windshift | How the system asks/enforces it | Status`. Rows (exact content):

1. **Assumptions** — P3M RAID register, `item_type = assumption`, logged at any tier (portfolio / programme / project). Fields: `title`, `description`, `owner_id`, `status` (open | mitigating | closed | escalated), `due_date`. API: `GET/POST /api/p3m/raid-items`; MCP tools `create_p3m_raid` / `list_p3m_raid` / `update_p3m_raid`. UI: P3M module → "Risk & Stakeholders" tab (`frontend/src/lib/features/p3m/P3MRiskStakeholders.svelte`). **Status: first-class.**
2. **Risks** — RAID `item_type = risk` with `impact_score` (1–5) × `probability_score` (1–5) → computed `risk_score` (1–25), priority bucket (high | medium | low), and `requires_escalation` at project level for score ≥ 15. Subtypes `change_risk | adoption_risk`; escalation endpoint `POST /api/p3m/raid-items/{id}/escalate`; tier rollups `GET /api/p3m/portfolios/{id}/raid-rollup` and `/api/p3m/programmes/{id}/raid-rollup`. **Status: first-class.**
3. **Dependencies** — RAID `item_type = dependency` (any tier). Caveat the doc must state: the Internal / External / Technical / Delivery category has **no dedicated field** — `item_subtype` is restricted to `change_risk | adoption_risk` (validated by `p3mValidRaidItemSubtype` in `internal/handlers/p3m_risk_stakeholder_resource.go`); encode the category in the dependency's title/description. **Status: first-class; category is a gap.**
4. **Out of Scope** — no dedicated field. Documented convention: a RAID `item_type = decision` entry (decision subtypes: governance | funding | procurement | plan | closure) stating "X is deliberately out of scope", or a workspace knowledge page. **Status: gap (use RAID decision as the home).**
5. **Requirements (Functional / Non-functional / Security / Data / Integration)** — work items, via the Requirements Coverage feature. Setup (exact steps, all verified endpoints):
   - (a) Create a "Requirement" item type — `POST /item-types` (v2 API; body per `models.ItemType`: name, display_name, icon, color, hierarchy_level, sort_order, configuration_set_ids) or the workspace item-type settings UI.
   - (b) Create a global custom field "Requirement Category" — `POST /custom-fields` (body per `models.CustomFieldDefinition`: name, field_type select, options = JSON string of the five values functional, non-functional, security, data, integration). Values land in `items.custom_field_values` and are CQL-filterable.
   - (c) Mark the type as a requirement type — `POST /workspaces/{workspace_id}/test-coverage/config` with `requirement_item_type_ids = [<requirement type id>]` (collection-level equivalent: `/collections/{collection_id}/test-coverage/config`).
   - Then `GET /workspaces/{workspace_id}/test-coverage/requirements` and `/test-coverage/summary` report each requirement's total / covered / not covered (UI: Test Reports → Requirements Coverage, `frontend/src/lib/features/testing/TestCoverageReport.svelte`).
   - Alternative the doc must mention: five separate item types (one per category) instead of the custom field; the coverage config then lists all five type IDs.
   - **Status: first-class via configuration.**
6. **Scope / In Scope** — no dedicated field. Carriers: P3M project `description` (`GET/PUT /api/p3m/projects/{id}`), the Plan bound to the project (MCP `create_plan` / `set_plan_workspaces` / `list_plan_items`; a plan links workspaces + the P3M project entity + CQL filters, so the plan's item set **is** the work being done), and the work items themselves. **Status: gap (free text + plan).**
7. **Constraints** — no dedicated field. Indirect carriers: budget authorization thresholds and approvals (`/api/p3m/authorization-thresholds`, `/api/p3m/budget-approvals`), stage-gate artifact checklists, and free text on the project description or a page. **Status: gap.**
8. **Acceptance Criteria** — three existing mechanisms:
   - (a) Stage-gate artifact checklists: gate templates carry `required_artifacts`; the built-in "Delivery acceptance & financial close-out" gate (implement_deliver → close) requires artifacts "Delivery acceptance" and "Financial close-out". A gate **cannot pass** while a required artifact is incomplete (enforced by `decide_p3m_stage_gate` / `POST /api/p3m/stage-gates/{id}/decision`).
   - (b) Closure-record acceptance sign-off: `GET/PUT /api/p3m/projects/{id}/closure-record` with `acceptance_signoff_by` / `acceptance_signoff_at` (stamped automatically when the record is approved) plus `outstanding_items`, `lessons_learned`, `handover_to`, `closure_report_page_id`.
   - (c) Test coverage against the requirement items = the proof that it was delivered.
   - Optional: an "Acceptance Criteria" text custom field (`POST /custom-fields`) on the Requirement item type gives per-requirement acceptance text — configuration only.
   - **Status: first-class at gate level.**
9. **Questions the system asks at intake** — P3M Front Door (`/api/p3m/front-door`): intake fields include `problem_opportunity`, `strategic_alignment`, `intended_outcomes`, `resource_requirements`, `risk_notes`, `change_impact_notes`, `complexity` (low | med | high). Per-complexity required-field screens (`P3MFrontDoorScreen`, admin-configurable) block a decision until the listed fields are complete; `decide_p3m_intake` requires a mandatory `rationale`; on `proceed`, `conditions` are copied to the first stage gate.
10. **Questions the system asks at stage transitions** — stage-gate reviews (`P3MStageGateReview`: from_stage, to_stage, passed, reviewer_id, comments, artifacts) — the governance point where "must the delivered solution do it / can we prove it" is enforced.

### Section 2 — "Where does a statement go?" (decision table)

Map each review question to its Windshift home:
- "Are we doing it?" → Scope → project description / bound Plan / work items.
- "Are we deliberately not doing it?" → Out of Scope → RAID `decision` entry.
- "Are we relying on it being true?" → Assumption → RAID `item_type = assumption`.
- "Is it a restriction we cannot change?" → Constraint → free text (description/page) + budget thresholds / gates; no dedicated field.
- "Must the delivered solution do it?" → Requirement → item of the Requirement item type (with Category custom field).
- "Can we prove it has been delivered?" → Acceptance → stage-gate artifact / closure sign-off / test coverage.

### Section 3 — "The four neighbours" (distinctions)

One paragraph each, tied to the Windshift type:
- **Assumption** (RAID `assumption`): believed true for planning/design, not yet established or controlled.
- **Dependency** (RAID `dependency`): something external the delivery relies on — must exist, happen, or be delivered.
- **Constraint**: a condition we must work within (no dedicated register; budget thresholds, gate artifacts, fixed dates).
- **Risk** (RAID `risk`): what could happen if an assumption proves false or a dependency fails; the only one of the four that is scored (impact × probability) and auto-escalated.

### Section 4 — "Known gaps" (short table)

Scope in/out fields, constraint field, dependency category enum, per-requirement acceptance text field: no dedicated field exists; closest home = the section-1 entry for each. One line: making any of these first-class is a schema + API + UI change, tracked separately.

## Critical files & anchors

- `internal/models/p3m.go` — `P3MProject` (:104, confirms no scope/constraint fields), `P3MStageGateReview`/`P3MGateArtifact` (:199), `P3MRaidItem` (:272), `P3MIntake` (:633) — the record shapes the doc cites.
- `internal/handlers/p3m_risk_stakeholder_resource.go:56-58` — `p3mValidRaidItemSubtype` (subtype restriction the doc must flag).
- `internal/restapi/v2/contract-metadata.json` (`paths`) — `/item-types`, `/custom-fields`, `/workspaces/{workspace_id}/test-coverage/{config,requirements,summary}` — verify every v2 route the doc cites.
- `frontend/src/lib/locales/en/misc.js:1690` — `riskTab: 'Risk & Stakeholders'` (exact UI label).
- `frontend/src/lib/features/testing/TestCoverageReport.svelte` — Requirements Coverage UI (section-1 row 5).

## Verification

Docs-only change; no build/tests needed.
1. `docs/delivery-brief-mapping.md` exists, is well-formed markdown (tables parse — no broken pipes), and contains all four sections in order.
2. Fact spot-check: for each route/field/enum the doc cites, confirm it against the source (e.g. `grep -o '"/workspaces/{workspace_id}/test-coverage[^"]*"' internal/restapi/v2/contract-metadata.json`, `grep p3mValidRaidItemSubtype internal/handlers/p3m_risk_stakeholder_resource.go`, `grep acceptance_signoff_by internal/models/p3m.go`). Any mismatch → fix the doc to match code.
3. Read-through: every node of the user's tree (Scope in/out; 5 requirement categories; 4 dependency categories; Constraints; Assumptions; Risks; Acceptance Criteria) appears in Section 1 exactly once with a Status.

## Assumptions & contingencies

- Requirement category modeling defaults to **one** "Requirement" item type + "Requirement Category" custom field (simplest coverage config: one type ID); the five-item-types alternative is presented in the doc, not both set up.
- P3M APIs live under `/api/p3m/...` (not the v2 contract); v2 routes cited are only `/item-types`, `/custom-fields`, and test-coverage. If the implementer finds a cited `/api/p3m` route renamed, grep `internal/e2e` for the current path and use it.

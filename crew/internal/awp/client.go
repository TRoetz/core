// Package awp connects Crew to an AgenticWorkPlatform (AWP) instance. AWP is
// a governed agent platform — projects, work items, orchestration runs,
// approvals — exposing its catalog over MCP at /mcp. Crew syncs its projects
// to AWP projects and relays work items and run status between Windshift and
// AWP, so both backlogs and the AWP orchestrator stay in sync.
//
// AWP has no push channel (no webhooks or events), so the relay polls: crew
// pushes Windshift items as governed work items (correlated via
// sourceSystemId) and pulls their state back into Windshift comments.
package awp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"windshift/crew/internal/mcpclient"
)

// headerTransport adds AWP's identity headers to every request. Unlike
// Windshift, AWP identifies the caller by the X-Actor-Id and X-Tenant-Id
// headers rather than a bearer token.
type headerTransport struct {
	actor, tenant string
	base          http.RoundTripper
}

func (t *headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Actor-Id", t.actor)
	r.Header.Set("X-Tenant-Id", t.tenant)
	return t.base.RoundTrip(r)
}

// Dial connects to an AWP MCP endpoint over streamable HTTP.
func Dial(ctx context.Context, endpoint, actorID, tenantID string) (*mcpclient.Client, error) {
	if actorID == "" || tenantID == "" {
		return nil, errors.New("awp actor and tenant must not be empty")
	}
	httpClient := &http.Client{
		Timeout:   2 * time.Minute,
		Transport: &headerTransport{actor: actorID, tenant: tenantID, base: http.DefaultTransport},
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}
	return mcpclient.Connect(ctx, transport)
}

// Project is an AWP project (list_projects / create_project).
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ListProjects returns the AWP projects visible to the caller.
func ListProjects(ctx context.Context, c *mcpclient.Client, tenant string) ([]Project, error) {
	args := map[string]any{}
	if tenant != "" {
		args["tenantId"] = tenant
	}
	var out []Project
	if err := c.Call(ctx, "list_projects", args, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateProject creates an AWP project. AWP requires a stored agent
// configuration and plan template at creation time; Crew sends a minimal
// planner→developer default (adjust later in the AWP UI or update_project).
func CreateProject(ctx context.Context, c *mcpclient.Client, tenant, name, description string) (Project, error) {
	args := map[string]any{
		"tenantId":    tenant,
		"name":        name,
		"description": description,
		"agents": []any{
			map[string]any{"profileName": "planner", "version": "1.0", "systemPrompt": "You are the planner."},
			map[string]any{"profileName": "developer", "version": "1.0", "systemPrompt": nil},
		},
		"plan": map[string]any{
			"packages": []any{
				map[string]any{"id": "planner", "objective": "Plan the work.", "agentProfile": "planner"},
				map[string]any{"id": "developer", "objective": "Implement the plan.", "agentProfile": "developer", "dependsOn": []string{"planner"}},
			},
			"maxParallelism": 1,
		},
		"acceptanceCriteria": []string{"Work delivered and accepted."},
	}
	var out Project
	if err := c.Call(ctx, "create_project", map[string]any{"args": args}, &out); err != nil {
		return Project{}, err
	}
	if out.ID == "" {
		return Project{}, errors.New("awp create_project returned no id")
	}
	return out, nil
}

// WorkItem is a governed AWP work item.
type WorkItem struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	State         string `json:"state"`
	Version       int64  `json:"version"`
	CorrelationID string `json:"correlationId"`
}

// CreateWorkItemArgs are the fields Crew sets when pushing a Windshift item.
// SourceSystemID carries the Windshift correlation, e.g.
// "windshift:7/WS-12" — AWP's designated hook for external systems.
type CreateWorkItemArgs struct {
	Tenant             string
	Title              string
	Objective          string
	ExpectedOutcome    string
	AcceptanceCriteria []string
	ProjectID          string
	SourceSystemID     string
}

// CreateWorkItem creates a governed work item in AWP.
func CreateWorkItem(ctx context.Context, c *mcpclient.Client, a CreateWorkItemArgs) (WorkItem, error) {
	args := map[string]any{
		"tenantId":       a.Tenant,
		"title":          a.Title,
		"objective":      a.Objective,
		"sourceSystemId": a.SourceSystemID,
	}
	if a.ExpectedOutcome != "" {
		args["expectedOutcome"] = a.ExpectedOutcome
	}
	if len(a.AcceptanceCriteria) > 0 {
		args["acceptanceCriteria"] = a.AcceptanceCriteria
	}
	if a.ProjectID != "" {
		args["projectId"] = a.ProjectID
	}
	var out WorkItem
	if err := c.Call(ctx, "create_work_item", map[string]any{"args": args}, &out); err != nil {
		return WorkItem{}, err
	}
	if out.ID == "" {
		return WorkItem{}, errors.New("awp create_work_item returned no id")
	}
	return out, nil
}

// GetWorkItem returns one work item.
func GetWorkItem(ctx context.Context, c *mcpclient.Client, workItemID string) (WorkItem, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "get_work_item", map[string]any{"workItemId": workItemID}, &raw); err != nil {
		return WorkItem{}, err
	}
	if err := checkToolEnvelope(raw); err != nil {
		return WorkItem{}, err
	}
	var out WorkItem
	if err := json.Unmarshal(raw, &out); err != nil {
		return WorkItem{}, fmt.Errorf("decode get_work_item result: %w", err)
	}
	return out, nil
}

// SubmitWorkItem submits a work item for assessment (WorkRequester). The
// version must match the item's current rowVersion (optimistic concurrency).
func SubmitWorkItem(ctx context.Context, c *mcpclient.Client, workItemID string, version int64) (WorkItem, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "submit_work_item", map[string]any{"workItemId": workItemID, "version": version}, &raw); err != nil {
		return WorkItem{}, err
	}
	if err := checkToolEnvelope(raw); err != nil {
		return WorkItem{}, err
	}
	var out WorkItem
	if err := json.Unmarshal(raw, &out); err != nil {
		return WorkItem{}, fmt.Errorf("decode submit_work_item result: %w", err)
	}
	return out, nil
}

// toolEnvelope is AWP's problem-details wrapper returned by MCP tools when
// the underlying endpoint call failed (McpResults.ExecuteAsync serializes
// {status, body} instead of raising a tool error).
type toolEnvelope struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// checkToolEnvelope surfaces a {status, body} problem envelope as an error;
// MCP transports it as ordinary result text, so without this check a failed
// endpoint call decodes into zero values and looks like success.
func checkToolEnvelope(raw []byte) error {
	var env toolEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil
	}
	if env.Status != 0 {
		return fmt.Errorf("awp endpoint failed (%d): %s", env.Status, env.Body)
	}
	return nil
}

// RunStatus is a work item's orchestration run state (get_run_status).
type RunStatus struct {
	State      string `json:"state"`
	Outcome    string `json:"outcome,omitempty"`
	WaitingFor string `json:"waitingFor,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// GetRunStatus returns the orchestration run state of a work item.
func GetRunStatus(ctx context.Context, c *mcpclient.Client, workItemID string) (RunStatus, error) {
	var out RunStatus
	if err := c.Call(ctx, "get_run_status", map[string]any{"workItemId": workItemID}, &out); err != nil {
		return RunStatus{}, err
	}
	return out, nil
}

// OrchestrateWorkItem runs a work item's stored plan through AWP's
// orchestrator synchronously. The call blocks until the run finishes or
// waits for an approval gate.
func OrchestrateWorkItem(ctx context.Context, c *mcpclient.Client, workItemID string, packages []any) (WorkItem, RunStatus, error) {
	args := map[string]any{"workItemId": workItemID}
	if len(packages) > 0 {
		// The tool's run-request parameter is named `args` (mirrors the
		// OrchestrationRunRequest body); top-level keys would be ignored.
		args["args"] = map[string]any{"packages": packages}
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "orchestrate_work_item", args, &raw); err != nil {
		return WorkItem{}, RunStatus{}, err
	}
	if err := checkToolEnvelope(raw); err != nil {
		return WorkItem{}, RunStatus{}, err
	}
	var out struct {
		WorkItem WorkItem  `json:"workItem"`
		Run      RunStatus `json:"run"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return WorkItem{}, RunStatus{}, fmt.Errorf("decode orchestrate_work_item result: %w", err)
	}
	return out.WorkItem, out.Run, nil
}

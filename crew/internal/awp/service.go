package awp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"windshift/crew/internal/config"
	"windshift/crew/internal/mcpclient"
	"windshift/crew/internal/wag"
)

// WindshiftItem is a Windshift work item Crew can push to AWP.
type WindshiftItem struct {
	ID          int    `json:"id"`
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status,omitempty"`
}

// CrewProject is one project the crew works on.
type CrewProject struct {
	Key       string
	Workspace string // workspace key or numeric ID as configured
	Repo      string
	// WorkspaceID is the numeric Windshift workspace ID when known.
	WorkspaceID int
	Description string
}

// Service connects Crew to AWP: project sync plus the work item relay.
type Service struct {
	Cfg   config.Config
	Store *Store

	// CrewProjects lists the crew's projects (crew.yaml plus Console
	// assignments). Nil uses the crew.yaml projects only.
	CrewProjects func(ctx context.Context) ([]CrewProject, error)
	// Wag mints the console's Windshift access token when the Workload
	// Authorization Grant is enabled (WAG-CONTRACT.md §5); nil uses the
	// shared env token as before.
	Wag *wag.Provider
}

// New builds a Service for cfg with the given mapping store.
func New(cfg config.Config, store *Store) *Service {
	return &Service{Cfg: cfg, Store: store}
}

// Enabled reports whether the AWP integration is configured.
func (s *Service) Enabled() bool { return s.Cfg.Awp.Enabled }

// Linked reports whether a Windshift item already has an AWP work item link.
func (s *Service) Linked(workspaceID int, itemKey string) bool {
	_, ok := s.Store.WorkItemLinkFor(workspaceID, itemKey)
	return ok
}

func (s *Service) requireEnabled() error {
	if !s.Cfg.Awp.Enabled {
		return errors.New("awp integration is not enabled (set awp.enabled: true in crew.yaml)")
	}
	return nil
}

// dialAWP connects to the configured AWP instance.
func (s *Service) dialAWP(ctx context.Context) (*mcpclient.Client, error) {
	a := s.Cfg.Awp
	return Dial(ctx, a.MCPURL(), a.Actor(), a.Tenant())
}

// dialAWPOrchestrator dials AWP as the configured orchestrator actor, a
// distinct identity from the console actor so AWP's self-orchestration rule
// does not reject the run.
func (s *Service) dialAWPOrchestrator(ctx context.Context) (*mcpclient.Client, error) {
	a := s.Cfg.Awp
	return Dial(ctx, a.MCPURL(), a.OrchestratorActor(), a.Tenant())
}

// windshiftConn dials Windshift for reading items and posting relay
// comments: with the Workload Authorization Grant on, the console's own WAG
// access token (fail closed); otherwise the shared console env token.
func (s *Service) windshiftConn(ctx context.Context) (*mcpclient.Client, error) {
	if s.Wag != nil {
		token, err := s.Wag.Token(ctx, "")
		if err != nil {
			return nil, err
		}
		return mcpclient.Dial(ctx, s.Cfg.Windshift.MCPURL(), token)
	}
	token := os.Getenv(s.Cfg.Windshift.TokenEnv)
	if token == "" {
		return nil, fmt.Errorf("%s is not set", s.Cfg.Windshift.TokenEnv)
	}
	return mcpclient.Dial(ctx, s.Cfg.Windshift.MCPURL(), token)
}

// StatusInfo is what `crew awp status` and the Console report.
type StatusInfo struct {
	Enabled         bool   `json:"enabled"`
	URL             string `json:"url"`
	Actor           string `json:"actor"`
	Tenant          string `json:"tenant"`
	ServerName      string `json:"server_name,omitempty"`
	ToolCount       int    `json:"tool_count,omitempty"`
	ProjectsMapped  int    `json:"projects_mapped"`
	WorkItemsMapped int    `json:"work_items_mapped"`
}

// Status reports AWP connectivity and the mapped entity counts. When the
// integration is disabled it reports the configuration only.
func (s *Service) Status(ctx context.Context) (StatusInfo, error) {
	info := StatusInfo{Enabled: s.Cfg.Awp.Enabled, URL: s.Cfg.Awp.URL, Actor: s.Cfg.Awp.Actor(), Tenant: s.Cfg.Awp.Tenant()}
	info.ProjectsMapped, info.WorkItemsMapped = s.Store.Counts()
	if !s.Cfg.Awp.Enabled {
		return info, nil
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return info, err
	}
	defer func() { _ = c.Close() }()
	info.ServerName = c.ServerName()
	tools, err := c.ListTools(ctx)
	if err != nil {
		return info, err
	}
	info.ToolCount = len(tools)
	return info, nil
}

// Projects lists the AWP projects visible to the caller.
func (s *Service) Projects(ctx context.Context) ([]Project, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	return ListProjects(ctx, c, s.Cfg.Awp.Tenant())
}

// SyncResult is one crew project's sync outcome. Status is created, matched
// or error.
type SyncResult struct {
	Key          string `json:"key"`
	AWPProjectID string `json:"awp_project_id,omitempty"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
}

// SyncProjects ensures every crew project exists in AWP (matched by name)
// and records the mapping in the store.
func (s *Service) SyncProjects(ctx context.Context) ([]SyncResult, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	projects, err := s.crewProjects(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	tenant := s.Cfg.Awp.Tenant()
	remote, err := ListProjects(ctx, c, tenant)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Project, len(remote))
	for _, p := range remote {
		byName[p.Name] = p
	}
	out := make([]SyncResult, 0, len(projects))
	for _, p := range projects {
		out = append(out, s.syncProject(ctx, c, tenant, p, byName))
	}
	return out, nil
}

// SyncAgents ensures AWP's agent catalog matches the crew role catalog. It also
// runs best-effort at serve start when the integration is enabled, so roles
// configured in crew are live in AWP after a restart.
func (s *Service) SyncAgents(ctx context.Context) ([]SyncResult, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	return SyncAgents(ctx, c)
}

// Agents reports the crew role catalog merged with AWP's agent catalog state.
func (s *Service) Agents(ctx context.Context) ([]AgentSyncState, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	return Agents(ctx, c)
}

func (s *Service) syncProject(ctx context.Context, c *mcpclient.Client, tenant string, p CrewProject, byName map[string]Project) SyncResult {
	if link, ok := s.Store.ProjectLinkFor(p.Key); ok {
		return SyncResult{Key: p.Key, AWPProjectID: link.AWPProjectID, Status: "matched"}
	}
	if existing, ok := byName[p.Key]; ok {
		err := s.Store.PutProjectLink(p.Key, ProjectLink{AWPProjectID: existing.ID, AWPProjectName: existing.Name, SyncedAt: time.Now().UTC()})
		if err != nil {
			return SyncResult{Key: p.Key, Status: "error", Error: err.Error()}
		}
		return SyncResult{Key: p.Key, AWPProjectID: existing.ID, Status: "matched"}
	}
	created, err := CreateProject(ctx, c, tenant, p.Key, p.Description)
	if err != nil {
		return SyncResult{Key: p.Key, Status: "error", Error: err.Error()}
	}
	if err := s.Store.PutProjectLink(p.Key, ProjectLink{AWPProjectID: created.ID, AWPProjectName: created.Name, SyncedAt: time.Now().UTC()}); err != nil {
		return SyncResult{Key: p.Key, AWPProjectID: created.ID, Status: "created", Error: err.Error()}
	}
	return SyncResult{Key: p.Key, AWPProjectID: created.ID, Status: "created"}
}

func (s *Service) crewProjects(ctx context.Context) ([]CrewProject, error) {
	if s.CrewProjects != nil {
		return s.CrewProjects(ctx)
	}
	out := make([]CrewProject, 0, len(s.Cfg.Projects))
	for _, p := range s.Cfg.Projects {
		cp := CrewProject{Key: p.Key, Workspace: p.Workspace, Repo: p.Repo,
			Description: fmt.Sprintf("Windshift workspace %s, repository %s. Synced from Windshift Crew.", p.Workspace, p.Repo)}
		if id, err := strconv.Atoi(p.Workspace); err == nil {
			cp.WorkspaceID = id
		}
		out = append(out, cp)
	}
	return out, nil
}

// PushResult is one pushed item's outcome. Status is pushed, skipped (already
// mapped) or error.
type PushResult struct {
	ItemKey       string `json:"item_key"`
	Title         string `json:"title"`
	AWPWorkItemID string `json:"awp_work_item_id,omitempty"`
	Status        string `json:"status"`
	Error         string `json:"error,omitempty"`
}

// PushItems pushes Windshift items of a workspace to AWP as governed work
// items, correlated via sourceSystemId ("windshift:<workspace>/<key>"). When
// itemKeys is non-empty, only those items are pushed. Already-mapped items
// are never pushed twice.
func (s *Service) PushItems(ctx context.Context, workspaceID int, itemKeys []string) ([]PushResult, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if workspaceID <= 0 {
		return nil, errors.New("workspace must be a positive id")
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	ws, err := s.windshiftConn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ws.Close() }()
	items, err := s.windshiftItems(ctx, ws, workspaceID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(itemKeys))
	for _, k := range itemKeys {
		wanted[k] = true
	}
	projectID := s.projectIDForWorkspace(ctx, workspaceID)
	tenant := s.Cfg.Awp.Tenant()
	out := make([]PushResult, 0, len(items))
	for _, it := range items {
		if it.Key == "" || (len(wanted) > 0 && !wanted[it.Key]) {
			continue
		}
		out = append(out, s.pushItem(ctx, c, tenant, workspaceID, projectID, it))
	}
	return out, nil
}

func (s *Service) pushItem(ctx context.Context, c *mcpclient.Client, tenant string, workspaceID int, projectID string, it WindshiftItem) PushResult {
	res := PushResult{ItemKey: it.Key, Title: it.Title}
	if _, ok := s.Store.WorkItemLinkFor(workspaceID, it.Key); ok {
		res.Status = "skipped"
		return res
	}
	source := fmt.Sprintf("windshift:%d/%s", workspaceID, it.Key)
	objective := fmt.Sprintf("%s\n\nWindshift item: %s", it.Title, s.itemURL(workspaceID, it))
	created, err := CreateWorkItem(ctx, c, CreateWorkItemArgs{
		Tenant:             tenant,
		Title:              it.Title,
		Objective:          objective,
		ExpectedOutcome:    expectedOutcome(it),
		AcceptanceCriteria: []string{expectedOutcome(it)},
		ProjectID:          projectID,
		SourceSystemID:     source,
	})
	if err != nil {
		res.Status, res.Error = "error", err.Error()
		return res
	}
	res.AWPWorkItemID, res.Status = created.ID, "pushed"
	if err := s.Store.PutWorkItemLink(workspaceID, it.Key, WorkItemLink{
		AWPWorkItemID: created.ID, WorkspaceID: workspaceID, ItemKey: it.Key, PushedAt: time.Now().UTC(),
	}); err != nil {
		res.Error = err.Error()
	}
	return res
}

// expectedOutcome is the governance-facing expected result of a pushed item:
// the Windshift item's description when it carries one, otherwise its title.
func expectedOutcome(it WindshiftItem) string {
	if strings.TrimSpace(it.Description) != "" {
		return it.Description
	}
	return it.Title
}

func (s *Service) windshiftItems(ctx context.Context, c *mcpclient.Client, workspaceID int) ([]WindshiftItem, error) {
	var out struct {
		Error string          `json:"error"`
		Items []WindshiftItem `json:"items"`
	}
	if err := c.Call(ctx, "list_items", map[string]any{"workspace_id": workspaceID, "limit": 200}, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, errors.New(out.Error)
	}
	return out.Items, nil
}

func (s *Service) itemURL(workspaceID int, it WindshiftItem) string {
	return fmt.Sprintf("%s/workspaces/%d/items/%d", strings.TrimRight(s.Cfg.Windshift.URL, "/"), workspaceID, it.ID)
}

// projectIDForWorkspace returns the synced AWP project id for a workspace,
// or "" when the workspace is not a synced crew project.
func (s *Service) projectIDForWorkspace(ctx context.Context, workspaceID int) string {
	projects, err := s.crewProjects(ctx)
	if err != nil {
		return ""
	}
	for _, p := range projects {
		if p.WorkspaceID != workspaceID && p.Workspace != strconv.Itoa(workspaceID) {
			continue
		}
		if link, ok := s.Store.ProjectLinkFor(p.Key); ok {
			return link.AWPProjectID
		}
	}
	return ""
}

// PullResult is one mapped item's AWP state after a pull.
type PullResult struct {
	ItemKey       string `json:"item_key"`
	AWPWorkItemID string `json:"awp_work_item_id"`
	WorkState     string `json:"work_state,omitempty"`
	RunState      string `json:"run_state,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	WaitingFor    string `json:"waiting_for,omitempty"`
	Commented     bool   `json:"commented"`
	Error         string `json:"error,omitempty"`
}

// PullUpdates reads the AWP state of every work item pushed for a workspace.
// When postComment is set and the combined state changed since the last
// pull, a status comment is posted to the Windshift item — this is how AWP
// progress reaches the Windshift backlog, since AWP has no push channel.
func (s *Service) PullUpdates(ctx context.Context, workspaceID int, postComment bool) ([]PullResult, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	links := s.Store.WorkItemLinks(workspaceID)
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	var ws *mcpclient.Client
	if postComment {
		ws, err = s.windshiftConn(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { _ = ws.Close() }()
	}
	out := make([]PullResult, 0, len(links))
	for _, l := range links {
		out = append(out, s.pullOne(ctx, c, ws, workspaceID, l))
	}
	return out, nil
}

func (s *Service) pullOne(ctx context.Context, awpConn, ws *mcpclient.Client, workspaceID int, l WorkItemLink) PullResult {
	res := PullResult{ItemKey: l.ItemKey, AWPWorkItemID: l.AWPWorkItemID}
	wi, err := GetWorkItem(ctx, awpConn, l.AWPWorkItemID)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.WorkState = wi.State
	// Run status is best effort: an item may never have been orchestrated.
	if rs, err := GetRunStatus(ctx, awpConn, l.AWPWorkItemID); err == nil {
		res.RunState, res.Outcome, res.WaitingFor = rs.State, rs.Outcome, rs.WaitingFor
	}
	combined := fmt.Sprintf("work=%s run=%s", res.WorkState, res.RunState)
	if ws == nil || combined == l.LastStatus {
		return res
	}
	msg := draftRelayUpdate(ctx, l.ItemKey, res)
	if err := s.postComment(ctx, ws, l.ItemKey, msg); err != nil {
		res.Error = err.Error()
		return res
	}
	res.Commented = true
	_ = s.Store.UpdateWorkItemStatus(workspaceID, l.ItemKey, combined)
	return res
}

func (s *Service) postComment(ctx context.Context, c *mcpclient.Client, itemKey, content string) error {
	var out struct {
		Error string `json:"error"`
	}
	if err := c.Call(ctx, "add_comment", map[string]any{"item_key": itemKey, "content": content}, &out); err != nil {
		return err
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	return nil
}

// OrchestrateResult reports one orchestrated item.
type OrchestrateResult struct {
	ItemKey       string `json:"item_key"`
	AWPWorkItemID string `json:"awp_work_item_id"`
	State         string `json:"state,omitempty"`
	RunState      string `json:"run_state,omitempty"`
}

// Orchestrate runs a pushed item's plan through AWP's orchestrator
// synchronously and returns the resulting states. The call blocks until the
// run finishes or waits for an approval gate.
func (s *Service) Orchestrate(ctx context.Context, workspaceID int, itemKey string) (OrchestrateResult, error) {
	if err := s.requireEnabled(); err != nil {
		return OrchestrateResult{}, err
	}
	link, ok := s.Store.WorkItemLinkFor(workspaceID, itemKey)
	if !ok {
		return OrchestrateResult{}, fmt.Errorf("windshift item %s is not pushed to awp; run 'crew awp push' first", itemKey)
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return OrchestrateResult{}, err
	}
	defer func() { _ = c.Close() }()

	// Draft items cannot be orchestrated: submit them as the requester
	// (WorkRequester) first, then hand the run to the orchestrator actor.
	current, err := GetWorkItem(ctx, c, link.AWPWorkItemID)
	if err != nil {
		return OrchestrateResult{}, err
	}
	if strings.EqualFold(current.State, "Draft") {
		if _, err := SubmitWorkItem(ctx, c, link.AWPWorkItemID, current.Version); err != nil {
			return OrchestrateResult{}, err
		}
	}

	orch, err := s.dialAWPOrchestrator(ctx)
	if err != nil {
		return OrchestrateResult{}, err
	}
	defer func() { _ = orch.Close() }()
	packages := []any{map[string]any{
		"id":           "deliver",
		"objective":    fmt.Sprintf("Deliver %s", current.Title),
		"agentProfile": s.Cfg.Awp.OrchestrateAgentProfile(),
	}}
	wi, run, err := OrchestrateWorkItem(ctx, orch, link.AWPWorkItemID, packages)
	if err != nil {
		return OrchestrateResult{}, err
	}
	runState := run.State
	if runState == "" {
		// RunResponse.run carries outcome (the get_run_status tool is the one
		// that reports a separate state field).
		runState = run.Outcome
	}
	return OrchestrateResult{ItemKey: itemKey, AWPWorkItemID: link.AWPWorkItemID, State: wi.State, RunState: runState}, nil
}

// Autopilot reports whether the platform's autopilot grant is enabled: when
// on, AWP auto-resolves eligible approval gates so runs continue unattended.
func (s *Service) Autopilot(ctx context.Context) (bool, error) {
	c, err := s.dialAWP(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close() }()
	var out struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.Call(ctx, "get_autopilot", nil, &out); err != nil {
		return false, err
	}
	return out.Enabled, nil
}

// SetAutopilot turns the platform's autopilot grant on or off and returns the
// new state.
func (s *Service) SetAutopilot(ctx context.Context, enabled bool) (bool, error) {
	c, err := s.dialAWP(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close() }()
	var out struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.Call(ctx, "set_autopilot", map[string]any{"enabled": enabled}, &out); err != nil {
		return false, err
	}
	return out.Enabled, nil
}

// AWPGoal is one project goal as reported by AWP's goal store.
type AWPGoal struct {
	ID              string   `json:"id"`
	ProjectID       string   `json:"projectId"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	SuccessCriteria []string `json:"successCriteria"`
	Status          string   `json:"status"`
	WorkItemIDs     []string `json:"workItemIds"`
	Progress        string   `json:"progress"`
	UpdatedAt       string   `json:"updatedAt"`
}

// GoalResult is one AWP goal after relaying into a Windshift workspace.
type GoalResult struct {
	GoalID    string `json:"goal_id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	ItemKey   string `json:"item_key,omitempty"`
	Created   bool   `json:"created"`
	Commented bool   `json:"commented"`
	Error     string `json:"error,omitempty"`
}

// PullGoals relays AWP project goals into a Windshift workspace. A goal not
// yet relayed here becomes a backlog item in that workspace; afterwards a
// status comment is posted whenever the goal's status or progress changed —
// this is how goal-driver work reaches the Windshift backlog, since those
// work items are created in AWP and never pushed from Windshift.
func (s *Service) PullGoals(ctx context.Context, workspaceID int, postComment bool) ([]GoalResult, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if workspaceID <= 0 {
		return nil, errors.New("workspace must be a positive id")
	}
	projectID := s.projectIDForWorkspace(ctx, workspaceID)
	if projectID == "" {
		return nil, fmt.Errorf("workspace %d is not a synced crew project", workspaceID)
	}
	c, err := s.dialAWP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	var goals []AWPGoal
	if err := c.Call(ctx, "list_project_goals", map[string]any{"projectId": projectID}, &goals); err != nil {
		return nil, err
	}
	ws, err := s.windshiftConn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ws.Close() }()
	out := make([]GoalResult, 0, len(goals))
	for _, g := range goals {
		out = append(out, s.pullGoal(ctx, ws, workspaceID, g, postComment))
	}
	return out, nil
}

func (s *Service) pullGoal(ctx context.Context, ws *mcpclient.Client, workspaceID int, g AWPGoal, postComment bool) GoalResult {
	res := GoalResult{GoalID: g.ID, Title: g.Title, Status: g.Status}
	link, ok := s.Store.GoalLinkFor(workspaceID, g.ID)
	if ok {
		res.ItemKey = link.ItemKey
	} else {
		var created struct {
			ID   int    `json:"id"`
			Key  string `json:"key"`
			Err  string `json:"error"`
		}
		if err := ws.Call(ctx, "create_item", map[string]any{
			"workspace_id": workspaceID,
			"title":        "Goal: " + g.Title,
			"description":  goalDescription(g),
		}, &created); err != nil {
			res.Error = err.Error()
			return res
		}
		if created.Err != "" {
			res.Error = created.Err
			return res
		}
		if created.Key == "" {
			created.Key = strconv.Itoa(created.ID)
		}
		link = GoalLink{GoalID: g.ID, WorkspaceID: workspaceID, ItemKey: created.Key, RelayedAt: time.Now().UTC()}
		res.ItemKey, res.Created = created.Key, true
	}
	if err := s.Store.PutGoalLink(workspaceID, link); err != nil {
		res.Error = err.Error()
		return res
	}

	progress := g.Status
	if strings.TrimSpace(g.Progress) != "" {
		progress += " · " + strings.TrimSpace(g.Progress)
	}
	if !postComment || progress == link.LastProgress {
		return res
	}
	if err := s.postComment(ctx, ws, res.ItemKey, draftGoalUpdate(ctx, g, res.ItemKey)); err != nil {
		res.Error = err.Error()
		return res
	}
	res.Commented = true
	_ = s.Store.UpdateGoalProgress(workspaceID, g.ID, progress)
	return res
}

// goalDescription words a goal as a backlog item: its description, the
// success criteria as a checklist and the AWP work item driving it.
func goalDescription(g AWPGoal) string {
	var b strings.Builder
	if strings.TrimSpace(g.Description) != "" {
		b.WriteString(strings.TrimSpace(g.Description))
		b.WriteString("\n")
	}
	if len(g.SuccessCriteria) > 0 {
		b.WriteString("\n## Success criteria\n")
		for _, c := range g.SuccessCriteria {
			fmt.Fprintf(&b, "\n- [ ] %s", c)
		}
	}
	if len(g.WorkItemIDs) > 0 {
		fmt.Fprintf(&b, "\n\nDriven by AWP work item %s.", g.WorkItemIDs[0])
	}
	return b.String()
}

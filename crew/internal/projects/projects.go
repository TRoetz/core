// Package projects shows, per Crew project, the Windshift workspace the crew
// works in: which crew bot users are members and what they are working on,
// the negotiation rooms in it, and Windshift's own agents (Agent Studio) in
// that workspace. Everything is read via MCP and the token-scoped REST API.
package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"windshift/crew/internal/config"
	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/wag"
	"windshift/crew/roles"
)

// ErrNotFound is returned for a workspace the token cannot see.
var ErrNotFound = errors.New("workspace not found")

// Conn is an MCP connection to Windshift.
type Conn interface {
	Call(ctx context.Context, name string, args, out any) error
	Close() error
}

// Service builds project views.
type Service struct {
	Projects     []config.Project
	Team         []roles.Profile
	WindshiftURL string
	Dial         func(ctx context.Context) (Conn, error)
	Token        func(ctx context.Context) (string, error)
	HTTP         *http.Client
	// Rooms returns the negotiation rooms (may be nil).
	Rooms func() []negotiate.Room
	// Assigned holds workspaces assigned to the crew in the Console (may be nil).
	Assigned *Store
}

// Workspace is a Windshift workspace.
type Workspace struct {
	ID          int    `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	IsPersonal  bool   `json:"is_personal"`
	Active      bool   `json:"active"`
}

// Links are deep links into Windshift for a workspace.
type Links struct {
	Workspace string `json:"workspace"`
	Agents    string `json:"agents"`
	NewAgent  string `json:"new_agent"`
}

// Summary is one project (or, without configured projects, one workspace).
type Summary struct {
	Project    string    `json:"project,omitempty"`
	Repo       string    `json:"repo,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	Configured bool      `json:"configured"`
	Assigned   bool      `json:"assigned"`
	Workspace  Workspace `json:"workspace"`
	Links      Links     `json:"links"`
	Rooms      int       `json:"rooms"`
	Error      string    `json:"error,omitempty"`
}

// Item is a work item in the workspace.
type Item struct {
	ID     int    `json:"id"`
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
	Type   string `json:"type,omitempty"`
	URL    string `json:"url"`
}

// RoleStatus is one crew role in the workspace.
type RoleStatus struct {
	Role           string   `json:"role"`
	Name           string   `json:"name"`
	BotUser        string   `json:"bot_user"`
	Negotiator     bool     `json:"negotiator"`
	Member         bool     `json:"member"`
	UserID         int      `json:"user_id,omitempty"`
	WorkspaceRoles []string `json:"workspace_roles,omitempty"`
	Items          []Item   `json:"items"`
	Error          string   `json:"error,omitempty"`
}

// AgentRun is a run of a Windshift agent in the workspace.
type AgentRun struct {
	ID        int    `json:"id"`
	ItemID    *int   `json:"item_id,omitempty"`
	BindingID *int   `json:"binding_id,omitempty"`
	Status    string `json:"status"`
	JobKind   string `json:"job_kind,omitempty"`
	QueuedAt  string `json:"queued_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	Error     string `json:"error,omitempty"`
	ItemURL   string `json:"item_url,omitempty"`
}

// WindshiftAgents is what Crew can see of Windshift's own agents. Agent
// definitions are only readable in a Windshift browser session (workspace
// admin), so Crew shows their recent runs and links to the agent pages.
type WindshiftAgents struct {
	Runs  []AgentRun `json:"runs"`
	Error string     `json:"error,omitempty"`
}

// Detail is the full view of one workspace.
type Detail struct {
	Summary
	Crew     []RoleStatus     `json:"crew"`
	RoomList []negotiate.Room `json:"room_list"`
	Agents   WindshiftAgents  `json:"windshift_agents"`
}

const itemsPerRole = 10

func (s *Service) links(id int) Links {
	base := strings.TrimRight(s.WindshiftURL, "/") + "/workspaces/" + strconv.Itoa(id)
	return Links{Workspace: base, Agents: base + "/agents", NewAgent: base + "/agents/new"}
}

func (s *Service) itemURL(workspaceID, itemID int) string {
	return fmt.Sprintf("%s/workspaces/%d/items/%d", strings.TrimRight(s.WindshiftURL, "/"), workspaceID, itemID)
}

func (s *Service) workspaces(ctx context.Context, c Conn) ([]Workspace, error) {
	var out struct {
		Error      string      `json:"error"`
		Workspaces []Workspace `json:"workspaces"`
	}
	if err := c.Call(ctx, "list_workspaces", map[string]any{}, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("list_workspaces: %s", out.Error)
	}
	return out.Workspaces, nil
}

func (s *Service) rooms(workspaceID int) []negotiate.Room {
	out := []negotiate.Room{}
	if s.Rooms != nil {
		for _, r := range s.Rooms() {
			if r.WorkspaceID == workspaceID {
				out = append(out, r)
			}
		}
	}
	return out
}

// List returns one summary per crew project: the projects in crew.yaml,
// then the workspaces assigned in the Console. Without either it lists the
// token's active, non-personal workspaces so the crew can still be checked
// per workspace.
func (s *Service) List(ctx context.Context) ([]Summary, error) {
	c, err := s.Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	all, err := s.workspaces(ctx, c)
	if err != nil {
		return nil, err
	}
	var assigned []Assignment
	if s.Assigned != nil {
		assigned = s.Assigned.List()
	}
	out := []Summary{}
	if len(s.Projects) == 0 && len(assigned) == 0 {
		for _, w := range all {
			if w.Active && !w.IsPersonal {
				out = append(out, Summary{Workspace: w, Links: s.links(w.ID), Rooms: len(s.rooms(w.ID))})
			}
		}
		return out, nil
	}
	seen := map[int]bool{}
	for _, p := range s.Projects {
		sum := Summary{Project: p.Key, Repo: p.Repo, Branch: p.Branch, Configured: true}
		if w, ok := match(all, p.Workspace); ok {
			sum.Workspace, sum.Links, sum.Rooms = w, s.links(w.ID), len(s.rooms(w.ID))
			sum.Assigned = s.assigned(w.ID)
			seen[w.ID] = true
		} else {
			sum.Workspace = Workspace{Key: p.Workspace}
			sum.Error = fmt.Sprintf("workspace %q not found or not visible to the crew token", p.Workspace)
		}
		out = append(out, sum)
	}
	for _, a := range assigned {
		if seen[a.WorkspaceID] {
			continue
		}
		sum := Summary{Assigned: true, Workspace: Workspace{ID: a.WorkspaceID, Key: a.Key, Name: a.Name}}
		if w, ok := match(all, strconv.Itoa(a.WorkspaceID)); ok {
			sum.Workspace, sum.Links, sum.Rooms = w, s.links(w.ID), len(s.rooms(w.ID))
		} else {
			sum.Error = fmt.Sprintf("workspace %s is no longer visible to the crew token", a.Key)
		}
		out = append(out, sum)
	}
	return out, nil
}

func match(all []Workspace, ref string) (Workspace, bool) {
	for _, w := range all {
		if strings.EqualFold(w.Key, ref) || strconv.Itoa(w.ID) == ref {
			return w, true
		}
	}
	return Workspace{}, false
}

// Detail returns the crew, rooms and Windshift agent activity of a
// workspace.
func (s *Service) Detail(ctx context.Context, workspaceID int) (Detail, error) {
	c, err := s.Dial(ctx)
	if err != nil {
		return Detail{}, err
	}
	defer func() { _ = c.Close() }()
	all, err := s.workspaces(ctx, c)
	if err != nil {
		return Detail{}, err
	}
	var d Detail
	found := false
	for _, w := range all {
		if w.ID == workspaceID {
			d.Workspace, found = w, true
		}
	}
	if !found {
		return Detail{}, ErrNotFound
	}
	d.Links = s.links(workspaceID)
	d.Assigned = s.assigned(workspaceID)
	for _, p := range s.Projects {
		if _, ok := match([]Workspace{d.Workspace}, p.Workspace); ok {
			d.Project, d.Repo, d.Branch, d.Configured = p.Key, p.Repo, p.Branch, true
			break
		}
	}
	d.RoomList = s.rooms(workspaceID)
	d.Rooms = len(d.RoomList)
	d.Crew = make([]RoleStatus, 0, len(s.Team))
	for i := range s.Team {
		d.Crew = append(d.Crew, s.roleStatus(ctx, c, &s.Team[i], workspaceID))
	}
	d.Agents = s.agentRuns(ctx, workspaceID)
	return d, nil
}

func (s *Service) roleStatus(ctx context.Context, c Conn, p *roles.Profile, workspaceID int) RoleStatus {
	rs := RoleStatus{Role: p.Key, Name: p.Name, BotUser: p.BotUser, Negotiator: p.Negotiator, Items: []Item{}}
	type foundUser struct {
		ID       int      `json:"id"`
		Name     string   `json:"name"`
		Username string   `json:"username"`
		Email    string   `json:"email"`
		Roles    []string `json:"workspace_roles"`
	}
	find := func(query string) ([]foundUser, error) {
		var out struct {
			Error string      `json:"error"`
			Users []foundUser `json:"users"`
		}
		if err := c.Call(ctx, "find_users", map[string]any{"query": query, "workspace_id": workspaceID}, &out); err != nil {
			return nil, err
		}
		if out.Error != "" {
			return nil, errors.New(out.Error)
		}
		return out.Users, nil
	}
	matched := func(list []foundUser) bool {
		for _, u := range list {
			// WAG-issued workloads land as auto-created agent users whose display
			// name carries the workload subject (agent/crew:<role>), not the bot
			// username; match either identity so the members table resolves.
			if strings.EqualFold(u.Username, p.BotUser) || strings.EqualFold(u.Name, p.BotUser) ||
				strings.HasPrefix(strings.ToLower(u.Email), strings.ToLower(p.BotUser)+"@") ||
				strings.Contains(u.Name, wag.Subject(p.Key)) {
				rs.Member, rs.UserID, rs.WorkspaceRoles = true, u.ID, u.Roles
				return true
			}
		}
		return false
	}
	list, err := find(p.BotUser)
	if err != nil {
		rs.Error = err.Error()
		return rs
	}
	if !matched(list) {
		// WAG agent usernames are sanitized and truncated per subject, so the
		// bot-user query can miss them; the role key appears verbatim in the
		// agent user's display name — retry with it.
		list, err = find(p.Key)
		if err != nil {
			rs.Error = err.Error()
			return rs
		}
		_ = matched(list)
	}
	if !rs.Member {
		return rs
	}
	var items struct {
		Error string `json:"error"`
		Items []Item `json:"items"`
	}
	if err := c.Call(ctx, "list_items", map[string]any{"workspace_id": workspaceID, "assignee_id": rs.UserID, "limit": itemsPerRole}, &items); err != nil {
		rs.Error = err.Error()
		return rs
	}
	if items.Error != "" {
		rs.Error = items.Error
		return rs
	}
	for _, it := range items.Items {
		it.URL = s.itemURL(workspaceID, it.ID)
		rs.Items = append(rs.Items, it)
	}
	return rs
}

func (s *Service) agentRuns(ctx context.Context, workspaceID int) WindshiftAgents {
	out := WindshiftAgents{Runs: []AgentRun{}}
	url := fmt.Sprintf("%s/rest/api/v2/workspaces/%d/agent-runs?page_size=20", strings.TrimRight(s.WindshiftURL, "/"), workspaceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	token, terr := s.Token(ctx)
	if terr != nil {
		out.Error = terr.Error()
		return out
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		out.Error = fmt.Sprintf("GET agent-runs: HTTP %d", resp.StatusCode)
		return out
	}
	var page struct {
		Data struct {
			Runs []AgentRun `json:"runs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		out.Error = "decode agent-runs: " + err.Error()
		return out
	}
	for _, r := range page.Data.Runs {
		if r.ItemID != nil {
			r.ItemURL = s.itemURL(workspaceID, *r.ItemID)
		}
		out.Runs = append(out.Runs, r)
	}
	return out
}

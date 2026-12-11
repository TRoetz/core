package awp

import (
	"context"
	"strings"

	"windshift/crew/internal/mcpclient"
	"windshift/crew/roles"
)

// agentSpec is one crew role as the AWP sync_agents tool expects it.
type agentSpec struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	SystemPrompt string `json:"systemPrompt"`
}

// remoteAgent is one entry of AWP's agent definitions catalog (list_agent_definitions).
type remoteAgent struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	UpdatedAt   string `json:"updatedAt"`
}

// AgentSyncState is one crew role merged with its AWP catalog state — what the
// Crew console shows in its AWP view.
type AgentSyncState struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Executor    string `json:"executor"`
	Designs     bool   `json:"designs"`
	InAWP       bool   `json:"inAWP"`
	Source      string `json:"source"`
	UpdatedAt   string `json:"updatedAt"`
}

// SyncAgents pushes the crew role catalog — embedded profiles with the shared team
// protocol prepended — into AWP's agent catalog, so orchestrated runs can assign work
// packages to crew roles. AWP normalizes keys (solution_architect → solution-architect)
// and removes crew-source entries that are no longer listed.
func SyncAgents(ctx context.Context, c *mcpclient.Client) ([]SyncResult, error) {
	profiles, err := roles.Defaults()
	if err != nil {
		return nil, err
	}
	agents := make([]agentSpec, 0, len(profiles))
	for _, p := range profiles {
		agents = append(agents, agentSpec{
			Key:          p.Key,
			Name:         p.Name,
			Description:  p.Description,
			SystemPrompt: p.SystemPrompt(),
		})
	}
	var out struct {
		Upserted int      `json:"upserted"`
		Removed  []string `json:"removed"`
	}
	// sync_agents takes a single args parameter, so the payload nests under "args".
	if err := c.Call(ctx, "sync_agents", map[string]any{"args": map[string]any{"agents": agents}}, &out); err != nil {
		return nil, err
	}
	results := make([]SyncResult, 0, len(profiles))
	for _, p := range profiles {
		results = append(results, SyncResult{Key: p.Key, Status: "synced"})
	}
	return results, nil
}

// Agents reports the crew role catalog merged with AWP's agent catalog state.
func Agents(ctx context.Context, c *mcpclient.Client) ([]AgentSyncState, error) {
	profiles, err := roles.Defaults()
	if err != nil {
		return nil, err
	}
	var remote []remoteAgent
	if err := c.Call(ctx, "list_agent_definitions", map[string]any{}, &remote); err != nil {
		return nil, err
	}
	byKey := make(map[string]remoteAgent, len(remote))
	for _, a := range remote {
		byKey[NormalizeAgentKey(a.Key)] = a
	}
	out := make([]AgentSyncState, 0, len(profiles))
	for _, p := range profiles {
		state := AgentSyncState{Key: p.Key, Name: p.Name, Description: p.Description, Executor: p.Executor, Designs: p.Designs}
		if a, ok := byKey[NormalizeAgentKey(p.Key)]; ok {
			state.InAWP = true
			state.Source = a.Source
			state.UpdatedAt = a.UpdatedAt
		}
		out = append(out, state)
	}
	return out, nil
}

// NormalizeAgentKey mirrors AWP's AgentCatalogStore.NormalizeKey: lower-case, runs of
// non-alphanumerics collapsed to '-', so crew keys and AWP keys address the same agent.
func NormalizeAgentKey(key string) string {
	var sb strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(key)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			dash = false
		} else if sb.Len() > 0 && !dash {
			sb.WriteByte('-')
			dash = true
		}
	}
	return sb.String()
}

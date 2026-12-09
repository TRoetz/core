package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"windshift/crew/internal/config"
	"windshift/crew/roles"
)

// WriteTools are the agent tools that change files; members without write
// access to the repository always have them denied.
var WriteTools = []string{"edit", "write", "ast_edit"}

// Override is a member's harness configuration edited in the Console. It is
// the highest configuration layer, below governance.
type Override struct {
	Harness roles.Harness `json:"harness"`
	// Skills replaces the member's skills when not nil.
	Skills    []string  `json:"skills,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate rejects fields the Console may not set and invalid values.
func (o *Override) Validate() error {
	if o.Harness.Command != "" {
		return errors.New("harness.command can only be set in crew.yaml")
	}
	if err := o.Harness.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range o.Skills {
		if seen[s] {
			return fmt.Errorf("duplicate skill %q", s)
		}
		seen[s] = true
	}
	return nil
}

// Members stores Console overrides by role in a JSON file (empty path keeps
// them in memory).
type Members struct {
	path   string
	mu     sync.Mutex
	byRole map[string]Override
}

// OpenMembers loads the overrides at path (missing file = none).
func OpenMembers(path string) (*Members, error) {
	m := &Members{path: path, byRole: map[string]Override{}}
	if path == "" {
		return m, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // operator-configured members file
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read members: %w", err)
	}
	if err := json.Unmarshal(data, &m.byRole); err != nil {
		return nil, fmt.Errorf("parse members %s: %w", path, err)
	}
	return m, nil
}

// Get returns the override for role.
func (m *Members) Get(role string) (Override, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.byRole[role]
	return o, ok
}

// Put validates and stores an override.
func (m *Members) Put(role string, o Override) error {
	if err := o.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	o.UpdatedAt = time.Now().UTC()
	next := maps.Clone(m.byRole)
	next[role] = o
	if err := m.save(next); err != nil {
		return err
	}
	m.byRole = next
	return nil
}

// Delete removes a role's override (back to crew.yaml).
func (m *Members) Delete(role string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := maps.Clone(m.byRole)
	delete(next, role)
	if err := m.save(next); err != nil {
		return err
	}
	m.byRole = next
	return nil
}

func (m *Members) save(v map[string]Override) error {
	if m.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o750); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// Member is a crew member's effective harness configuration.
type Member struct {
	Role       string        `json:"role"`
	Name       string        `json:"name"`
	RepoAccess string        `json:"repo_access"`
	Harness    roles.Harness `json:"harness"`
	Skills     []string      `json:"skills"`
	Overridden bool          `json:"overridden"`
	// Override is the Console layer, so it can be edited on its own.
	Override *Override `json:"override,omitempty"`
	// Problem explains why a terminal cannot start (empty = ok).
	Problem string `json:"problem,omitempty"`
}

// Resolver computes effective member configurations.
type Resolver struct {
	Team       []roles.Profile
	Members    *Members
	Governance config.Governance
	Adapters   *Registry
	// CheckSkills reports unknown skill names (nil = no check).
	CheckSkills func(names []string) error
}

// Profile returns the team profile for role.
func (r *Resolver) Profile(role string) (*roles.Profile, bool) {
	for i := range r.Team {
		if r.Team[i].Key == role {
			return &r.Team[i], true
		}
	}
	return nil, false
}

// Member resolves one role: crew.yaml layers (already in the profile), the
// Console override, then governance.
func (r *Resolver) Member(role string) (Member, error) {
	p, ok := r.Profile(role)
	if !ok {
		return Member{}, fmt.Errorf("unknown role %q", role)
	}
	m := Member{Role: p.Key, Name: p.Name, RepoAccess: p.RepoAccess, Harness: p.Harness, Skills: slices.Clone(p.Skills)}
	if r.Members != nil {
		if o, ok := r.Members.Get(role); ok {
			m.Overridden = true
			o.Harness.Command = ""
			m.Override = &o
			m.Harness = m.Harness.Merge(o.Harness)
			if o.Skills != nil {
				m.Skills = slices.Clone(o.Skills)
			}
		}
	}
	if m.Skills == nil {
		m.Skills = []string{}
	}
	governed, err := Govern(m.Harness, p.RepoAccess, r.Governance)
	m.Harness = governed
	if err == nil && r.Adapters != nil {
		a, ok := r.Adapters.Get(m.Harness.Adapter)
		if !ok {
			err = fmt.Errorf("adapter %q is not available", m.Harness.Adapter)
		} else {
			err = a.Check(m.Harness)
		}
	}
	if err == nil && r.CheckSkills != nil {
		err = r.CheckSkills(m.Skills)
	}
	if err != nil {
		m.Problem = err.Error()
	}
	return m, nil
}

// All resolves every role.
func (r *Resolver) All() []Member {
	out := make([]Member, 0, len(r.Team))
	for i := range r.Team {
		m, _ := r.Member(r.Team[i].Key)
		out = append(out, m)
	}
	return out
}

// Govern applies governance and repository access to a harness config. It
// fails when the config asks for something governance forbids; caps (cost,
// denied tools, write tools) are applied silently.
func Govern(h roles.Harness, repoAccess string, gov config.Governance) (roles.Harness, error) {
	if h.Adapter == "" {
		return h, errors.New("no harness adapter configured")
	}
	if len(gov.Adapters) > 0 && !slices.Contains(gov.Adapters, h.Adapter) {
		return h, fmt.Errorf("governance does not allow adapter %q", h.Adapter)
	}
	if h.ApprovalMode != "" && !slices.Contains(gov.AllowedApprovalModes(), h.ApprovalMode) {
		return h, fmt.Errorf("governance does not allow approval mode %q", h.ApprovalMode)
	}
	if h.MCP == roles.MCPInherit && !gov.AllowMCPInherit {
		return h, errors.New("governance does not allow mcp: inherit (set governance.allow_mcp_inherit)")
	}
	if gov.MaxCostUSD > 0 && (h.MaxCostUSD == 0 || h.MaxCostUSD > gov.MaxCostUSD) {
		h.MaxCostUSD = gov.MaxCostUSD
	}
	deny := slices.Clone(gov.DenyTools)
	if repoAccess != roles.RepoWrite {
		deny = append(deny, WriteTools...)
	}
	if len(deny) > 0 {
		approvals := maps.Clone(h.ToolApprovals)
		if approvals == nil {
			approvals = map[string]string{}
		}
		for _, t := range deny {
			approvals[t] = roles.ApprovalDeny
		}
		h.ToolApprovals = approvals
	}
	return h, nil
}

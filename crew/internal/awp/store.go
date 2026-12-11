package awp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ProjectLink records the AWP project a Crew project syncs to.
type ProjectLink struct {
	AWPProjectID   string    `json:"awp_project_id"`
	AWPProjectName string    `json:"awp_project_name"`
	SyncedAt       time.Time `json:"synced_at"`
}

// WorkItemLink records an AWP work item pushed from a Windshift item.
type WorkItemLink struct {
	AWPWorkItemID string    `json:"awp_work_item_id"`
	WorkspaceID   int       `json:"workspace_id"`
	ItemKey       string    `json:"item_key"`
	PushedAt      time.Time `json:"pushed_at"`
	// LastStatus is the last "work=… run=…" state relayed to Windshift;
	// PullUpdates comments only when it changes.
	LastStatus string `json:"last_status,omitempty"`
}

// State is the persisted AWP mapping: Crew project → AWP project and
// Windshift item → AWP work item.
type State struct {
	Projects  map[string]ProjectLink  `json:"projects"`
	WorkItems map[string]WorkItemLink `json:"work_items"`
}

// Store persists State as JSON (awp.json next to the rooms file). An empty
// path keeps it in memory.
type Store struct {
	path  string
	mu    sync.Mutex
	state State
}

// OpenStore loads the mappings at path (missing file = empty).
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, state: State{Projects: map[string]ProjectLink{}, WorkItems: map[string]WorkItemLink{}}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // operator-configured state file
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read awp state: %w", err)
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return nil, fmt.Errorf("parse awp state %s: %w", path, err)
	}
	if s.state.Projects == nil {
		s.state.Projects = map[string]ProjectLink{}
	}
	if s.state.WorkItems == nil {
		s.state.WorkItems = map[string]WorkItemLink{}
	}
	return s, nil
}

func itemLinkKey(workspaceID int, itemKey string) string {
	return fmt.Sprintf("%d/%s", workspaceID, itemKey)
}

// ProjectLinkFor returns the AWP project a crew project key syncs to.
func (s *Store) ProjectLinkFor(key string) (ProjectLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.state.Projects[key]
	return l, ok
}

// PutProjectLink records (or replaces) a crew project's AWP mapping.
func (s *Store) PutProjectLink(key string, l ProjectLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Projects[key] = l
	return s.saveLocked()
}

// WorkItemLinkFor returns the mapping for one pushed Windshift item.
func (s *Store) WorkItemLinkFor(workspaceID int, itemKey string) (WorkItemLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.state.WorkItems[itemLinkKey(workspaceID, itemKey)]
	return l, ok
}

// WorkItemLinks returns the pushed items of a workspace, ordered by item key.
func (s *Store) WorkItemLinks(workspaceID int) []WorkItemLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []WorkItemLink
	for _, l := range s.state.WorkItems {
		if l.WorkspaceID == workspaceID {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ItemKey < out[j].ItemKey })
	return out
}

// PutWorkItemLink records (or replaces) a pushed item's mapping.
func (s *Store) PutWorkItemLink(workspaceID int, itemKey string, l WorkItemLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.WorkItems[itemLinkKey(workspaceID, itemKey)] = l
	return s.saveLocked()
}

// UpdateWorkItemStatus records the state last relayed for a pushed item.
func (s *Store) UpdateWorkItemStatus(workspaceID int, itemKey, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := itemLinkKey(workspaceID, itemKey)
	l, ok := s.state.WorkItems[k]
	if !ok {
		return nil
	}
	l.LastStatus = status
	s.state.WorkItems[k] = l
	return s.saveLocked()
}

// Counts returns how many projects and work items are mapped.
func (s *Store) Counts() (projects, workItems int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state.Projects), len(s.state.WorkItems)
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return fmt.Errorf("create awp state dir: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write awp state: %w", err)
	}
	return os.Rename(tmp, s.path)
}
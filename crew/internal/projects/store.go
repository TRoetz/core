package projects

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

// Assignment records that the crew works in a Windshift workspace. It is
// the Console's counterpart of a `projects:` entry in crew.yaml.
type Assignment struct {
	WorkspaceID int       `json:"workspace_id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	AssignedAt  time.Time `json:"assigned_at"`
}

// Store persists assignments as JSON. An empty path keeps them in memory.
type Store struct {
	path string
	mu   sync.Mutex
	byWS map[int]Assignment
}

// OpenStore loads the assignments at path (missing file = none).
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, byWS: map[int]Assignment{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // operator-configured projects file
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read projects: %w", err)
	}
	var list []Assignment
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse projects %s: %w", path, err)
	}
	for _, a := range list {
		s.byWS[a.WorkspaceID] = a
	}
	return s, nil
}

// List returns assignments ordered by key.
func (s *Store) List() []Assignment {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

func (s *Store) listLocked() []Assignment {
	out := make([]Assignment, 0, len(s.byWS))
	for _, a := range s.byWS {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Has reports whether the crew is assigned to the workspace.
func (s *Store) Has(workspaceID int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.byWS[workspaceID]
	return ok
}

// Put adds or replaces an assignment.
func (s *Store) Put(a Assignment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byWS[a.WorkspaceID] = a
	return s.saveLocked()
}

// Delete removes an assignment.
func (s *Store) Delete(workspaceID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byWS, workspaceID)
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.listLocked(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return fmt.Errorf("create projects dir: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write projects: %w", err)
	}
	return os.Rename(tmp, s.path)
}

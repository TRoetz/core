package negotiate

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

// Room is a negotiation session. Its record of truth is the Windshift item
// and its comments; the store only remembers which items are rooms.
type Room struct {
	Key         string     `json:"key"`
	ItemID      int        `json:"item_id"`
	WorkspaceID int        `json:"workspace_id"`
	Title       string     `json:"title"`
	Status      string     `json:"status"` // open | approved
	CreatedAt   time.Time  `json:"created_at"`
	ApprovedAt  *time.Time `json:"approved_at,omitempty"`
	Stories     []string   `json:"stories,omitempty"`
}

const (
	StatusOpen     = "open"
	StatusApproved = "approved"
)

// Store is the local index of rooms, persisted as JSON. An empty path keeps
// it in memory.
type Store struct {
	path  string
	mu    sync.Mutex
	rooms map[string]Room
}

// OpenStore loads the index at path (missing file = empty index).
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, rooms: map[string]Room{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // operator-configured rooms file
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read rooms: %w", err)
	}
	var rooms []Room
	if err := json.Unmarshal(data, &rooms); err != nil {
		return nil, fmt.Errorf("parse rooms %s: %w", path, err)
	}
	for _, r := range rooms {
		s.rooms[r.Key] = r
	}
	return s, nil
}

// List returns rooms, newest first.
func (s *Store) List() []Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Room, 0, len(s.rooms))
	for _, r := range s.rooms {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].Key < out[j].Key
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// Get returns the room with key.
func (s *Store) Get(key string) (Room, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[key]
	return r, ok
}

// Put inserts or replaces a room and persists the index.
func (s *Store) Put(r Room) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rooms[r.Key] = r
	if s.path == "" {
		return nil
	}
	rooms := make([]Room, 0, len(s.rooms))
	for _, room := range s.rooms {
		rooms = append(rooms, room)
	}
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].Key < rooms[j].Key })
	data, err := json.MarshalIndent(rooms, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return fmt.Errorf("create rooms dir: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write rooms: %w", err)
	}
	return os.Rename(tmp, s.path)
}

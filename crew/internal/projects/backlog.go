package projects

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ItemType is a Windshift item type with its hierarchy level (0 = top).
type ItemType struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
}

// BacklogItem is an initiative/epic (portfolio item) with its portfolio
// children and the negotiation room on it, if any.
type BacklogItem struct {
	Item
	Level    int           `json:"level"`
	Room     string        `json:"room,omitempty"`
	Children []BacklogItem `json:"children"`
}

// Backlog is the portfolio of a workspace: the item types above the
// delivery level (e.g. Initiative, Epic) and the items of those types as a
// tree. Rooms are started on, or under, these items.
type Backlog struct {
	Workspace Workspace     `json:"workspace"`
	Types     []ItemType    `json:"types"`
	Items     []BacklogItem `json:"items"`
	Truncated bool          `json:"truncated,omitempty"`
}

const backlogLimit = 200

// portfolioTypes returns the item types above the lowest regular hierarchy
// level, top level first. A workspace with a single level has none.
func portfolioTypes(all []ItemType) []ItemType {
	maxLevel := -1
	for _, t := range all {
		if t.Level > maxLevel {
			maxLevel = t.Level
		}
	}
	out := []ItemType{}
	for _, t := range all {
		if t.Level >= 0 && t.Level < maxLevel {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	return out
}

// Backlog returns the workspace's initiatives and epics as a tree.
func (s *Service) Backlog(ctx context.Context, workspaceID int) (Backlog, error) {
	c, err := s.Dial(ctx)
	if err != nil {
		return Backlog{}, err
	}
	defer func() { _ = c.Close() }()
	all, err := s.workspaces(ctx, c)
	if err != nil {
		return Backlog{}, err
	}
	b := Backlog{Types: []ItemType{}, Items: []BacklogItem{}}
	found := false
	for _, w := range all {
		if w.ID == workspaceID {
			b.Workspace, found = w, true
		}
	}
	if !found {
		return Backlog{}, ErrNotFound
	}
	var types struct {
		Error     string `json:"error"`
		ItemTypes []struct {
			ItemType
			HierarchyLevel int `json:"hierarchy_level"`
		} `json:"item_types"`
	}
	if err := c.Call(ctx, "list_item_types", map[string]any{"workspace_id": workspaceID}, &types); err != nil {
		return Backlog{}, err
	}
	if types.Error != "" {
		return Backlog{}, fmt.Errorf("list_item_types: %s", types.Error)
	}
	allTypes := make([]ItemType, 0, len(types.ItemTypes))
	for _, t := range types.ItemTypes {
		t.Level = t.HierarchyLevel
		allTypes = append(allTypes, t.ItemType)
	}
	b.Types = portfolioTypes(allTypes)
	if len(b.Types) == 0 {
		return b, nil
	}
	levelByName := map[string]int{}
	ids := make([]string, 0, len(b.Types))
	for _, t := range b.Types {
		levelByName[strings.ToLower(t.Name)] = t.Level
		ids = append(ids, strconv.Itoa(t.ID))
	}
	var items struct {
		Error string `json:"error"`
		Items []Item `json:"items"`
		Total int    `json:"total"`
	}
	args := map[string]any{"workspace_id": workspaceID, "limit": backlogLimit, "filter": "itemtype IN (" + strings.Join(ids, ", ") + ")"}
	if err := c.Call(ctx, "list_items", args, &items); err != nil {
		return Backlog{}, err
	}
	if items.Error != "" {
		return Backlog{}, fmt.Errorf("list_items: %s", items.Error)
	}
	b.Truncated = items.Total > len(items.Items)

	rooms := map[int]string{}
	for _, r := range s.rooms(workspaceID) {
		rooms[r.ItemID] = r.Key
	}
	nodes := map[int]*BacklogItem{}
	order := make([]int, 0, len(items.Items))
	for _, it := range items.Items {
		it.URL = s.itemURL(workspaceID, it.ID)
		n := &BacklogItem{Item: it, Level: levelByName[strings.ToLower(it.Type)], Room: rooms[it.ID], Children: []BacklogItem{}}
		nodes[it.ID] = n
		order = append(order, it.ID)
	}
	// Parents come from get_item_children on every portfolio item that has
	// a lower portfolio level below it.
	parent := map[int]int{}
	bottom := b.Types[len(b.Types)-1].Level
	for _, id := range order {
		if nodes[id].Level >= bottom {
			continue
		}
		var kids struct {
			Error    string `json:"error"`
			Children []Item `json:"children"`
		}
		if err := c.Call(ctx, "get_item_children", map[string]any{"item_id": id}, &kids); err != nil || kids.Error != "" {
			continue
		}
		for _, k := range kids.Children {
			if _, ok := nodes[k.ID]; ok {
				parent[k.ID] = id
			}
		}
	}
	var build func(id int) BacklogItem
	build = func(id int) BacklogItem {
		n := *nodes[id]
		n.Children = []BacklogItem{}
		for _, cid := range order {
			if parent[cid] == id {
				n.Children = append(n.Children, build(cid))
			}
		}
		return n
	}
	for _, id := range order {
		if _, ok := parent[id]; !ok {
			b.Items = append(b.Items, build(id))
		}
	}
	sort.SliceStable(b.Items, func(i, j int) bool { return b.Items[i].Level < b.Items[j].Level })
	return b, nil
}

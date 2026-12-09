// Package knowledge writes a knowledge pack into a Windshift workspace as
// pages, using only Windshift's MCP page tools. Applying is idempotent:
// pages are matched by title under the same parent, so re-running only
// creates missing pages and, with Update set, refreshes changed content.
package knowledge

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"windshift/crew/pack"
)

// Caller is the part of the MCP client the applier needs.
type Caller interface {
	Call(ctx context.Context, name string, args, out any) error
}

// Action describes what happened to one pack page.
type Action string

const (
	Created   Action = "created"
	Updated   Action = "updated"
	Unchanged Action = "unchanged"
	Skipped   Action = "skipped" // exists with different content and Update is off
	Planned   Action = "create"  // dry run: would be created
)

// Result is the outcome for one page.
type Result struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Depth  int    `json:"depth"`
	Action Action `json:"action"`
	PageID int    `json:"page_id,omitempty"`
}

// Options control Apply.
type Options struct {
	// Workspace is a Windshift workspace key (e.g. "WS") or numeric ID.
	Workspace string
	// ParentID places the pack's root page under an existing page.
	ParentID *int
	// Update overwrites pages whose content differs from the pack.
	Update bool
	// DryRun reports what would change without writing.
	DryRun bool
}

type page struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
}

// toolError catches the {"error": "..."} results Windshift tools return for
// domain failures (not found, permission denied).
type toolError struct {
	Error string `json:"error"`
}

func (e *toolError) err() string { return e.Error }

type errorer interface{ err() string }

func call(ctx context.Context, c Caller, name string, args any, out errorer) error {
	if err := c.Call(ctx, name, args, out); err != nil {
		return err
	}
	if msg := out.err(); msg != "" {
		return fmt.Errorf("%s: %s", name, msg)
	}
	return nil
}

type listPagesOut struct {
	toolError
	Pages []page `json:"pages"`
}

type pageOut struct {
	toolError
	Page    page   `json:"page"`
	Content string `json:"content"`
}

type workspacesOut struct {
	toolError
	Workspaces []struct {
		ID  int    `json:"id"`
		Key string `json:"key"`
	} `json:"workspaces"`
}

// ResolveWorkspace turns a workspace key or numeric ID into an ID.
func ResolveWorkspace(ctx context.Context, c Caller, ref string) (int, error) {
	if id, err := strconv.Atoi(ref); err == nil && id > 0 {
		return id, nil
	}
	var out workspacesOut
	if err := call(ctx, c, "list_workspaces", map[string]any{}, &out); err != nil {
		return 0, err
	}
	for _, w := range out.Workspaces {
		if strings.EqualFold(w.Key, ref) {
			return w.ID, nil
		}
	}
	return 0, fmt.Errorf("workspace %q not found or not accessible", ref)
}

// Apply writes root and its descendants into the workspace.
func Apply(ctx context.Context, c Caller, root *pack.Page, opts Options) ([]Result, error) {
	ws, err := ResolveWorkspace(ctx, c, opts.Workspace)
	if err != nil {
		return nil, err
	}
	a := &applier{c: c, ws: ws, opts: opts, children: map[string]map[string]int{}}
	err = a.apply(ctx, root, opts.ParentID, 0)
	return a.results, err
}

type applier struct {
	c        Caller
	ws       int
	opts     Options
	results  []Result
	children map[string]map[string]int // parent key -> title -> page id
}

func (a *applier) apply(ctx context.Context, p *pack.Page, parent *int, depth int) error {
	res := Result{Path: p.Path, Title: p.Title, Depth: depth}
	existing, err := a.find(ctx, parent, p.Title)
	if err != nil {
		return err
	}
	switch {
	case existing == 0 && a.opts.DryRun:
		res.Action = Planned
	case existing == 0:
		var out pageOut
		args := map[string]any{"workspace_id": a.ws, "title": p.Title, "content": p.Content}
		if parent != nil {
			args["parent_id"] = *parent
		}
		if err := call(ctx, a.c, "create_page", args, &out); err != nil {
			return fmt.Errorf("%s: %w", p.Path, err)
		}
		res.Action, res.PageID = Created, out.Page.ID
	default:
		res.PageID = existing
		var cur pageOut
		if err := call(ctx, a.c, "get_page", map[string]any{"page_id": existing}, &cur); err != nil {
			return fmt.Errorf("%s: %w", p.Path, err)
		}
		switch {
		case normalize(cur.Content) == normalize(p.Content):
			res.Action = Unchanged
		case !a.opts.Update:
			res.Action = Skipped
		case a.opts.DryRun:
			res.Action = Updated
		default:
			var out pageOut
			if err := call(ctx, a.c, "update_page", map[string]any{"page_id": existing, "content": p.Content}, &out); err != nil {
				return fmt.Errorf("%s: %w", p.Path, err)
			}
			res.Action = Updated
		}
	}
	a.results = append(a.results, res)
	if res.PageID == 0 {
		// Dry run of a new section: all its descendants would be new.
		for _, ch := range p.Children {
			_ = ch.Walk(func(q *pack.Page, d int) error {
				a.results = append(a.results, Result{Path: q.Path, Title: q.Title, Depth: depth + 1 + d, Action: Planned})
				return nil
			})
		}
		return nil
	}
	id := res.PageID
	for _, ch := range p.Children {
		if err := a.apply(ctx, ch, &id, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (a *applier) find(ctx context.Context, parent *int, title string) (int, error) {
	key := "root"
	if parent != nil {
		key = strconv.Itoa(*parent)
	}
	byTitle, ok := a.children[key]
	if !ok {
		args := map[string]any{"workspace_id": a.ws}
		if parent != nil {
			args["parent_id"] = *parent
		}
		var out listPagesOut
		if err := call(ctx, a.c, "list_pages", args, &out); err != nil {
			return 0, err
		}
		byTitle = make(map[string]int, len(out.Pages))
		for _, pg := range out.Pages {
			if _, dup := byTitle[pg.Title]; !dup {
				byTitle[pg.Title] = pg.ID
			}
		}
		a.children[key] = byTitle
	}
	return byTitle[title], nil
}

func normalize(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

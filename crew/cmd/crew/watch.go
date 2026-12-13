package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"windshift/crew/internal/awp"
	"windshift/crew/internal/config"
	"windshift/crew/internal/mcpclient"
	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/projects"
	"windshift/crew/internal/wag"
	"windshift/crew/roles"
)

// newWatchCmd builds the watch command: it polls Windshift for items assigned
// to crew agents and runs each newly assigned item through the governed AWP
// pipeline (push -> orchestrate -> relay states back as item comments).
func newWatchCmd(cfgPath func() string, load func() (config.Config, error)) *cobra.Command {
	var interval time.Duration
	var once bool
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Pick up Windshift item assignments and comment mentions and run them through AWP",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			roomsFile := defaultRoomsFile(cfgPath())
			ks, err := wag.EnsureKey(filepath.Dir(roomsFile))
			if err != nil {
				return err
			}
			slog.Debug("watch: keystore loaded", "kid", ks.Kid, "dir", filepath.Dir(roomsFile))
			prov, err := wagProvider(&cfg, team, ks)
			if err != nil {
				return err
			}
			proj, err := newProjects(&cfg, team, nil, roomsFile, prov)
			if err != nil {
				return err
			}
			proj.Rooms = func() []negotiate.Room { return nil }
			awpSvc, err := newAwpService(&cfg, roomsFile, prov)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			slog.Info("crew watch started", "interval", interval.String(), "windshift", cfg.Windshift.URL)
			seen := openSeenComments(filepath.Join(filepath.Dir(roomsFile), "watch-comments.json"))
			for {
				watchPass(ctx, proj, awpSvc)
				commentPass(ctx, cfg, team, proj, prov, seen)
				if once {
					return nil
				}
				select {
				case <-ctx.Done():
					return nil
				case <-ticker.C:
				}
			}
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 15*time.Second, "poll interval")
	cmd.Flags().BoolVar(&once, "once", false, "run a single pass and exit")
	return cmd
}

// watchPass runs one pass: every item assigned to a crew agent without an AWP
// link is pushed, orchestrated, and the resulting states are relayed back to
// Windshift as comments on the item.
func watchPass(ctx context.Context, proj *projects.Service, awpSvc *awp.Service) {
	summaries, err := proj.List(ctx)
	if err != nil {
		slog.Warn("watch: list workspaces failed", "error", err)
		return
	}
	for _, s := range summaries {
		ws := s.Workspace.ID
		if ws == 0 {
			continue
		}
		detail, err := proj.Detail(ctx, ws)
		if err != nil {
			slog.Warn("watch: workspace detail failed", "workspace", ws, "error", err)
			continue
		}
		var keys []string
		for _, rs := range detail.Crew {
			if !rs.Member {
				continue
			}
			for _, it := range rs.Items {
				if awpSvc.Linked(ws, it.Key) {
					continue
				}
				keys = append(keys, it.Key)
			}
		}
		if len(keys) > 0 {
			results, err := awpSvc.PushItems(ctx, ws, keys)
			if err != nil {
				slog.Warn("watch: push failed", "workspace", ws, "error", err)
				continue
			}
			for _, res := range results {
				if res.Error != "" {
					slog.Warn("watch: push item failed", "item", res.ItemKey, "error", res.Error)
					continue
				}
				slog.Info("watch: assigned item picked up", "workspace", ws, "item", res.ItemKey, "awp", res.AWPWorkItemID)
				runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				orch, err := awpSvc.Orchestrate(runCtx, ws, res.ItemKey)
				cancel()
				if err != nil {
					slog.Warn("watch: orchestrate failed", "item", res.ItemKey, "error", err)
					continue
				}
				slog.Info("watch: orchestrated", "item", orch.ItemKey, "state", orch.State, "run", orch.RunState)
			}
		}
		// Relay AWP state changes every pass, not only on pushes: a run can
		// finish long after its item was assigned.
		if _, err := awpSvc.PullUpdates(ctx, ws, true); err != nil {
			slog.Warn("watch: relay failed", "workspace", ws, "error", err)
		}
		// Goal relay: work the AWP goal driver creates reaches the Windshift
		// backlog through goals, not through pushed items.
		if _, err := awpSvc.PullGoals(ctx, ws, true); err != nil {
			slog.Warn("watch: goal relay failed", "workspace", ws, "error", err)
		}
	}
}

// mentionComment is the subset of a Windshift comment the monitor routes.
type mentionComment struct {
	ID      int    `json:"id"`
	ItemID  int    `json:"item_id"`
	Content string `json:"content"`
	Author  string `json:"author"`
}

// seenComments persists processed comment IDs so each mention is answered once.
type seenComments struct {
	Seen map[int]bool `json:"seen"`
	path string
}

func openSeenComments(path string) *seenComments {
	sc := &seenComments{Seen: map[int]bool{}, path: path}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, sc)
		if sc.Seen == nil {
			sc.Seen = map[int]bool{}
		}
	}
	return sc
}

func (sc *seenComments) save() {
	if sc.path == "" {
		return
	}
	raw, err := json.Marshal(sc)
	if err != nil {
		return
	}
	_ = os.WriteFile(sc.path, raw, 0o600)
}

// commentPass answers mentions of crew agents in Windshift comments: the
// mentioned role registers the request as governed AWP work and replies on
// the item with the work id and run outcome. Replies are prefixed "[crew:"
// and agent-authored comments are skipped, so the monitor cannot loop.
func commentPass(ctx context.Context, cfg config.Config, team []roles.Profile, proj *projects.Service, prov *wag.Provider, seen *seenComments) {
	token, err := prov.Token(ctx, "")
	if err != nil {
		slog.Warn("watch: comment pass token failed", "error", err)
		return
	}
	conn, err := mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
	if err != nil {
		slog.Warn("watch: comment pass dial failed", "error", err)
		return
	}
	summaries, err := proj.List(ctx)
	if err != nil {
		slog.Warn("watch: comment pass list failed", "error", err)
		return
	}
	slog.Debug("watch: comment pass workspaces", "n", len(summaries))
	for _, s := range summaries {
		ws := s.Workspace.ID
		if ws == 0 {
			continue
		}
		var items struct {
			Error string          `json:"error"`
			Items []projects.Item `json:"items"`
		}
		if err := conn.Call(ctx, "list_items", map[string]any{"workspace_id": ws, "limit": 50}, &items); err != nil {
			slog.Warn("watch: list items for comments failed", "workspace", ws, "error", err)
			continue
		}
		slog.Debug("watch: comment pass items", "workspace", ws, "n", len(items.Items), "toolError", items.Error)
		for _, it := range items.Items {
			var cmts struct {
				Error    string           `json:"error"`
				Comments []mentionComment `json:"comments"`
			}
			if err := conn.Call(ctx, "list_comments", map[string]any{"item_key": it.Key}, &cmts); err != nil {
				slog.Warn("watch: list comments failed", "item", it.Key, "error", err)
				continue
			}
			slog.Debug("watch: comment pass comments", "item", it.Key, "n", len(cmts.Comments), "toolError", cmts.Error)
			for _, c := range cmts.Comments {
				slog.Debug("watch: comment pass comment", "id", c.ID, "author", c.Author, "seen", seen.Seen[c.ID], "content", c.Content)
				if seen.Seen[c.ID] {
					continue
				}
				seen.Seen[c.ID] = true
				if strings.HasPrefix(c.Content, "[crew:") || strings.HasPrefix(c.Author, "Workload agent") {
					continue
				}
				role := matchRole(team, c.Content)
				if role == nil {
					continue
				}
				slog.Info("watch: comment mention detected", "workspace", ws, "item", it.Key, "role", role.Key, "comment", c.ID)
				respondToMention(ctx, cfg, prov, *role, ws, it, c)
			}
		}
	}
	seen.save()
}

// matchRole maps a comment to the crew role it mentions by bot username.
func matchRole(team []roles.Profile, content string) *roles.Profile {
	low := strings.ToLower(content)
	for i := range team {
		p := &team[i]
		// Windshift stores user mentions as @{Display#id}; the display name
		// carries the WAG agent slug ("Workload agent/crew:<key>"), while the
		// bot username uses the hyphen form.
		for _, pat := range []string{strings.ToLower(p.BotUser), "crew:" + p.Key} {
			if pat != "" && strings.Contains(low, pat) {
				return p
			}
		}
	}
	return nil
}

// respondToMention registers the mentioned request as governed AWP work and
// replies on the Windshift item as the mentioned role's agent user, in the
// role's own voice: drafted from facts gathered on the item, not from a
// status template.
func respondToMention(ctx context.Context, cfg config.Config, prov *wag.Provider, role roles.Profile, ws int, item projects.Item, c mentionComment) {
	runes := []rune(c.Content)
	quote := string(runes[:minInt(len(runes), 90)])
	awpConn, err := awp.Dial(ctx, cfg.Awp.MCPURL(), cfg.Awp.Actor(), cfg.Awp.Tenant())
	if err != nil {
		slog.Warn("watch: mention awp dial failed", "role", role.Key, "error", err)
		return
	}
	wi, err := awp.CreateWorkItem(ctx, awpConn, awp.CreateWorkItemArgs{
		Tenant:             cfg.Awp.Tenant(),
		Title:              fmt.Sprintf("[%s] %s: %s", role.Key, item.Key, quote),
		Objective:          fmt.Sprintf("Windshift %s comment %d from %s: %s", item.Key, c.ID, c.Author, c.Content),
		AcceptanceCriteria: []string{fmt.Sprintf("%s answers the mention on Windshift %s and the reply is visible on the item.", role.Name, item.Key)},
		ExpectedOutcome:    fmt.Sprintf("%s acknowledges and delivers the requested design, plan or answer on the item.", role.Name),
		SourceSystemID:     fmt.Sprintf("windshift-comment:%d", c.ID),
	})
	if err != nil {
		slog.Warn("watch: mention work item failed", "role", role.Key, "error", err)
		return
	}
	wi, err = awp.SubmitWorkItem(ctx, awpConn, wi.ID, wi.Version)
	if err != nil {
		slog.Warn("watch: mention submit failed", "role", role.Key, "error", err)
		return
	}
	orchConn, err := awp.Dial(ctx, cfg.Awp.MCPURL(), cfg.Awp.OrchestratorActor(), cfg.Awp.Tenant())
	if err != nil {
		slog.Warn("watch: mention orchestrator dial failed", "role", role.Key, "error", err)
		return
	}
	packages := []any{map[string]any{
		"id":           "respond",
		"objective":    fmt.Sprintf("Answer the mention on Windshift %s as %s.", item.Key, role.Name),
		"agentProfile": cfg.Awp.OrchestrateAgentProfile(),
	}}
	wi, _, err = awp.OrchestrateWorkItem(ctx, orchConn, wi.ID, packages)
	if err != nil {
		slog.Warn("watch: mention orchestrate failed", "role", role.Key, "error", err)
		return
	}
	roleToken, err := prov.Token(ctx, role.Key)
	if err != nil {
		slog.Warn("watch: mention role token failed", "role", role.Key, "error", err)
		return
	}
	roleConn, err := mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), roleToken)
	if err != nil {
		slog.Warn("watch: mention role dial failed", "role", role.Key, "error", err)
		return
	}
	pages := designPages(ctx, roleConn, ws, item, cfg.Windshift.URL)
	content := draftMentionReply(ctx, role, ws, item, c, wi.ID, wi.State, pages)
	var out struct {
		Error string `json:"error"`
	}
	if err := roleConn.Call(ctx, "add_comment", map[string]any{"item_key": item.Key, "content": content}, &out); err != nil {
		slog.Warn("watch: mention reply failed", "role", role.Key, "error", err)
		return
	}
	slog.Info("watch: mention answered", "item", item.Key, "role", role.Key, "work", wi.ID)
}

// pageFact is a workspace page that may already hold the requested design.
type pageFact struct {
	Title string
	URL   string
}

// designPages lists workspace pages whose titles reference the item, so a
// drafted reply can point at designs that already exist instead of promising
// work that is already delivered.
func designPages(ctx context.Context, conn *mcpclient.Client, ws int, item projects.Item, baseURL string) []pageFact {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out struct {
		Error string `json:"error"`
		Pages []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"pages"`
	}
	if err := conn.Call(cctx, "list_pages", map[string]any{"workspace_id": ws}, &out); err != nil || out.Error != "" {
		slog.Debug("watch: design page lookup failed", "workspace", ws, "error", err, "toolError", out.Error)
		return nil
	}
	needles := []string{strings.ToLower(item.Key), strings.ToLower(item.Title)}
	var facts []pageFact
	for _, p := range out.Pages {
		low := strings.ToLower(p.Title)
		for _, n := range needles {
			if n != "" && strings.Contains(low, n) {
				url := p.URL
				if strings.HasPrefix(url, "/") {
					url = strings.TrimRight(baseURL, "/") + url
				}
				facts = append(facts, pageFact{Title: p.Title, URL: url})
				break
			}
		}
	}
	return facts
}

// draftMentionReply writes the role's comment the way a colleague would:
// short, conversational, grounded in facts gathered from Windshift. The omp
// runtime drafts the prose; when it cannot answer, a plainly worded fallback
// built from the same facts keeps the thread human.
func draftMentionReply(ctx context.Context, role roles.Profile, ws int, item projects.Item, c mentionComment, workID, workState string, pages []pageFact) string {
	facts := &strings.Builder{}
	fmt.Fprintf(facts, "Workspace id: %d\nItem: %s — %s (status %s)\n", ws, item.Key, item.Title, item.Status)
	if len(pages) == 0 {
		facts.WriteString("Design pages already in this workspace for this item: none yet.\n")
	} else {
		facts.WriteString("Design pages already in this workspace for this item:\n")
		for _, p := range pages {
			fmt.Fprintf(facts, "- %s: %s\n", p.Title, p.URL)
		}
	}
	fmt.Fprintf(facts, "Governed work registered for this request: %s (state %s)\n", workID, workState)
	user := fmt.Sprintf("%s\n\n%s wrote: %s\n\nDraft the reply as %s now.", facts.String(), c.Author, c.Content, role.Name)
	sys := role.SystemPrompt() + "\n\n" +
		"You are replying as a colleague in a Windshift work-item comment thread. " +
		"Rules: one to four sentences of plain conversational prose; no status codes, machine markers or bullet lists. " +
		"Use only the facts given; never invent URLs, page names, identifiers or file names. " +
		"If the requester asks for a deliverable that already exists in the facts, point at it directly, including the link. " +
		"If it does not exist yet, say you are working on it, what you will deliver, and ask for any feedback or specifics needed. " +
		"Do not mention governance, work-item registration or run states unless the requester asks about process."

	if text, ok := awp.RunOmpDraft(ctx, sys, user); ok {
		return text
	}
	slog.Warn("watch: mention reply draft unavailable", "role", role.Key)
	return fallbackMentionReply(role, item, pages)
}

// fallbackMentionReply is the no-runtime path: human-worded, but built from
// the same facts without a model call.
func fallbackMentionReply(role roles.Profile, item projects.Item, pages []pageFact) string {
	reply := fmt.Sprintf("Hi — %s here. I've picked up your request on %s (\"%s\"). ", role.Name, item.Key, item.Title)
	if len(pages) > 0 {
		reply += "The latest design is already on the workspace pages: "
		for i, p := range pages {
			if i > 0 {
				reply += ", "
			}
			reply += fmt.Sprintf("%s (%s)", p.Title, p.URL)
		}
		reply += ". Let me know if you want anything expanded."
	} else {
		reply += "I'm drafting it now and will post it here for review shortly — tell me if a specific aspect matters most."
	}
	return reply
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

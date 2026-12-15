// Package negotiate runs negotiation rooms: humans discuss the next feature
// with the negotiator roles (Product Owner, Architect, Lead Designer).
//
// A room is a Windshift item (a Feature, or the workspace default type).
// Every message is a comment on that item, so the whole discussion is
// tracked in Windshift. Human messages are posted with the console's token;
// agent replies are posted as "[crew:discussion] role=<key>" comments with
// the role's token when one is configured. Approving a room asks the Product
// Owner for the agreed story breakdown, creates the stories as child items
// and records a "[crew:decision]" comment. Nothing is written to the backlog
// beyond the room item and its comments until a human approves.
package negotiate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"windshift/crew/roles"
	"windshift/internal/llm"
)

// Errors mapped to HTTP statuses by the console.
var (
	ErrNotFound = errors.New("room not found")
	ErrBusy     = errors.New("the crew is still responding in this room")
	ErrInvalid  = errors.New("invalid request")
	ErrClosed   = errors.New("room is already approved")
)

// Conn is an MCP connection to Windshift.
type Conn interface {
	Call(ctx context.Context, name string, args, out any) error
	Close() error
}

// Dialer opens an MCP connection with a bearer token.
type Dialer func(ctx context.Context, token string) (Conn, error)

// Completer runs one LLM completion for a role.
type Completer func(ctx context.Context, role *roles.Profile, msgs []llm.Message) (string, error)

// Service implements negotiation rooms.
type Service struct {
	Team []roles.Profile
	Dial Dialer
	// Token returns the bearer token for a role key, falling back to the
	// console's own token; Token(ctx, "") is the console's token. Errors
	// abort the call (fail closed) — with the Workload Authorization Grant
	// on, a token-endpoint failure must never fall back to a shared
	// credential.
	Token    func(ctx context.Context, role string) (string, error)
	Complete Completer
	Store    *Store
	// TurnTimeout bounds one background turn (all agent replies). Default 20m.
	TurnTimeout time.Duration
	Now         func() time.Time

	mu    sync.Mutex
	turns map[string]*turn
	wg    sync.WaitGroup
}

type turn struct {
	Phase   string   `json:"phase"` // reply | approve
	Pending []string `json:"pending"`
	Error   string   `json:"error,omitempty"`
	running bool
}

// Workspace is a Windshift workspace a room can be created in.
type Workspace struct {
	ID   int    `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Item is the room's Windshift item.
type Item struct {
	ID          int    `json:"id"`
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status,omitempty"`
	Type        string `json:"type,omitempty"`
	WorkspaceID int    `json:"workspace_id"`
}

// Message is one comment on the room item.
type Message struct {
	ID        int    `json:"id"`
	Kind      string `json:"kind"` // human | discussion | decision | handoff
	Role      string `json:"role,omitempty"`
	Speaker   string `json:"speaker"`
	Author    string `json:"author,omitempty"`
	Topic     string `json:"topic,omitempty"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// Thread is a room with its item, messages and in-flight turn.
type Thread struct {
	Room     Room      `json:"room"`
	Item     Item      `json:"item"`
	Messages []Message `json:"messages"`
	Phase    string    `json:"phase,omitempty"`
	Pending  []string  `json:"pending"`
	Error    string    `json:"error,omitempty"`
}

// RoomView is a room in the list, with its in-flight state.
type RoomView struct {
	Room
	Busy  bool   `json:"busy"`
	Error string `json:"error,omitempty"`
}

// CreateRequest starts a room. ItemTypeID picks the room item's type (e.g.
// Initiative or Epic; default: Feature, Epic or Initiative); ParentID nests
// it under an existing item, e.g. a new epic under an initiative.
type CreateRequest struct {
	WorkspaceID int    `json:"workspace_id"`
	Title       string `json:"title"`
	Brief       string `json:"brief"`
	ItemTypeID  int    `json:"item_type_id,omitempty"`
	ParentID    int    `json:"parent_id,omitempty"`
}

// PostRequest is a human message; To optionally limits who answers.
type PostRequest struct {
	Text string   `json:"text"`
	To   []string `json:"to"`
}

const maxStories = 20

var negotiatorOrder = []string{"product_owner", "architect", "lead_designer"}

// Negotiators returns the negotiator roles, PO first, then Architect and
// Lead Designer, then any other negotiators in team order.
func (s *Service) Negotiators() []*roles.Profile {
	var out []*roles.Profile
	seen := map[string]bool{}
	for _, key := range negotiatorOrder {
		if p := s.role(key); p != nil && p.Negotiator {
			out = append(out, p)
			seen[key] = true
		}
	}
	for i := range s.Team {
		if p := &s.Team[i]; p.Negotiator && !seen[p.Key] {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) role(key string) *roles.Profile {
	for i := range s.Team {
		if s.Team[i].Key == key {
			return &s.Team[i]
		}
	}
	return nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func (s *Service) dial(ctx context.Context, role string) (Conn, error) {
	token, err := s.Token(ctx, role)
	if err != nil {
		return nil, err
	}
	return s.Dial(ctx, token)
}

// Workspaces lists the active shared workspaces the console's token can see.
func (s *Service) Workspaces(ctx context.Context) ([]Workspace, error) {
	c, err := s.dial(ctx, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	var out struct {
		toolError
		Workspaces []struct {
			Workspace
			Active     bool `json:"active"`
			IsPersonal bool `json:"is_personal"`
		} `json:"workspaces"`
	}
	if err := call(ctx, c, "list_workspaces", map[string]any{}, &out); err != nil {
		return nil, err
	}
	ws := []Workspace{}
	for _, w := range out.Workspaces {
		if w.Active && !w.IsPersonal {
			ws = append(ws, w.Workspace)
		}
	}
	return ws, nil
}

// Rooms lists known rooms.
func (s *Service) Rooms() []RoomView {
	rooms := s.Store.List()
	out := make([]RoomView, 0, len(rooms))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rooms {
		v := RoomView{Room: r}
		if t := s.turns[r.Key]; t != nil {
			v.Busy, v.Error = t.running, t.Error
		}
		out = append(out, v)
	}
	return out
}

// Create creates the room item and lets the negotiators open the
// discussion on the brief.
func (s *Service) Create(ctx context.Context, req CreateRequest) (Room, error) {
	req.Title = strings.TrimSpace(req.Title)
	if req.WorkspaceID <= 0 || req.Title == "" || req.ItemTypeID < 0 || req.ParentID < 0 {
		return Room{}, fmt.Errorf("%w: workspace_id and title are required", ErrInvalid)
	}
	c, err := s.dial(ctx, "")
	if err != nil {
		return Room{}, err
	}
	defer func() { _ = c.Close() }()
	args := map[string]any{"workspace_id": req.WorkspaceID, "title": req.Title, "description": strings.TrimSpace(req.Brief)}
	if req.ItemTypeID > 0 {
		args["item_type_id"] = req.ItemTypeID
	} else if id := itemTypeID(ctx, c, req.WorkspaceID, "Feature", "Epic", "Initiative"); id > 0 {
		args["item_type_id"] = id
	}
	if req.ParentID > 0 {
		args["parent_id"] = req.ParentID
	}
	var created itemOut
	if err := call(ctx, c, "create_item", args, &created); err != nil {
		return Room{}, err
	}
	if created.Key == "" {
		created.Key = fmt.Sprint(created.ID)
	}
	room := Room{Key: created.Key, ItemID: created.ID, WorkspaceID: req.WorkspaceID, Title: req.Title, Status: StatusOpen, CreatedAt: s.now()}
	if err := s.Store.Put(room); err != nil {
		return Room{}, err
	}
	s.start(room.Key, "reply", keys(s.Negotiators()), func(ctx context.Context, t *turn) error { return s.replies(ctx, room, t) })
	return room, nil
}

// Attach turns an existing Windshift item into a room.
func (s *Service) Attach(ctx context.Context, key string) (Room, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Room{}, fmt.Errorf("%w: item key is required", ErrInvalid)
	}
	if r, ok := s.Store.Get(key); ok {
		return r, nil
	}
	c, err := s.dial(ctx, "")
	if err != nil {
		return Room{}, err
	}
	defer func() { _ = c.Close() }()
	item, err := getItem(ctx, c, key)
	if err != nil {
		return Room{}, err
	}
	room := Room{Key: item.Key, ItemID: item.ID, WorkspaceID: item.WorkspaceID, Title: item.Title, Status: StatusOpen, CreatedAt: s.now()}
	if room.Key == "" {
		room.Key = key
	}
	return room, s.Store.Put(room)
}

// Thread loads the room's item and comments.
func (s *Service) Thread(ctx context.Context, key string) (Thread, error) {
	room, ok := s.Store.Get(key)
	if !ok {
		return Thread{}, ErrNotFound
	}
	c, err := s.dial(ctx, "")
	if err != nil {
		return Thread{}, err
	}
	defer func() { _ = c.Close() }()
	th, err := s.load(ctx, c, room)
	if err != nil {
		return Thread{}, err
	}
	s.mu.Lock()
	if t := s.turns[key]; t != nil {
		th.Phase, th.Error = t.Phase, t.Error
		if t.running {
			th.Pending = append(th.Pending, t.Pending...)
		}
	}
	s.mu.Unlock()
	return th, nil
}

func (s *Service) load(ctx context.Context, c Conn, room Room) (Thread, error) {
	item, err := getItem(ctx, c, room.Key)
	if err != nil {
		return Thread{}, err
	}
	var out struct {
		toolError
		Comments []struct {
			ID        int    `json:"id"`
			Content   string `json:"content"`
			Author    string `json:"author_name"`
			IsPrivate bool   `json:"is_private"`
			CreatedAt string `json:"created_at"`
		} `json:"comments"`
	}
	if err := call(ctx, c, "list_comments", map[string]any{"item_key": room.Key}, &out); err != nil {
		return Thread{}, err
	}
	th := Thread{Room: room, Item: item, Messages: []Message{}, Pending: []string{}}
	for _, cm := range out.Comments {
		if cm.IsPrivate {
			continue
		}
		m := parseComment(cm.Content)
		m.ID, m.Author, m.CreatedAt = cm.ID, cm.Author, cm.CreatedAt
		m.Speaker = cm.Author
		if p := s.role(m.Role); p != nil {
			m.Speaker = p.Name
		} else if m.Role != "" {
			m.Speaker = m.Role
		}
		if m.Speaker == "" {
			m.Speaker = "Unknown"
		}
		th.Messages = append(th.Messages, m)
	}
	return th, nil
}

// Post adds a human message and starts the agents' replies in the
// background. Agents answer in order (PO, Architect, Lead Designer) so each
// sees the previous replies; To or @mentions narrow who answers.
func (s *Service) Post(ctx context.Context, key string, req PostRequest) error {
	room, ok := s.Store.Get(key)
	if !ok {
		return ErrNotFound
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return fmt.Errorf("%w: message text is required", ErrInvalid)
	}
	if room.Status != StatusOpen {
		return ErrClosed
	}
	responders, err := s.responders(req.To, text)
	if err != nil {
		return err
	}
	if !s.reserve(key) {
		return ErrBusy
	}
	c, err := s.dial(ctx, "")
	if err != nil {
		s.release(key)
		return err
	}
	defer func() { _ = c.Close() }()
	if err := addComment(ctx, c, room.Key, text); err != nil {
		s.release(key)
		return err
	}
	s.run(key, "reply", keys(responders), func(ctx context.Context, t *turn) error { return s.replies(ctx, room, t) })
	return nil
}

var mentionRe = regexp.MustCompile(`@([a-z][a-z0-9_-]*)`)

func (s *Service) responders(to []string, text string) ([]*roles.Profile, error) {
	negotiators := s.Negotiators()
	byName := map[string]*roles.Profile{}
	for _, p := range negotiators {
		byName[p.Key] = p
		byName[p.BotUser] = p
	}
	if len(to) > 0 {
		var out []*roles.Profile
		for _, k := range to {
			p := byName[k]
			if p == nil {
				return nil, fmt.Errorf("%w: %q is not a negotiator", ErrInvalid, k)
			}
			out = append(out, p)
		}
		return ordered(negotiators, out), nil
	}
	var mentioned []*roles.Profile
	for _, m := range mentionRe.FindAllStringSubmatch(strings.ToLower(text), -1) {
		if p := byName[m[1]]; p != nil {
			mentioned = append(mentioned, p)
		}
	}
	if len(mentioned) > 0 {
		return ordered(negotiators, mentioned), nil
	}
	return negotiators, nil
}

func ordered(all, pick []*roles.Profile) []*roles.Profile {
	want := map[string]bool{}
	for _, p := range pick {
		want[p.Key] = true
	}
	var out []*roles.Profile
	for _, p := range all {
		if want[p.Key] {
			out = append(out, p)
		}
	}
	return out
}

// Approve asks the Product Owner for the agreed stories, creates them under
// the room item and records the decision. It runs in the background.
func (s *Service) Approve(_ context.Context, key string) error {
	room, ok := s.Store.Get(key)
	if !ok {
		return ErrNotFound
	}
	if room.Status != StatusOpen {
		return ErrClosed
	}
	po := s.role("product_owner")
	if po == nil {
		return fmt.Errorf("%w: the product_owner role is disabled", ErrInvalid)
	}
	if !s.reserve(key) {
		return ErrBusy
	}
	s.run(key, "approve", []string{po.Key}, func(ctx context.Context, _ *turn) error { return s.approve(ctx, room, po) })
	return nil
}

// Wait blocks until background turns finish (for tests and shutdown).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) reserve(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns == nil {
		s.turns = map[string]*turn{}
	}
	if t := s.turns[key]; t != nil && t.running {
		return false
	}
	s.turns[key] = &turn{running: true}
	return true
}

func (s *Service) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.turns, key)
}

func (s *Service) start(key, phase string, pending []string, fn func(context.Context, *turn) error) {
	if s.reserve(key) {
		s.run(key, phase, pending, fn)
	}
}

func (s *Service) run(key, phase string, pending []string, fn func(context.Context, *turn) error) {
	s.mu.Lock()
	t := s.turns[key]
	t.Phase, t.Pending = phase, append([]string(nil), pending...)
	s.mu.Unlock()
	timeout := s.TurnTimeout
	if timeout == 0 {
		timeout = 20 * time.Minute
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := fn(ctx, t)
		s.mu.Lock()
		t.running, t.Pending = false, nil
		if err != nil {
			t.Error = err.Error()
			slog.Warn("crew negotiate: turn failed", "room", key, "phase", phase, "error", err)
		}
		s.mu.Unlock()
	}()
}

func (s *Service) donePending(t *turn, role string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range t.Pending {
		if k == role {
			t.Pending = append(t.Pending[:i], t.Pending[i+1:]...)
			return
		}
	}
}

func (s *Service) pending(t *turn) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), t.Pending...)
}

func (s *Service) replies(ctx context.Context, room Room, t *turn) error {
	for _, key := range s.pending(t) {
		p := s.role(key)
		if err := s.reply(ctx, room, p); err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		s.donePending(t, key)
	}
	return nil
}

func (s *Service) reply(ctx context.Context, room Room, p *roles.Profile) error {
	c, err := s.dial(ctx, "")
	if err != nil {
		return err
	}
	th, err := s.load(ctx, c, room)
	_ = c.Close()
	if err != nil {
		return err
	}
	answer, err := s.Complete(ctx, p, []llm.Message{
		{Role: "system", Content: p.SystemPrompt() + "\n\n" + negotiationRules(p, s.Negotiators())},
		{Role: "user", Content: transcript(th) + "\n\nWrite your next contribution to this negotiation as the " + p.Name + "."},
	})
	if err != nil {
		return err
	}
	answer = cleanReply(answer)
	if answer == "" {
		return errors.New("the AI returned an empty reply")
	}
	rc, err := s.dial(ctx, p.Key)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return addComment(ctx, rc, room.Key, fmt.Sprintf("[crew:discussion] role=%s topic=negotiation\n\n%s", p.Key, answer))
}

type storyPlan struct {
	Summary string `json:"summary"`
	Stories []struct {
		Title              string   `json:"title"`
		Description        string   `json:"description"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
	} `json:"stories"`
}

func (s *Service) approve(ctx context.Context, room Room, po *roles.Profile) error {
	c, err := s.dial(ctx, "")
	if err != nil {
		return err
	}
	th, err := s.load(ctx, c, room)
	var childTypeID int
	childName := "Story"
	if err == nil {
		if id, name := childType(ctx, c, room.WorkspaceID, th.Item.Type, "Story", "User Story", "Epic", "Task"); id > 0 {
			childTypeID, childName = id, name
		}
	}
	_ = c.Close()
	if err != nil {
		return err
	}
	prompt := transcript(th) + "\n\nA human has approved this " + strings.ToLower(orDefault(th.Item.Type, "feature")) +
		". Produce the agreed breakdown as JSON now. Each entry in \"stories\" is created under it as an item of type " + childName + "."
	answer, err := s.Complete(ctx, po, []llm.Message{
		{Role: "system", Content: po.SystemPrompt() + "\n\n" + approvalRules},
		{Role: "user", Content: prompt},
	})
	if err != nil {
		return err
	}
	plan, err := parsePlan(answer)
	if err != nil {
		return err
	}
	pc, err := s.dial(ctx, po.Key)
	if err != nil {
		return err
	}
	defer func() { _ = pc.Close() }()
	storyType := childTypeID
	var created []string
	var lines []string
	for _, st := range plan.Stories {
		desc := strings.TrimSpace(st.Description)
		if len(st.AcceptanceCriteria) > 0 {
			desc += "\n\n## Acceptance criteria\n"
			for _, ac := range st.AcceptanceCriteria {
				desc += "\n- [ ] " + strings.TrimSpace(ac)
			}
		}
		args := map[string]any{"workspace_id": room.WorkspaceID, "title": strings.TrimSpace(st.Title), "description": strings.TrimSpace(desc), "parent_id": room.ItemID}
		if storyType > 0 {
			args["item_type_id"] = storyType
		}
		var out itemOut
		if err := call(ctx, pc, "create_item", args, &out); err != nil {
			return fmt.Errorf("create story %q: %w", st.Title, err)
		}
		created = append(created, out.Key)
		lines = append(lines, fmt.Sprintf("- %s %s", out.Key, strings.TrimSpace(st.Title)))
	}
	decision := fmt.Sprintf("[crew:decision] role=%s topic=approval\n\nApproved by a human in the Crew Console.\n\n%s\n\n**%s items created:**\n\n%s",
		po.Key, strings.TrimSpace(plan.Summary), childName, strings.Join(lines, "\n"))
	if err := addComment(ctx, pc, room.Key, decision); err != nil {
		return err
	}
	now := s.now()
	room.Status, room.ApprovedAt, room.Stories = StatusApproved, &now, created
	return s.Store.Put(room)
}

func parsePlan(answer string) (storyPlan, error) {
	var plan storyPlan
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start {
		return plan, errors.New("the Product Owner did not return a JSON story plan")
	}
	if err := json.Unmarshal([]byte(answer[start:end+1]), &plan); err != nil {
		return plan, fmt.Errorf("parse the Product Owner's story plan: %w", err)
	}
	valid := plan.Stories[:0]
	for _, st := range plan.Stories {
		if strings.TrimSpace(st.Title) != "" {
			valid = append(valid, st)
		}
	}
	plan.Stories = valid
	if len(plan.Stories) == 0 {
		return plan, errors.New("the Product Owner's story plan has no stories")
	}
	if len(plan.Stories) > maxStories {
		plan.Stories = plan.Stories[:maxStories]
	}
	return plan, nil
}

const approvalRules = `## Approval

Turn the agreed outcome of the discussion into backlog stories. Only include what the discussion agreed; leave out parked or rejected options.
Reply with ONLY a JSON object, no prose and no code fence:
{"summary": "<what was agreed, 2-4 sentences>", "stories": [{"title": "<short imperative title>", "description": "<markdown: user story and context, design/ADR notes from the Architect and Lead Designer>", "acceptance_criteria": ["<testable criterion>"]}]}
Use at most 20 stories, each small enough for one sprint.`

func negotiationRules(p *roles.Profile, team []*roles.Profile) string {
	names := make([]string, 0, len(team))
	for _, t := range team {
		names = append(names, fmt.Sprintf("%s (@%s)", t.Name, t.Key))
	}
	return fmt.Sprintf(`## Negotiation room

You are the %s in a negotiation room with human stakeholders and: %s.
The room is a Windshift feature item; the conversation is its comment thread.
- Contribute your own viewpoint (Product Owner: value, scope, priority, acceptance criteria; Architect: feasibility, risks, standards, decomposition; Lead Designer: users, flows, UX and design system).
- Build on what others said; name agreements and conflicts explicitly. Do not repeat earlier points.
- Ask the humans concrete questions when information is missing. Propose options with trade-offs rather than deciding alone.
- Be concise: at most about 250 words, Markdown allowed. Do not add a role header or signature; it is added for you.
- Nothing enters the backlog until a human approves; do not claim that items or pages were created.`, p.Name, strings.Join(names, ", "))
}

func transcript(th Thread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s %s: %s\n\n", orDefault(th.Item.Type, "Feature"), th.Item.Key, th.Item.Title)
	if d := strings.TrimSpace(th.Item.Description); d != "" {
		b.WriteString("## Brief\n\n" + d + "\n\n")
	}
	b.WriteString("## Discussion so far\n\n")
	if len(th.Messages) == 0 {
		b.WriteString("(no messages yet — open the discussion)\n")
	}
	for _, m := range th.Messages {
		who := m.Speaker + " (human)"
		if m.Role != "" {
			who = m.Speaker
		}
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", who, m.Text)
	}
	return strings.TrimSpace(b.String())
}

var headerRe = regexp.MustCompile(`^\s*\[crew:(discussion|decision|handoff)\]([^\n]*)`)

func parseComment(content string) Message {
	m := Message{Kind: "human", Text: strings.TrimSpace(content)}
	h := headerRe.FindStringSubmatch(content)
	if h == nil {
		return m
	}
	m.Kind = h[1]
	for _, f := range strings.Fields(h[2]) {
		if k, v, ok := strings.Cut(f, "="); ok {
			switch k {
			case "role", "from":
				if m.Role == "" {
					m.Role = v
				}
			case "topic":
				m.Topic = v
			}
		}
	}
	m.Text = strings.TrimSpace(content[len(h[0]):])
	return m
}

func cleanReply(s string) string {
	s = strings.TrimSpace(s)
	if h := headerRe.FindString(s); h != "" {
		s = strings.TrimSpace(s[len(h):])
	}
	return s
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func keys(ps []*roles.Profile) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Key)
	}
	return out
}

// toolError catches the {"error": "..."} results Windshift tools return.
type toolError struct {
	Error string `json:"error"`
}

func (e *toolError) err() string { return e.Error }

type errorer interface{ err() string }

func call(ctx context.Context, c Conn, name string, args any, out errorer) error {
	if err := c.Call(ctx, name, args, out); err != nil {
		return err
	}
	if msg := out.err(); msg != "" {
		return fmt.Errorf("%s: %s", name, msg)
	}
	return nil
}

type itemOut struct {
	toolError
	Item
}

func getItem(ctx context.Context, c Conn, key string) (Item, error) {
	var out itemOut
	if err := call(ctx, c, "get_item", map[string]any{"item_key": key, "full_description": true}, &out); err != nil {
		if strings.Contains(err.Error(), "not found") {
			return Item{}, fmt.Errorf("%w: %s", ErrNotFound, key)
		}
		return Item{}, err
	}
	return out.Item, nil
}

func addComment(ctx context.Context, c Conn, key, content string) error {
	var out toolError
	return call(ctx, c, "add_comment", map[string]any{"item_key": key, "content": content}, &out)
}

// itemTypeID returns the first item type matching names (case-insensitive),
// or 0 to use the workspace default.
func itemTypeID(ctx context.Context, c Conn, workspaceID int, names ...string) int {
	types, err := listTypes(ctx, c, workspaceID)
	if err != nil {
		return 0
	}
	for _, n := range names {
		for _, t := range types {
			if strings.EqualFold(t.Name, n) {
				return t.ID
			}
		}
	}
	return 0
}

type itemType struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"hierarchy_level"`
}

func listTypes(ctx context.Context, c Conn, workspaceID int) ([]itemType, error) {
	var out struct {
		toolError
		ItemTypes []itemType `json:"item_types"`
	}
	if err := call(ctx, c, "list_item_types", map[string]any{"workspace_id": workspaceID}, &out); err != nil {
		return nil, err
	}
	return out.ItemTypes, nil
}

// childType picks the item type for the children of an item of type
// parentType: the next hierarchy level down (an Initiative gets Epics, an
// Epic gets Stories or Tasks), preferring the names in prefer. It falls back
// to the first of prefer that exists, or the workspace default (ID 0).
func childType(ctx context.Context, c Conn, workspaceID int, parentType string, prefer ...string) (id int, name string) {
	types, err := listTypes(ctx, c, workspaceID)
	if err != nil {
		return 0, ""
	}
	level := -2
	for _, t := range types {
		if strings.EqualFold(t.Name, parentType) {
			level = t.Level
		}
	}
	var next []itemType
	if level >= 0 {
		for _, t := range types {
			if t.Level == level+1 {
				next = append(next, t)
			}
		}
	}
	if len(next) == 0 {
		next = types
	}
	for _, n := range prefer {
		for _, t := range next {
			if strings.EqualFold(t.Name, n) {
				return t.ID, t.Name
			}
		}
	}
	if level >= 0 && len(next) > 0 && len(next) < len(types) {
		return next[0].ID, next[0].Name
	}
	return 0, ""
}

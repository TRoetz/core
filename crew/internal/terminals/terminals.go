// Package terminals runs crew member sessions through harness adaptors and
// fans their events out to Console viewers (and the `crew agent` CLI).
package terminals

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"windshift/crew/internal/harness"
	"windshift/crew/internal/skills"
	"windshift/crew/roles"
)

// maxBuffered caps the replay buffer (bytes of event text).
const maxBuffered = 2 << 20

// ErrNotFound is returned for unknown terminal ids.
var ErrNotFound = errors.New("terminal not found")

// Info describes a terminal.
type Info struct {
	ID        string             `json:"id"`
	Role      string             `json:"role"`
	Name      string             `json:"name"`
	Adapter   string             `json:"adapter"`
	Model     string             `json:"model,omitempty"`
	Workspace string             `json:"workspace,omitempty"`
	WorkDir   string             `json:"work_dir"`
	Status    string             `json:"status"`
	StartedAt time.Time          `json:"started_at"`
	Pending   []*harness.Request `json:"pending"`
	Viewers   int                `json:"viewers"`
	Exit      string             `json:"exit,omitempty"`
	Skills    []string           `json:"skills"`
}

// StartRequest opens a terminal for a crew member.
type StartRequest struct {
	Role string `json:"role"`
	// Workspace is the Windshift workspace key the member works on (optional).
	Workspace string `json:"workspace,omitempty"`
	// Dir is the working directory; empty uses the workspace's project path
	// or the member's crew-managed folder.
	Dir string `json:"dir,omitempty"`
}

// Manager owns the running terminals.
type Manager struct {
	Resolver *harness.Resolver
	Skills   *skills.Catalog
	// StateRoot holds per-member folders (<root>/<role>/...).
	StateRoot string
	// WorkRoots are extra directories terminals may start in.
	WorkRoots []string
	// ProjectDir maps a workspace key to its local checkout ("" = none).
	ProjectDir func(workspace string) string
	// Bridge returns the Windshift host-tool bridge for a role (nil = none).
	Bridge func(role string) *harness.Bridge

	mu    sync.Mutex
	terms map[string]*terminal
}

type terminal struct {
	info    Info
	session harness.Session
	bridge  *harness.Bridge
	policy  string

	mu      sync.Mutex
	events  []harness.Event
	size    int
	subs    map[chan harness.Event]struct{}
	pending map[string]*harness.Request
	done    chan struct{}
}

// Start resolves the member's configuration, prepares its folder and skills
// and starts a harness session.
func (m *Manager) Start(ctx context.Context, req StartRequest) (Info, error) {
	member, err := m.Resolver.Member(req.Role)
	if err != nil {
		return Info{}, err
	}
	if member.Problem != "" {
		return Info{}, fmt.Errorf("%s cannot start: %s", member.Name, member.Problem)
	}
	profile, _ := m.Resolver.Profile(req.Role)
	if n := m.running(req.Role); n >= max(profile.Instances, 1) {
		return Info{}, fmt.Errorf("%s already has %d running terminal(s) (instances: %d)", member.Name, n, profile.Instances)
	}
	adapter, ok := m.Resolver.Adapters.Get(member.Harness.Adapter)
	if !ok {
		return Info{}, fmt.Errorf("adapter %q is not available", member.Harness.Adapter)
	}
	stateDir := filepath.Join(m.StateRoot, req.Role)
	workDir, err := m.workDir(req, stateDir)
	if err != nil {
		return Info{}, err
	}
	skillsDir := filepath.Join(stateDir, "skills")
	if m.Skills != nil {
		if err := m.Skills.Materialize(skillsDir, member.Skills); err != nil {
			return Info{}, err
		}
	}
	id := newID()
	spec := &harness.Spec{
		Role: req.Role, Name: member.Name, Harness: member.Harness, Skills: member.Skills, SkillsDir: skillsDir,
		WorkDir: workDir, StateDir: filepath.Join(stateDir, "sessions", id),
		SystemPrompt: systemPrompt(profile, req.Workspace),
		SessionName:  "crew " + member.Name + workspaceSuffix(req.Workspace),
	}
	var notices []string
	var bridge *harness.Bridge
	if m.Bridge != nil {
		bridge = m.Bridge(req.Role)
	}
	if bridge != nil {
		tools, err := bridge.Tools(ctx)
		if err != nil {
			notices = append(notices, "Windshift tools unavailable: "+err.Error())
		} else {
			spec.HostTools = tools
			spec.CallTool = bridge.Call
		}
	}
	sess, err := adapter.Start(ctx, spec)
	if err != nil {
		if bridge != nil {
			_ = bridge.Close()
		}
		return Info{}, err
	}
	t := &terminal{
		info: Info{
			ID: id, Role: req.Role, Name: member.Name, Adapter: adapter.Name(), Model: member.Harness.Model,
			Workspace: req.Workspace, WorkDir: workDir, Status: "starting", StartedAt: time.Now().UTC(), Skills: member.Skills,
		},
		session: sess, bridge: bridge, policy: member.Harness.Unattended,
		subs: map[chan harness.Event]struct{}{}, pending: map[string]*harness.Request{}, done: make(chan struct{}),
	}
	for _, n := range notices {
		t.record(harness.Event{Type: harness.EventNotice, Status: "warning", Text: n, Time: time.Now().UTC()})
	}
	m.mu.Lock()
	if m.terms == nil {
		m.terms = map[string]*terminal{}
	}
	m.terms[id] = t
	m.mu.Unlock()
	go t.pump() //nolint:gosec // the session outlives the request that started it
	return t.snapshot(), nil
}

func (m *Manager) running(role string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, t := range m.terms {
		if t.info.Role == role && !t.exited() {
			n++
		}
	}
	return n
}

// workDir picks and validates the terminal's working directory.
func (m *Manager) workDir(req StartRequest, stateDir string) (string, error) {
	dir := strings.TrimSpace(req.Dir)
	if dir == "" && req.Workspace != "" && m.ProjectDir != nil {
		dir = m.ProjectDir(req.Workspace)
	}
	if dir == "" {
		dir = filepath.Join(stateDir, "work")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("working directory %s: %w", dir, err)
	}
	if st, err := os.Stat(resolved); err != nil || !st.IsDir() {
		return "", fmt.Errorf("working directory %s is not a directory", dir)
	}
	roots := append([]string{m.StateRoot}, m.WorkRoots...)
	for _, root := range roots {
		if root == "" {
			continue
		}
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			r = rr
		}
		if within(r, resolved) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("working directory %s is outside the allowed work roots (governance.work_roots and project paths)", dir)
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func systemPrompt(p *roles.Profile, workspace string) string {
	var b strings.Builder
	b.WriteString(p.SystemPrompt())
	b.WriteString("\n\n## Working in this terminal\n\n")
	b.WriteString("You run as the crew member **" + p.Name + "** in a harness terminal watched by humans. ")
	b.WriteString("Windshift is available through the `" + harness.HostToolPrefix + "*` tools, which act as your own Windshift user. ")
	b.WriteString("Record discussion in item comments and designs in pages as the team protocol requires. ")
	b.WriteString("Use your skills when they apply. Ask the human when you need a decision you are not allowed to make.\n")
	if workspace != "" {
		b.WriteString("\nYou are working on the Windshift workspace `" + workspace + "`.\n")
	}
	return b.String()
}

func workspaceSuffix(ws string) string {
	if ws == "" {
		return ""
	}
	return " · " + ws
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// pump records events, tracks requests and applies the unattended policy.
func (t *terminal) pump() {
	for e := range t.session.Events() {
		t.record(e)
		if e.Type == harness.EventRequest && t.policy == roles.UnattendedDeny && t.viewers() == 0 {
			_ = t.session.Answer(context.Background(), harness.Answer{RequestID: e.RequestID, Canceled: true})
			t.record(harness.Event{Type: harness.EventNotice, Status: "warning", Time: time.Now().UTC(),
				Text: "Declined \"" + e.Request.Title + "\" because nobody is watching (unattended: deny)."})
		}
	}
	if t.bridge != nil {
		_ = t.bridge.Close()
	}
	close(t.done)
	t.mu.Lock()
	for ch := range t.subs {
		close(ch)
	}
	t.subs = map[chan harness.Event]struct{}{}
	t.mu.Unlock()
}

func (t *terminal) record(e harness.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch e.Type {
	case harness.EventStatus:
		t.info.Status = e.Text
	case harness.EventRequest:
		t.pending[e.RequestID] = e.Request
	case harness.EventRequestClosed:
		delete(t.pending, e.RequestID)
	case harness.EventExit:
		t.info.Status = "exited"
		t.info.Exit = e.Text
		t.pending = map[string]*harness.Request{}
	}
	// Coalesce streamed deltas so the replay buffer stays compact.
	if n := len(t.events); n > 0 && (e.Type == harness.EventText || e.Type == harness.EventThinking) && t.events[n-1].Type == e.Type {
		t.events[n-1].Text += e.Text
		t.events[n-1].Seq = e.Seq
	} else {
		t.events = append(t.events, e)
	}
	t.size += len(e.Text) + 64
	for t.size > maxBuffered && len(t.events) > 1 {
		t.size -= len(t.events[0].Text) + 64
		t.events = t.events[1:]
	}
	for ch := range t.subs {
		select {
		case ch <- e:
		default: // slow viewer: it reconnects and replays
		}
	}
}

func (t *terminal) viewers() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.subs)
}

func (t *terminal) exited() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *terminal) snapshot() Info {
	t.mu.Lock()
	defer t.mu.Unlock()
	info := t.info
	info.Viewers = len(t.subs)
	info.Pending = make([]*harness.Request, 0, len(t.pending))
	for _, r := range t.pending {
		info.Pending = append(info.Pending, r)
	}
	sort.Slice(info.Pending, func(i, j int) bool { return info.Pending[i].ID < info.Pending[j].ID })
	return info
}

func (m *Manager) get(id string) (*terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok {
		return nil, ErrNotFound
	}
	return t, nil
}

// List returns all terminals, newest first.
func (m *Manager) List() []Info {
	m.mu.Lock()
	terms := make([]*terminal, 0, len(m.terms))
	for _, t := range m.terms {
		terms = append(terms, t)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(terms))
	for _, t := range terms {
		out = append(out, t.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// Get returns one terminal.
func (m *Manager) Get(id string) (Info, error) {
	t, err := m.get(id)
	if err != nil {
		return Info{}, err
	}
	return t.snapshot(), nil
}

// Subscribe returns the buffered events and a live channel; cancel must be
// called when the viewer leaves. The channel closes when the session ends.
func (m *Manager) Subscribe(id string) (replay []harness.Event, live <-chan harness.Event, cancel func(), err error) {
	t, err := m.get(id)
	if err != nil {
		return nil, nil, nil, err
	}
	ch := make(chan harness.Event, 256)
	t.mu.Lock()
	replay = slices.Clone(t.events)
	if t.exited() {
		close(ch)
	} else {
		t.subs[ch] = struct{}{}
	}
	t.mu.Unlock()
	cancel = func() {
		t.mu.Lock()
		if _, ok := t.subs[ch]; ok {
			delete(t.subs, ch)
			close(ch)
		}
		t.mu.Unlock()
	}
	return replay, ch, cancel, nil
}

// Send delivers human input.
func (m *Manager) Send(ctx context.Context, id string, in harness.Input) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	if err := in.Validate(); err != nil {
		return err
	}
	if t.exited() {
		return errors.New("the session has ended")
	}
	return t.session.Send(ctx, in)
}

// Answer replies to a pending request.
func (m *Manager) Answer(ctx context.Context, id string, a harness.Answer) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	return t.session.Answer(ctx, a)
}

// Stop ends a session (if running) and forgets the terminal.
func (m *Manager) Stop(id string) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	if !t.exited() {
		_ = t.session.Close()
		<-t.done
	}
	m.mu.Lock()
	delete(m.terms, id)
	m.mu.Unlock()
	return nil
}

// Shutdown stops every running session.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.terms))
	for id := range m.terms {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); _ = m.Stop(id) }()
	}
	wg.Wait()
}

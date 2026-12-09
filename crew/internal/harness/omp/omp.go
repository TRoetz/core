// Package omp is the harness adaptor for omp (oh-my-pi). It runs
// `omp --mode rpc|rpc-ui` as a child process and speaks its JSON-lines RPC
// protocol: https://omp.sh/docs/rpc.
package omp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"windshift/crew/internal/harness"
	"windshift/crew/roles"
)

const (
	// Name is the adaptor name used in crew.yaml (harness.adapter).
	Name = "omp"

	readyTimeout   = 90 * time.Second
	commandTimeout = 60 * time.Second
	closeTimeout   = 15 * time.Second
	maxLine        = 2 << 20
	maxReassembled = 64 << 20
	stderrTail     = 8 << 10
)

// Adapter starts omp sessions.
type Adapter struct {
	// Command is the default executable when the member config sets none.
	Command string
	// Environ returns the parent environment (defaults to os.Environ); tests
	// override it.
	Environ func() []string
}

// New returns the omp adaptor.
func New() *Adapter { return &Adapter{Command: "omp"} }

// Name implements harness.Adapter.
func (a *Adapter) Name() string { return Name }

// Description implements harness.Adapter.
func (a *Adapter) Description() string {
	return "oh-my-pi coding agent over JSON-lines RPC (omp --mode rpc)"
}

func (a *Adapter) command(h roles.Harness) string {
	if h.Command != "" {
		return h.Command
	}
	if a.Command != "" {
		return a.Command
	}
	return "omp"
}

// Check implements harness.Adapter: the executable must be found.
func (a *Adapter) Check(h roles.Harness) error {
	if _, err := exec.LookPath(a.command(h)); err != nil {
		return fmt.Errorf("omp executable %q not found: install omp or set harness.command", a.command(h))
	}
	return nil
}

// overlay is the config.yml overlay Crew writes for one member.
type overlay struct {
	Skills struct {
		CustomDirectories []string `yaml:"customDirectories,omitempty"`
	} `yaml:"skills"`
	Tools struct {
		ApprovalMode      string            `yaml:"approvalMode,omitempty"`
		Approval          map[string]string `yaml:"approval,omitempty"`
		RestrictedFolders []string          `yaml:"restrictedFolders,omitempty"`
	} `yaml:"tools"`
	Bash *struct {
		Patterns []roles.BashRule `yaml:"patterns"`
	} `yaml:"bash,omitempty"`
}

// Args builds the omp command line and writes the overlay and system prompt
// files into spec.StateDir.
func Args(spec *harness.Spec) ([]string, error) {
	h := spec.Harness
	if err := os.MkdirAll(spec.StateDir, 0o750); err != nil {
		return nil, err
	}
	var ov overlay
	if spec.SkillsDir != "" {
		ov.Skills.CustomDirectories = []string{spec.SkillsDir}
	}
	ov.Tools.ApprovalMode = h.ApprovalMode
	ov.Tools.Approval = map[string]string{}
	// Host tools are Windshift calls already limited by the member's allow-list.
	for _, t := range spec.HostTools {
		ov.Tools.Approval[t.Name] = roles.ApprovalAllow
	}
	for k, v := range h.ToolApprovals {
		ov.Tools.Approval[k] = v
	}
	ov.Tools.RestrictedFolders = h.RestrictedFolders
	if len(h.BashRules) > 0 {
		ov.Bash = &struct {
			Patterns []roles.BashRule `yaml:"patterns"`
		}{Patterns: h.BashRules}
	}
	raw, err := yaml.Marshal(ov)
	if err != nil {
		return nil, err
	}
	overlayPath := filepath.Join(spec.StateDir, "omp-config.yml")
	if err := os.WriteFile(overlayPath, raw, 0o600); err != nil {
		return nil, err
	}
	mode := h.Mode
	if mode == "" {
		mode = roles.ModeRPCUI
	}
	args := []string{"--mode", mode, "--config", overlayPath, "--no-title"}
	if spec.WorkDir != "" {
		args = append(args, "--cwd", spec.WorkDir)
	}
	if h.ApprovalMode != "" {
		args = append(args, "--approval-mode", h.ApprovalMode)
	}
	if h.Model != "" {
		args = append(args, "--model", h.Model)
	}
	if h.Thinking != "" {
		args = append(args, "--thinking", h.Thinking)
	}
	if len(spec.Skills) > 0 {
		args = append(args, "--skills", strings.Join(spec.Skills, ","))
	} else {
		args = append(args, "--no-skills")
	}
	if len(h.Tools) > 0 {
		args = append(args, "--tools", strings.Join(h.Tools, ","))
	}
	if h.MaxCostUSD > 0 {
		args = append(args, "--max-cost", strconv.FormatFloat(h.MaxCostUSD, 'f', -1, 64))
	}
	if h.MaxTime != "" {
		args = append(args, "--max-time", h.MaxTime)
	}
	if strings.TrimSpace(spec.SystemPrompt) != "" {
		promptPath := filepath.Join(spec.StateDir, "system-prompt.md")
		if err := os.WriteFile(promptPath, []byte(spec.SystemPrompt), 0o600); err != nil {
			return nil, err
		}
		args = append(args, "--append-system-prompt", promptPath)
	}
	if h.PersistSession != nil && *h.PersistSession {
		args = append(args, "--session-dir", filepath.Join(spec.StateDir, "sessions"))
	} else {
		args = append(args, "--no-session")
	}
	return args, nil
}

// ScrubEnv drops Crew's own settings and Windshift tokens (CREW_*) from the
// environment passed to the agent.
func ScrubEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(key), "CREW_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Start implements harness.Adapter.
func (a *Adapter) Start(ctx context.Context, spec *harness.Spec) (harness.Session, error) {
	if err := a.Check(spec.Harness); err != nil {
		return nil, err
	}
	args, err := Args(spec)
	if err != nil {
		return nil, fmt.Errorf("prepare omp: %w", err)
	}
	cmd := exec.Command(a.command(spec.Harness), args...) //nolint:gosec // executable comes from crew.yaml, not the Console
	if spec.WorkDir != "" {
		cmd.Dir = spec.WorkDir
	}
	environ := os.Environ
	if a.Environ != nil {
		environ = a.Environ
	}
	cmd.Env = ScrubEnv(environ())
	release := func() {}
	if spec.Harness.MCP != roles.MCPInherit {
		if release, err = isolateMCP(spec.WorkDir, cmd.Env); err != nil {
			return nil, fmt.Errorf("isolate MCP servers: %w", err)
		}
	}
	s, err := start(cmd, spec)
	if err != nil {
		release()
		return nil, err
	}
	go func() {
		<-s.done
		release()
	}()
	if err := s.handshake(ctx, spec); err != nil {
		_ = s.kill()
		return nil, err
	}
	return s, nil
}

type frame map[string]json.RawMessage

func (f frame) str(key string) string {
	var s string
	_ = json.Unmarshal(f[key], &s)
	return s
}

type response struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

type session struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	call   harness.ToolCaller
	events chan harness.Event
	ready  chan struct{}
	done   chan struct{}

	writeMu sync.Mutex
	seq     atomic.Int64
	nextID  atomic.Int64

	mu        sync.Mutex
	pending   map[string]chan response
	requests  map[string]*harness.Request
	toolCalls map[string]context.CancelFunc
	busy      bool
	closed    bool
	chunks    map[string]*chunkBuf
	stderr    tailBuffer
}

type chunkBuf struct {
	count, byteLength int
	parts             [][]byte
}

func start(cmd *exec.Cmd, spec *harness.Spec) (*session, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	s := &session{
		cmd: cmd, stdin: stdin, call: spec.CallTool,
		events: make(chan harness.Event, 512), ready: make(chan struct{}), done: make(chan struct{}),
		pending: map[string]chan response{}, requests: map[string]*harness.Request{},
		toolCalls: map[string]context.CancelFunc{}, chunks: map[string]*chunkBuf{},
	}
	cmd.Stderr = &s.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start omp: %w", err)
	}
	s.emit(harness.Event{Type: harness.EventStatus, Text: "starting"})
	go s.read(stdout)
	return s, nil
}

func (s *session) handshake(ctx context.Context, spec *harness.Spec) error {
	timer := time.NewTimer(readyTimeout)
	defer timer.Stop()
	select {
	case <-s.ready:
	case <-s.done:
		return fmt.Errorf("omp exited before it was ready: %s", s.stderr.String())
	case <-timer.C:
		return errors.New("omp did not become ready in time")
	case <-ctx.Done():
		return ctx.Err()
	}
	if _, err := s.command(ctx, map[string]any{"type": "negotiate_protocol", "protocolVersion": 2}); err != nil {
		s.emit(harness.Event{Type: harness.EventNotice, Status: "warning", Text: "protocol v2 unavailable: " + err.Error()})
	}
	if len(spec.HostTools) > 0 {
		if _, err := s.command(ctx, map[string]any{"type": "set_host_tools", "tools": spec.HostTools}); err != nil {
			return fmt.Errorf("register Windshift tools: %w", err)
		}
	}
	if spec.SessionName != "" {
		_, _ = s.command(ctx, map[string]any{"type": "set_session_name", "name": spec.SessionName})
	}
	s.emit(harness.Event{Type: harness.EventStatus, Text: "ready"})
	return nil
}

func (s *session) emit(e harness.Event) {
	e.Seq = s.seq.Add(1)
	e.Time = time.Now().UTC()
	select {
	case s.events <- e:
	case <-s.done:
	}
}

// Events implements harness.Session.
func (s *session) Events() <-chan harness.Event { return s.events }

func (s *session) write(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.stdin.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("write to omp: %w", err)
	}
	return nil
}

// command sends a command and waits for its response.
func (s *session) command(ctx context.Context, cmd map[string]any) (json.RawMessage, error) {
	id := "crew-" + strconv.FormatInt(s.nextID.Add(1), 10)
	cmd["id"] = id
	ch := make(chan response, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("session has ended")
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	if err := s.write(cmd); err != nil {
		return nil, err
	}
	timer := time.NewTimer(commandTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if !r.Success {
			return nil, fmt.Errorf("%v: %s", cmd["type"], r.Error)
		}
		return r.Data, nil
	case <-s.done:
		return nil, errors.New("session has ended")
	case <-timer.C:
		return nil, fmt.Errorf("%v: no response from omp", cmd["type"])
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Send implements harness.Session.
func (s *session) Send(ctx context.Context, in harness.Input) error {
	if err := in.Validate(); err != nil {
		return err
	}
	s.emit(harness.Event{Type: harness.EventInput, Status: in.Kind, Text: in.Text})
	switch in.Kind {
	case harness.InputAbort:
		_, err := s.command(ctx, map[string]any{"type": "abort"})
		return err
	case harness.InputSteer:
		_, err := s.command(ctx, map[string]any{"type": "steer", "message": in.Text})
		return err
	case harness.InputFollowUp:
		_, err := s.command(ctx, map[string]any{"type": "follow_up", "message": in.Text})
		return err
	}
	cmd := map[string]any{"type": "prompt", "message": in.Text}
	s.mu.Lock()
	if s.busy {
		// omp rejects a plain prompt while a turn runs.
		cmd["streamingBehavior"] = "followUp"
	}
	s.busy = true
	s.mu.Unlock()
	data, err := s.command(ctx, cmd)
	if err != nil {
		return err
	}
	var d struct {
		AgentInvoked *bool `json:"agentInvoked"`
	}
	if len(data) > 0 && json.Unmarshal(data, &d) == nil && d.AgentInvoked != nil && !*d.AgentInvoked {
		s.setBusy(false)
		s.emit(harness.Event{Type: harness.EventResult, Status: "completed"})
	}
	return nil
}

func (s *session) setBusy(v bool) {
	s.mu.Lock()
	s.busy = v
	s.mu.Unlock()
}

// Answer implements harness.Session.
func (s *session) Answer(_ context.Context, a harness.Answer) error {
	s.mu.Lock()
	req, ok := s.requests[a.RequestID]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("no open request %q", a.RequestID)
	}
	if err := a.Validate(req); err != nil {
		return err
	}
	reply := map[string]any{"type": "extension_ui_response", "id": a.RequestID}
	switch {
	case a.Canceled:
		reply["cancelled"] = true
	case req.Kind == harness.RequestConfirm:
		reply["confirmed"] = *a.Confirmed
	case req.Kind == harness.RequestForm:
		data := map[string]any{}
		for k, v := range a.Data {
			data[k] = v
		}
		reply["data"] = data
	default:
		reply["value"] = a.Value
	}
	if err := s.write(reply); err != nil {
		return err
	}
	s.closeRequest(a.RequestID)
	return nil
}

func (s *session) closeRequest(id string) {
	s.mu.Lock()
	_, ok := s.requests[id]
	delete(s.requests, id)
	s.mu.Unlock()
	if ok {
		s.emit(harness.Event{Type: harness.EventRequestClosed, RequestID: id})
	}
}

// Close implements harness.Session: close stdin and wait for omp to exit.
func (s *session) Close() error {
	s.writeMu.Lock()
	_ = s.stdin.Close()
	s.writeMu.Unlock()
	select {
	case <-s.done:
		return nil
	case <-time.After(closeTimeout):
		return s.kill()
	}
}

func (s *session) kill() error {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	<-s.done
	return nil
}

func (s *session) read(stdout io.Reader) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		s.handleLine(line)
	}
	reason := "exited"
	if err := sc.Err(); err != nil {
		reason = "output error: " + err.Error()
	}
	_ = s.cmd.Wait()
	if s.cmd.ProcessState != nil && !s.cmd.ProcessState.Success() {
		reason = fmt.Sprintf("exited with %s", s.cmd.ProcessState)
		if tail := strings.TrimSpace(s.stderr.String()); tail != "" {
			reason += ": " + lastLines(tail, 5)
		}
	}
	s.mu.Lock()
	s.closed = true
	for _, cancel := range s.toolCalls {
		cancel()
	}
	s.requests = map[string]*harness.Request{}
	s.mu.Unlock()
	e := harness.Event{Type: harness.EventExit, Text: reason, Seq: s.seq.Add(1), Time: time.Now().UTC()}
	s.events <- e
	close(s.done)
	close(s.events)
}

func (s *session) handleLine(line []byte) {
	var f frame
	if err := json.Unmarshal(line, &f); err != nil {
		return
	}
	if f.str("type") == "rpc_chunk" {
		if whole := s.chunk(f); whole != nil {
			s.handleLine(whole)
		}
		return
	}
	s.handle(f)
}

func (s *session) chunk(f frame) []byte {
	var c struct {
		ChunkID    string `json:"chunkId"`
		Index      int    `json:"index"`
		Count      int    `json:"count"`
		ByteLength int    `json:"byteLength"`
		Data       string `json:"data"`
	}
	raw, _ := json.Marshal(f)
	if json.Unmarshal(raw, &c) != nil || c.Count <= 0 || c.ByteLength > maxReassembled {
		return nil
	}
	part, err := base64.StdEncoding.DecodeString(c.Data)
	if err != nil {
		delete(s.chunks, c.ChunkID)
		return nil
	}
	b := s.chunks[c.ChunkID]
	if b == nil {
		b = &chunkBuf{count: c.Count, byteLength: c.ByteLength}
		s.chunks[c.ChunkID] = b
	}
	if c.Index != len(b.parts) {
		delete(s.chunks, c.ChunkID)
		return nil
	}
	b.parts = append(b.parts, part)
	if len(b.parts) < b.count {
		return nil
	}
	delete(s.chunks, c.ChunkID)
	whole := bytes.Join(b.parts, nil)
	if len(whole) != b.byteLength {
		return nil
	}
	return whole
}

func (s *session) handle(f frame) {
	switch f.str("type") {
	case "ready":
		select {
		case <-s.ready:
		default:
			close(s.ready)
		}
	case "response":
		var r response
		raw, _ := json.Marshal(f)
		_ = json.Unmarshal(raw, &r)
		s.mu.Lock()
		ch := s.pending[f.str("id")]
		s.mu.Unlock()
		if ch != nil {
			ch <- r
		} else if !r.Success {
			s.emit(harness.Event{Type: harness.EventNotice, Status: "error", Text: f.str("command") + ": " + r.Error})
		}
	case "message_update":
		var m struct {
			Event struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
			} `json:"assistantMessageEvent"`
		}
		raw, _ := json.Marshal(f)
		if json.Unmarshal(raw, &m) != nil || m.Event.Delta == "" {
			return
		}
		switch m.Event.Type {
		case "text_delta":
			s.emit(harness.Event{Type: harness.EventText, Text: m.Event.Delta})
		case "thinking_delta":
			s.emit(harness.Event{Type: harness.EventThinking, Text: m.Event.Delta})
		}
	case "tool_execution_start":
		s.emit(harness.Event{Type: harness.EventToolStart, Tool: f.str("toolName"), ToolCallID: f.str("toolCallId"), Text: summarize(f["args"])})
	case "tool_execution_end":
		var isErr bool
		_ = json.Unmarshal(f["isError"], &isErr)
		s.emit(harness.Event{Type: harness.EventToolEnd, Tool: f.str("toolName"), ToolCallID: f.str("toolCallId"), Text: summarize(f["result"]), IsError: isErr})
	case "agent_start":
		s.emit(harness.Event{Type: harness.EventStatus, Text: "working"})
	case "prompt_result":
		var r struct {
			Status string `json:"status"`
			Error  struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		raw, _ := json.Marshal(f)
		_ = json.Unmarshal(raw, &r)
		s.setBusy(false)
		s.emit(harness.Event{Type: harness.EventResult, Status: r.Status, Text: r.Error.Message})
	case "session_settled":
		s.emit(harness.Event{Type: harness.EventStatus, Text: "idle"})
	case "notice":
		level := f.str("level")
		if level == "" {
			level = "info"
		}
		msg := f.str("message")
		if msg == "" {
			msg = f.str("text")
		}
		s.emit(harness.Event{Type: harness.EventNotice, Status: level, Text: msg})
	case "extension_error":
		s.emit(harness.Event{Type: harness.EventNotice, Status: "error", Text: "extension error: " + f.str("error")})
	case "auto_retry_start":
		s.emit(harness.Event{Type: harness.EventNotice, Status: "info", Text: "retrying the model request"})
	case "auto_compaction_start":
		s.emit(harness.Event{Type: harness.EventNotice, Status: "info", Text: "compacting the context"})
	case "extension_ui_request":
		s.uiRequest(f)
	case "host_tool_call":
		s.hostToolCall(f)
	case "host_tool_cancel":
		s.mu.Lock()
		cancel := s.toolCalls[f.str("targetId")]
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

func (s *session) uiRequest(f frame) {
	method := f.str("method")
	id := f.str("id")
	switch method {
	case harness.RequestSelect, harness.RequestConfirm, harness.RequestInput, harness.RequestEditor, harness.RequestForm:
	case "cancel":
		s.closeRequest(f.str("targetId"))
		return
	case "notify":
		s.emit(harness.Event{Type: harness.EventNotice, Status: "info", Text: f.str("message")})
		return
	default:
		return // setStatus, setWidget, set_editor_text, open_url: informational
	}
	req := &harness.Request{ID: id, Kind: method, Title: f.str("title"), Message: f.str("message")}
	var opts []json.RawMessage
	_ = json.Unmarshal(f["options"], &opts)
	for _, o := range opts {
		var label string
		if json.Unmarshal(o, &label) != nil {
			var obj struct {
				Label string `json:"label"`
			}
			_ = json.Unmarshal(o, &obj)
			label = obj.Label
		}
		if label != "" {
			req.Options = append(req.Options, label)
		}
	}
	_ = json.Unmarshal(f["timeout"], &req.TimeoutMS)
	if method == harness.RequestForm {
		req.Fields = parseForm(f.str("html"))
	}
	lower := strings.ToLower(req.Title + " " + req.Message)
	req.Approval = method == harness.RequestSelect && (strings.Contains(lower, "approv") || strings.Contains(lower, "allow"))
	s.mu.Lock()
	s.requests[id] = req
	s.mu.Unlock()
	s.emit(harness.Event{Type: harness.EventRequest, Request: req, RequestID: id})
}

func (s *session) hostToolCall(f frame) {
	id := f.str("id")
	name := f.str("toolName")
	args := f["arguments"]
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.toolCalls[id] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.toolCalls, id)
			s.mu.Unlock()
		}()
		text, isErr := "host tools are not available", true
		if s.call != nil {
			text, isErr = s.call(ctx, name, args)
		}
		if ctx.Err() != nil {
			text, isErr = "cancelled", true
		}
		reply := map[string]any{"type": "host_tool_result", "id": id, "result": map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}}
		if isErr {
			reply["isError"] = true
		}
		_ = s.write(reply)
	}()
}

// summarize renders tool arguments or results as one short line.
func summarize(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	text := string(raw)
	if json.Unmarshal(raw, &r) == nil && len(r.Content) > 0 {
		var b strings.Builder
		for _, c := range r.Content {
			b.WriteString(c.Text)
		}
		text = b.String()
	}
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// tailBuffer keeps the last bytes of stderr for error messages.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrTail {
		t.buf = t.buf[len(t.buf)-stderrTail:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// Package harness defines swappable coding-agent harness adaptors. A crew
// member works in a terminal through a Session that an Adapter starts; the
// adaptor translates its harness's protocol (e.g. omp's JSON-lines RPC) into
// the normalized Events, Requests and Answers defined here.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"windshift/crew/roles"
)

// Event types emitted by every adaptor.
const (
	EventStatus        = "status"         // Text: starting, ready, working, idle, exited
	EventInput         = "input"          // Text: what the human sent (Kind in Status)
	EventText          = "text"           // Text: assistant output delta
	EventThinking      = "thinking"       // Text: reasoning delta
	EventToolStart     = "tool_start"     // Tool, ToolCallID, Text: arguments summary
	EventToolEnd       = "tool_end"       // Tool, ToolCallID, Text: result summary, IsError
	EventRequest       = "request"        // Request: a question that needs an answer
	EventRequestClosed = "request_closed" // RequestID: answered, cancelled or timed out
	EventNotice        = "notice"         // Text, Status: info, warning or error
	EventResult        = "result"         // Status: completed, aborted or error; Text: error
	EventExit          = "exit"           // Text: exit reason; the session is over
)

// Event is one normalized harness event.
type Event struct {
	Seq        int64     `json:"seq"`
	Time       time.Time `json:"time"`
	Type       string    `json:"type"`
	Text       string    `json:"text,omitempty"`
	Status     string    `json:"status,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	ToolCallID string    `json:"tool_call_id,omitempty"`
	IsError    bool      `json:"is_error,omitempty"`
	Request    *Request  `json:"request,omitempty"`
	RequestID  string    `json:"request_id,omitempty"`
}

// Request kinds.
const (
	RequestSelect  = "select"
	RequestConfirm = "confirm"
	RequestInput   = "input"
	RequestEditor  = "editor"
	RequestForm    = "form"
)

// Request is a question the agent (or its harness) asks the human, such as a
// tool approval or the agent's own ask tool.
type Request struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message,omitempty"`
	Options  []string `json:"options,omitempty"`
	Fields   []Field  `json:"fields,omitempty"`
	Approval bool     `json:"approval,omitempty"`
	// TimeoutMS is how long the harness waits before it gives up (0 = forever).
	TimeoutMS int `json:"timeout_ms,omitempty"`
}

// Field is one input of a form request.
type Field struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Type     string   `json:"type"` // text, textarea, select, radio, checkbox
	Options  []string `json:"options,omitempty"`
	Value    string   `json:"value,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Input kinds a human can send to a session.
const (
	InputPrompt   = "prompt"
	InputSteer    = "steer"
	InputFollowUp = "follow_up"
	InputAbort    = "abort"
)

// Input is a message (or abort) from the human.
type Input struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Validate checks the kind and that messages are not empty.
func (in Input) Validate() error {
	switch in.Kind {
	case InputAbort:
		return nil
	case InputPrompt, InputSteer, InputFollowUp:
		if in.Text == "" {
			return errors.New("text is required")
		}
		if len(in.Text) > 256<<10 {
			return errors.New("text is too long")
		}
		return nil
	}
	return fmt.Errorf("unknown input kind %q", in.Kind)
}

// Answer replies to a Request. Exactly one of Value, Confirmed, Data or
// Canceled applies, depending on the request kind.
type Answer struct {
	RequestID string            `json:"request_id"`
	Value     string            `json:"value,omitempty"`
	Confirmed *bool             `json:"confirmed,omitempty"`
	Data      map[string]string `json:"data,omitempty"`
	Canceled  bool              `json:"cancelled,omitempty"`
}

// Validate checks the answer against the request it replies to.
func (a Answer) Validate(r *Request) error {
	if a.Canceled {
		return nil
	}
	switch r.Kind {
	case RequestSelect:
		if !slices.Contains(r.Options, a.Value) {
			return fmt.Errorf("%q is not one of the options", a.Value)
		}
	case RequestConfirm:
		if a.Confirmed == nil {
			return errors.New("confirmed is required")
		}
	case RequestForm:
		for _, f := range r.Fields {
			if f.Required && a.Data[f.Name] == "" {
				return fmt.Errorf("%s is required", f.Name)
			}
		}
	}
	return nil
}

// HostTool is a tool Crew implements for the agent (e.g. a Windshift MCP
// tool proxied with the member's own token).
type HostTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCaller runs a host tool and returns its text result. isError marks a
// tool-level failure the agent should see.
type ToolCaller func(ctx context.Context, name string, args json.RawMessage) (text string, isError bool)

// Spec is everything an adaptor needs to start one member session.
type Spec struct {
	Role    string
	Name    string
	Harness roles.Harness
	Skills  []string
	// SkillsDir holds the member's materialized skills (one folder each).
	SkillsDir string
	// WorkDir is where the agent works; StateDir is Crew's per-member folder
	// (overlay config, sessions).
	WorkDir  string
	StateDir string
	// SystemPrompt is appended to the harness's own system prompt.
	SystemPrompt string
	SessionName  string
	HostTools    []HostTool
	CallTool     ToolCaller
}

// Session is a running agent session.
type Session interface {
	// Events streams normalized events and is closed when the session ends.
	Events() <-chan Event
	Send(ctx context.Context, in Input) error
	Answer(ctx context.Context, a Answer) error
	// Close ends the session gracefully and waits for it to exit.
	Close() error
}

// Adapter starts sessions for one harness.
type Adapter interface {
	Name() string
	// Description is shown in the Console.
	Description() string
	// Check reports whether the harness can run with this configuration
	// (for example that the executable exists).
	Check(h roles.Harness) error
	Start(ctx context.Context, spec *Spec) (Session, error)
}

// Registry holds the available adaptors by name.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

// NewRegistry registers the given adaptors.
func NewRegistry(adapters ...Adapter) *Registry {
	r := &Registry{adapters: map[string]Adapter{}}
	for _, a := range adapters {
		r.adapters[a.Name()] = a
	}
	return r
}

// Get returns the adaptor with the given name.
func (r *Registry) Get(name string) (Adapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[name]
	return a, ok
}

// Names lists the registered adaptors.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.adapters))
	for n := range r.adapters {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

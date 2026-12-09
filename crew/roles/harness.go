package roles

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"
)

// Approval policies for one agent tool.
const (
	ApprovalAllow  = "allow"
	ApprovalPrompt = "prompt"
	ApprovalDeny   = "deny"
)

// Harness session modes. ModeRPCUI also forwards the agent's own questions
// (its ask tool) to the terminal.
const (
	ModeRPC   = "rpc"
	ModeRPCUI = "rpc-ui"
)

// What happens to an approval or question while no human watches the terminal.
const (
	UnattendedWait = "wait"
	UnattendedDeny = "deny"
)

// External MCP server policies. MCPIsolate (the default) hides the MCP servers
// a harness would load from the user's or the project's own config, so the
// agent reaches Windshift only through Crew's governed host tools.
const (
	MCPIsolate = "isolate"
	MCPInherit = "inherit"
)

// ApprovalModes are the tool approval modes a harness understands, from the
// most to the least restrictive.
var ApprovalModes = []string{"always-ask", "always-ask-cached", "write", "yolo"}

// ThinkingLevels are the accepted harness thinking levels.
var ThinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"}

// BashRule is an ordered shell-command approval rule ("*" wildcards only).
type BashRule struct {
	Match    string `yaml:"match" json:"match"`
	Approval string `yaml:"approval" json:"approval"`
}

// Harness configures the coding-agent harness (adaptor) a crew member runs in
// when it works in a terminal. Every field is optional; layers are merged
// with Merge (profile default < crew.yaml harness < crew.yaml role < Console).
type Harness struct {
	// Adapter names the harness adaptor, e.g. "omp".
	Adapter string `yaml:"adapter,omitempty" json:"adapter,omitempty"`
	// Command is the adaptor executable. It can only be set in crew.yaml,
	// never from the Console.
	Command string `yaml:"command,omitempty" json:"command,omitempty"`
	// Mode is rpc or rpc-ui (also forwards the agent's own questions).
	Mode     string `yaml:"mode,omitempty" json:"mode,omitempty"`
	Model    string `yaml:"model,omitempty" json:"model,omitempty"`
	Thinking string `yaml:"thinking,omitempty" json:"thinking,omitempty"`
	// ApprovalMode is the default for tool calls: always-ask, always-ask-cached,
	// write or yolo.
	ApprovalMode string `yaml:"approval_mode,omitempty" json:"approval_mode,omitempty"`
	// ToolApprovals override the mode per agent tool (allow, prompt or deny).
	ToolApprovals     map[string]string `yaml:"tool_approvals,omitempty" json:"tool_approvals,omitempty"`
	BashRules         []BashRule        `yaml:"bash_rules,omitempty" json:"bash_rules,omitempty"`
	RestrictedFolders []string          `yaml:"restricted_folders,omitempty" json:"restricted_folders,omitempty"`
	// Tools limits the agent's built-in tools (empty = the harness default).
	Tools      []string `yaml:"tools,omitempty" json:"tools,omitempty"`
	MaxCostUSD float64  `yaml:"max_cost_usd,omitempty" json:"max_cost_usd,omitempty"`
	// MaxTime stops a session after this duration, e.g. "30m".
	MaxTime string `yaml:"max_time,omitempty" json:"max_time,omitempty"`
	// Unattended is wait or deny.
	Unattended string `yaml:"unattended,omitempty" json:"unattended,omitempty"`
	// PersistSession keeps the harness session on disk so it can be resumed.
	PersistSession *bool `yaml:"persist_session,omitempty" json:"persist_session,omitempty"`
	// MCP is isolate (default) or inherit: whether the agent may also load the
	// MCP servers from the user's and the project's harness config.
	MCP string `yaml:"mcp,omitempty" json:"mcp,omitempty"`
}

// DefaultHarness is the lowest configuration layer: the OMP adaptor in rpc-ui
// mode, asking before writes, waiting for a human when nobody is watching.
func DefaultHarness() Harness {
	return Harness{Adapter: "omp", Mode: ModeRPCUI, ApprovalMode: "write", Thinking: "medium", Unattended: UnattendedWait}
}

// Merge returns h with every non-empty field of o applied on top. Tool
// approvals are merged key by key; lists are replaced.
func (h Harness) Merge(o Harness) Harness {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&h.Adapter, o.Adapter)
	set(&h.Command, o.Command)
	set(&h.Mode, o.Mode)
	set(&h.Model, o.Model)
	set(&h.Thinking, o.Thinking)
	set(&h.ApprovalMode, o.ApprovalMode)
	set(&h.MaxTime, o.MaxTime)
	set(&h.Unattended, o.Unattended)
	set(&h.MCP, o.MCP)
	if len(o.ToolApprovals) > 0 {
		merged := maps.Clone(h.ToolApprovals)
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, o.ToolApprovals)
		h.ToolApprovals = merged
	}
	if o.BashRules != nil {
		h.BashRules = slices.Clone(o.BashRules)
	}
	if o.RestrictedFolders != nil {
		h.RestrictedFolders = slices.Clone(o.RestrictedFolders)
	}
	if o.Tools != nil {
		h.Tools = slices.Clone(o.Tools)
	}
	if o.MaxCostUSD > 0 {
		h.MaxCostUSD = o.MaxCostUSD
	}
	if o.PersistSession != nil {
		v := *o.PersistSession
		h.PersistSession = &v
	}
	return h
}

// Validate checks field values (not adaptor availability or governance).
func (h *Harness) Validate() error {
	var problems []string
	if h.Mode != "" && h.Mode != ModeRPC && h.Mode != ModeRPCUI {
		problems = append(problems, fmt.Sprintf("mode must be %s or %s", ModeRPC, ModeRPCUI))
	}
	if h.ApprovalMode != "" && !slices.Contains(ApprovalModes, h.ApprovalMode) {
		problems = append(problems, "approval_mode must be one of "+strings.Join(ApprovalModes, ", "))
	}
	if h.Thinking != "" && !slices.Contains(ThinkingLevels, h.Thinking) {
		problems = append(problems, "thinking must be one of "+strings.Join(ThinkingLevels, ", "))
	}
	if h.Unattended != "" && h.Unattended != UnattendedWait && h.Unattended != UnattendedDeny {
		problems = append(problems, "unattended must be wait or deny")
	}
	if h.MCP != "" && h.MCP != MCPIsolate && h.MCP != MCPInherit {
		problems = append(problems, "mcp must be isolate or inherit")
	}
	for tool, a := range h.ToolApprovals {
		if !validApproval(a) {
			problems = append(problems, fmt.Sprintf("tool_approvals.%s must be allow, prompt or deny", tool))
		}
	}
	for i, r := range h.BashRules {
		if strings.TrimSpace(r.Match) == "" || !validApproval(r.Approval) {
			problems = append(problems, fmt.Sprintf("bash_rules[%d] needs a match and allow, prompt or deny", i))
		}
	}
	if h.MaxCostUSD < 0 {
		problems = append(problems, "max_cost_usd must not be negative")
	}
	if h.MaxTime != "" {
		if d, err := time.ParseDuration(h.MaxTime); err != nil || d <= 0 {
			problems = append(problems, "max_time must be a positive duration such as 30m")
		}
	}
	for _, s := range []string{h.Model, h.Command} {
		if strings.ContainsAny(s, "\r\n\x00") {
			problems = append(problems, "model and command must be single-line")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("harness: %s", strings.Join(problems, "; "))
	}
	return nil
}

func validApproval(a string) bool {
	return a == ApprovalAllow || a == ApprovalPrompt || a == ApprovalDeny
}

// SkillsFS returns the embedded default skills: one folder per skill with a
// SKILL.md file.
func SkillsFS() fs.FS {
	sub, err := fs.Sub(files, "skills")
	if err != nil {
		panic(fmt.Sprintf("roles: embedded skills missing: %v", err))
	}
	return sub
}

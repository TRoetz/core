// Package config loads crew.yaml and merges role overrides onto the embedded
// default role profiles.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"windshift/crew/roles"
)

// Windshift locates the Windshift instance Crew works against. Crew only
// talks to it through MCP and REST.
type Windshift struct {
	URL      string `yaml:"url"`
	APIPath  string `yaml:"api_path"`
	MCPPath  string `yaml:"mcp_path"`
	TokenEnv string `yaml:"token_env"`
	Wag      Wag    `yaml:"wag"`
}

// Wag configures the Workload Authorization Grant (WAG-CONTRACT.md §5):
// when Enabled, every agent role authenticates with a Windshift-minted,
// least-privilege access token signed by crew's WiP key instead of the env
// tokens. The CREW_WAG_ENABLED environment variable overrides it (1 on,
// 0 off).
type Wag struct {
	Enabled bool `yaml:"enabled"`
}

// APIURL returns the REST base URL, e.g. https://ws.example.com/api.
func (w Windshift) APIURL() string { return strings.TrimRight(w.URL, "/") + w.APIPath }

// MCPURL returns the MCP endpoint, e.g. https://ws.example.com/mcp.
func (w Windshift) MCPURL() string { return strings.TrimRight(w.URL, "/") + w.MCPPath }

// WagIssuer returns the WiP issuer identifier for this console:
// http://localhost:<console port>/wip (WAG-CONTRACT.md §2).
func (c Config) WagIssuer() (string, error) {
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return "", fmt.Errorf("listen address %q: %w", c.Listen, err)
	}
	return "http://localhost:" + port + "/wip", nil
}

// StateDir returns crew's state directory: .crew next to crew.yaml, where
// the negotiation rooms, member overrides, agent state and the WAG signing
// key live.
func StateDir(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), ".crew")
}

// Project binds a Windshift workspace to a repository.
type Project struct {
	Key       string            `yaml:"key"`
	Workspace string            `yaml:"windshift_workspace"`
	Repo      string            `yaml:"repo"`
	Branch    string            `yaml:"default_branch"`
	Image     string            `yaml:"image"`
	Commands  map[string]string `yaml:"commands"`
	// Path is the local checkout agents work in (terminals may start there).
	Path string `yaml:"path"`
}

// RoleOverride changes selected fields of a default role profile.
type RoleOverride struct {
	Disabled  bool          `yaml:"disabled"`
	TokenEnv  string        `yaml:"token_env"`
	Instances int           `yaml:"instances"`
	WIPLimit  int           `yaml:"wip_limit"`
	Budget    *roles.Budget `yaml:"budget"`
	AI        *roles.AI     `yaml:"ai"`
	// Skills replaces the profile's skill list when set.
	Skills  []string       `yaml:"skills"`
	Harness *roles.Harness `yaml:"harness"`
}

// Skills adds team skill directories (one folder per skill with a SKILL.md)
// to the embedded defaults; a team skill replaces a built-in of the same name.
type Skills struct {
	Dirs []string `yaml:"dirs"`
}

// Governance caps what any harness layer, including Console edits, may set.
type Governance struct {
	// Adapters allowed to run (empty = every registered adaptor).
	Adapters []string `yaml:"adapters" json:"adapters,omitempty"`
	// ApprovalModes allowed (empty = all except yolo).
	ApprovalModes []string `yaml:"approval_modes" json:"approval_modes,omitempty"`
	// MaxCostUSD caps every session's max_cost_usd (0 = no cap).
	MaxCostUSD float64 `yaml:"max_cost_usd" json:"max_cost_usd,omitempty"`
	// DenyTools are agent tools that are always denied.
	DenyTools []string `yaml:"deny_tools" json:"deny_tools,omitempty"`
	// WorkRoots are extra directories terminals may start in, besides the
	// crew-managed agent folders and project paths.
	WorkRoots []string `yaml:"work_roots" json:"work_roots,omitempty"`
	// AllowMCPInherit lets members set harness.mcp: inherit, which also loads
	// the user's and the project's own MCP servers (outside Crew's allow-list).
	AllowMCPInherit bool `yaml:"allow_mcp_inherit" json:"allow_mcp_inherit,omitempty"`
}

// AllowedApprovalModes returns the approval modes governance permits.
func (g Governance) AllowedApprovalModes() []string {
	if len(g.ApprovalModes) > 0 {
		return g.ApprovalModes
	}
	return slices.DeleteFunc(slices.Clone(roles.ApprovalModes), func(m string) bool { return m == "yolo" })
}

// AIConnection mirrors a Windshift LLM connection (Admin → AI → Connections,
// table llm_connections): the same provider types from llm_providers.json and
// the same model/base_url/provider_config semantics. The API key is read from
// APIKeyEnv and never stored in crew.yaml.
//
// WindshiftConnection names a connection configured in Windshift; Crew then
// inherits its provider type and model via GET /api/llm/connections. Windshift
// never returns keys, so APIKeyEnv is still required for hosted providers.
type AIConnection struct {
	Name                string `yaml:"name" json:"name"`
	WindshiftConnection string `yaml:"windshift_connection" json:"windshift_connection,omitempty"`
	ProviderType        string `yaml:"provider_type" json:"provider_type,omitempty"`
	Model               string `yaml:"model" json:"model,omitempty"`
	BaseURL             string `yaml:"base_url" json:"base_url,omitempty"`
	ProviderConfig      string `yaml:"provider_config" json:"provider_config,omitempty"`
	APIKeyEnv           string `yaml:"api_key_env" json:"api_key_env,omitempty"`
	Default             bool   `yaml:"default" json:"default"`
	Disabled            bool   `yaml:"disabled" json:"disabled"`
}

// AI configures the LLM connections the crew can use. Roles pick one by name
// (roles.<key>.ai.connection); roles without a choice use the default.
type AI struct {
	ProvidersFile string         `yaml:"providers_file"`
	Connections   []AIConnection `yaml:"connections"`
}

// Connection returns the enabled connection with the given name; an empty
// name selects the default connection (the one marked default, or the only
// enabled one).
func (a AI) Connection(name string) (AIConnection, bool) {
	var enabled []AIConnection
	for _, c := range a.Connections {
		if !c.Disabled {
			enabled = append(enabled, c)
		}
	}
	for _, c := range enabled {
		if (name != "" && c.Name == name) || (name == "" && c.Default) {
			return c, true
		}
	}
	if name == "" && len(enabled) == 1 {
		return enabled[0], true
	}
	return AIConnection{}, false
}

// Store configures Crew's own operational database (never Windshift's).
type Store struct {
	Driver string `yaml:"driver"`
	DSN    string `yaml:"dsn"`
}

// Awp connects Crew to an AgenticWorkPlatform (AWP) instance: a governed
// agent platform (projects, work items, orchestration runs, approvals) that
// exposes its catalog over MCP. Crew syncs its projects to AWP projects and
// relays work items and run status between Windshift and AWP. Identity is
// carried in the X-Actor-Id/X-Tenant-Id headers, which AWP only accepts where
// its Auth:DevHeaders option is on (local development); production AWP uses
// Entra JWT, which this connector does not implement.
type Awp struct {
	Enabled bool   `yaml:"enabled"`
	URL     string `yaml:"url"`
	MCPPath string `yaml:"mcp_path"`
	ActorID string `yaml:"actor_id"`
	// ActorEnv optionally names an environment variable holding the actor
	// id; when set and non-empty it wins over ActorID.
	ActorEnv string `yaml:"actor_env"`
	TenantID string `yaml:"tenant_id"`
	// OrchestratorActorID names the X-Actor-Id used for orchestration calls.
	// AWP forbids the requester orchestrating their own submitted item, so
	// this must differ from ActorID; unset falls back to ActorID+"-orchestrator".
	OrchestratorActorID string `yaml:"orchestrator_actor_id"`
	// OrchestrateProfile is the agent profile crew assigns the default
	// delivery package when orchestrating pushed work items; unset means
	// "developer" (present in the synced crew catalog).
	OrchestrateProfile string `yaml:"orchestrate_agent_profile"`
}

// MCPURL returns the AWP MCP endpoint, e.g. http://127.0.0.1:5080/mcp.
func (a Awp) MCPURL() string { return strings.TrimRight(a.URL, "/") + a.MCPPath }

// Actor returns the X-Actor-Id value.
func (a Awp) Actor() string {
	if a.ActorEnv != "" {
		if v := os.Getenv(a.ActorEnv); v != "" {
			return v
		}
	}
	return a.ActorID
}

// Tenant returns the X-Tenant-Id value, defaulting to "default".
func (a Awp) Tenant() string {
	if a.TenantID == "" {
		return "default"
	}
	return a.TenantID
}

// OrchestratorActor returns the X-Actor-Id for orchestration calls: a
// distinct identity from Actor() so AWP's self-orchestration rule does not
// 403 the run.
func (a Awp) OrchestratorActor() string {
	if a.OrchestratorActorID != "" {
		return a.OrchestratorActorID
	}
	return a.Actor() + "-orchestrator"
}

// OrchestrateAgentProfile returns the agent profile for crew's default
// orchestration package, defaulting to "developer".
func (a Awp) OrchestrateAgentProfile() string {
	if a.OrchestrateProfile != "" {
		return a.OrchestrateProfile
	}
	return "developer"
}

// Config is the parsed crew.yaml.
type Config struct {
	Windshift Windshift `yaml:"windshift"`
	Awp       Awp       `yaml:"awp"`
	Listen    string    `yaml:"listen"`
	Store     Store     `yaml:"store"`
	Projects  []Project `yaml:"projects"`
	AI        AI        `yaml:"ai"`
	Knowledge Knowledge `yaml:"knowledge"`
	Skills    Skills    `yaml:"skills"`
	// Harness applies to every member, on top of the profile defaults.
	Harness    roles.Harness           `yaml:"harness"`
	Governance Governance              `yaml:"governance"`
	Roles      map[string]RoleOverride `yaml:"roles"`
}

// Knowledge selects the knowledge pack (templates and standards pages) that
// `crew pack apply` writes into Windshift. An empty Dir uses the embedded
// example pack.
type Knowledge struct {
	Dir string `yaml:"dir"`
}

// Default returns a configuration suitable for a local Windshift instance.
func Default() Config {
	return Config{
		// TokenEnv names an environment variable; it is not a credential.
		Windshift: Windshift{URL: "http://localhost:8080", APIPath: "/api", MCPPath: "/mcp", TokenEnv: "CREW_WINDSHIFT_TOKEN"}, //nolint:gosec // env var name, not a secret
		Listen:    "127.0.0.1:8090",
		Store:     Store{Driver: "sqlite", DSN: "crew.db"},
	}
}

// Load reads path; a missing file yields Default() so `crew doctor` works
// out of the box.
func Load(path string) (Config, error) {
	cfg := Default()
	raw, err := os.ReadFile(path) //nolint:gosec // operator-supplied config path
	if errors.Is(err, os.ErrNotExist) {
		cfg.applyWagEnv()
		verr := cfg.Validate()
		return cfg, verr
	}
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	cfg.applyWagEnv()
	verr := cfg.Validate()
	return cfg, verr
}

// applyWagEnv applies the CREW_WAG_ENABLED override on top of the YAML: 1
// enables the Workload Authorization Grant, 0 disables it; any other value
// leaves the configuration as written.
func (c *Config) applyWagEnv() {
	switch os.Getenv("CREW_WAG_ENABLED") {
	case "1":
		c.Windshift.Wag.Enabled = true
	case "0":
		c.Windshift.Wag.Enabled = false
	}
}

// Validate checks the configuration for obvious mistakes.
func (c *Config) Validate() error {
	u, err := url.Parse(c.Windshift.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("windshift.url must be an absolute http(s) URL, got %q", c.Windshift.URL)
	}
	if !strings.HasPrefix(c.Windshift.MCPPath, "/") || !strings.HasPrefix(c.Windshift.APIPath, "/") {
		return errors.New("windshift.api_path and windshift.mcp_path must start with /")
	}
	keys := map[string]bool{}
	for _, p := range c.Projects {
		if p.Key == "" || p.Workspace == "" || p.Repo == "" {
			return fmt.Errorf("project %q: key, windshift_workspace and repo are required", p.Key)
		}
		if keys[p.Key] {
			return fmt.Errorf("duplicate project key %q", p.Key)
		}
		keys[p.Key] = true
	}
	if err := c.validateHarness(); err != nil {
		return err
	}
	if err := c.validateAwp(); err != nil {
		return err
	}
	return c.validateAI()
}

func (c *Config) validateAwp() error {
	a := c.Awp
	if !a.Enabled {
		return nil
	}
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("awp.url must be an absolute http(s) URL, got %q", a.URL)
	}
	if !strings.HasPrefix(a.MCPPath, "/") {
		return errors.New("awp.mcp_path must start with /")
	}
	if a.Actor() == "" {
		return errors.New("awp.actor_id (or awp.actor_env naming a set variable) is required when awp is enabled")
	}
	return nil
}

func (c *Config) validateHarness() error {
	if err := c.Harness.Validate(); err != nil {
		return err
	}
	for _, m := range c.Governance.ApprovalModes {
		if !slices.Contains(roles.ApprovalModes, m) {
			return fmt.Errorf("governance.approval_modes: unknown mode %q", m)
		}
	}
	if c.Governance.MaxCostUSD < 0 {
		return errors.New("governance.max_cost_usd must not be negative")
	}
	for key, o := range c.Roles {
		if o.Harness == nil {
			continue
		}
		if err := o.Harness.Validate(); err != nil {
			return fmt.Errorf("roles.%s.%w", key, err)
		}
	}
	return nil
}

func (c *Config) validateAI() error {
	names := map[string]bool{}
	defaults := 0
	for i, conn := range c.AI.Connections {
		if conn.Name == "" {
			return fmt.Errorf("ai.connections[%d]: name is required", i)
		}
		if names[conn.Name] {
			return fmt.Errorf("ai.connections: duplicate name %q", conn.Name)
		}
		names[conn.Name] = true
		if conn.WindshiftConnection == "" && conn.ProviderType != "windshift" && (conn.ProviderType == "" || conn.Model == "") {
			return fmt.Errorf("ai.connections.%s: provider_type and model are required unless windshift_connection is set", conn.Name)
		}
		if conn.BaseURL != "" {
			if u, err := url.Parse(conn.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("ai.connections.%s: base_url must be an absolute http(s) URL", conn.Name)
			}
		}
		if conn.Default {
			if conn.Disabled {
				return fmt.Errorf("ai.connections.%s: the default connection cannot be disabled", conn.Name)
			}
			defaults++
		}
	}
	if defaults > 1 {
		return errors.New("ai.connections: at most one connection can be default")
	}
	for key, o := range c.Roles {
		if o.AI == nil || o.AI.Connection == "" {
			continue
		}
		if !names[o.AI.Connection] {
			return fmt.Errorf("roles.%s.ai.connection: unknown connection %q", key, o.AI.Connection)
		}
		if conn, _ := c.AI.connectionByName(o.AI.Connection); conn.Disabled {
			return fmt.Errorf("roles.%s.ai.connection: connection %q is disabled", key, o.AI.Connection)
		}
	}
	return nil
}

func (a AI) connectionByName(name string) (AIConnection, bool) {
	for _, c := range a.Connections {
		if c.Name == name {
			return c, true
		}
	}
	return AIConnection{}, false
}

// Team returns the enabled role profiles with overrides applied.
func (c *Config) Team() ([]roles.Profile, error) {
	defaults, err := roles.Defaults()
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(defaults))
	team := make([]roles.Profile, 0, len(defaults))
	for _, p := range defaults {
		known[p.Key] = true
		p.Harness = roles.DefaultHarness().Merge(p.Harness).Merge(c.Harness)
		o, ok := c.Roles[p.Key]
		if ok {
			if o.Disabled {
				continue
			}
			if o.TokenEnv != "" {
				p.TokenEnv = o.TokenEnv
			}
			if o.Instances > 0 {
				p.Instances = o.Instances
			}
			if o.WIPLimit > 0 {
				p.WIPLimit = o.WIPLimit
			}
			if o.Budget != nil {
				p.Budget = *o.Budget
			}
			if o.AI != nil {
				if o.AI.Connection != "" {
					p.AI.Connection = o.AI.Connection
				}
				if o.AI.Model != "" {
					p.AI.Model = o.AI.Model
				}
				if o.AI.ProviderConfig != "" {
					p.AI.ProviderConfig = o.AI.ProviderConfig
				}
			}
			if o.Skills != nil {
				p.Skills = slices.Clone(o.Skills)
			}
			if o.Harness != nil {
				p.Harness = p.Harness.Merge(*o.Harness)
			}
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		team = append(team, p)
	}
	for k := range c.Roles {
		if !known[k] {
			return nil, fmt.Errorf("roles.%s: unknown role", k)
		}
	}
	return team, nil
}

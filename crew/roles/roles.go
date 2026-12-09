// Package roles holds the default Windshift Crew agent role profiles and
// prompts. Profiles are embedded so the crew binary is self-contained; a
// crew.yaml may override individual fields per deployment.
package roles

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed profiles/*.yaml prompts/*.md skills
var files embed.FS

// Executor names select how a role's work is executed.
const (
	ExecutorLLMLoop   = "llm-loop"
	ExecutorCodingCLI = "coding-cli"
)

// Repository access levels granted to a role's workspace.
const (
	RepoNone   = "none"
	RepoRead   = "read"
	RepoReview = "review"
	RepoWrite  = "write"
)

// Trigger routes a Windshift event to a role. Empty fields match anything.
type Trigger struct {
	Event     string   `yaml:"event" json:"event"`
	ToStatus  string   `yaml:"to_status,omitempty" json:"to_status,omitempty"`
	ItemTypes []string `yaml:"item_types,omitempty" json:"item_types,omitempty"`
	Labels    []string `yaml:"labels,omitempty" json:"labels,omitempty"`
}

// Budget caps model spend for a role.
type Budget struct {
	DailyUSD   float64 `yaml:"daily_usd" json:"daily_usd"`
	PerItemUSD float64 `yaml:"per_item_usd" json:"per_item_usd"`
}

// Profile describes one agent role on the team.
type Profile struct {
	Key         string    `yaml:"key" json:"key"`
	Name        string    `yaml:"name" json:"name"`
	Description string    `yaml:"description" json:"description"`
	BotUser     string    `yaml:"bot_user" json:"bot_user"`
	TokenEnv    string    `yaml:"token_env" json:"token_env"`
	Executor    string    `yaml:"executor" json:"executor"`
	RepoAccess  string    `yaml:"repo_access" json:"repo_access"`
	Negotiator  bool      `yaml:"negotiator" json:"negotiator"`
	Instances   int       `yaml:"instances" json:"instances"`
	WIPLimit    int       `yaml:"wip_limit" json:"wip_limit"`
	Tools       []string  `yaml:"tools" json:"tools"`
	Triggers    []Trigger `yaml:"triggers" json:"triggers"`
	Budget      Budget    `yaml:"budget" json:"budget"`
	PromptFile  string    `yaml:"prompt" json:"-"`
	Prompt      string    `yaml:"-" json:"prompt,omitempty"`
	AI          AI        `yaml:"ai" json:"ai"`
	// Designs marks roles that produce designs (UX specs, wireframes,
	// architecture). Their output must live in Windshift pages.
	Designs bool `yaml:"designs" json:"designs"`
	// Skills names the SKILL.md playbooks the member gets in its harness.
	Skills []string `yaml:"skills" json:"skills"`
	// Harness is the profile's default harness configuration.
	Harness Harness `yaml:"harness" json:"harness"`
}

// DiscussionTools are required by every role: all discussion about work
// happens in the Windshift item's comments so it can be tracked.
var DiscussionTools = []string{"get_item", "list_comments", "add_comment"}

// DesignTools are required by roles with Designs set: designs are recorded in
// Windshift pages and linked from the item.
var DesignTools = []string{"get_page", "create_page", "update_page", "add_link"}

func missingTools(have, want []string) []string {
	set := make(map[string]bool, len(have))
	for _, t := range have {
		set[t] = true
	}
	var missing []string
	for _, w := range want {
		if !set[w] {
			missing = append(missing, w)
		}
	}
	return missing
}

// AI selects the LLM a role runs on. Connection names an entry in crew.yaml
// `ai.connections` (empty = the default connection); Model and ProviderConfig
// override the connection's values for this role only, so every role can use
// its own provider, model or tuning.
type AI struct {
	Connection     string `yaml:"connection" json:"connection,omitempty"`
	Model          string `yaml:"model" json:"model,omitempty"`
	ProviderConfig string `yaml:"provider_config" json:"provider_config,omitempty"`
}

// Validate checks structural invariants of a profile.
func (p *Profile) Validate() error {
	var problems []string
	if p.Key == "" {
		problems = append(problems, "key is required")
	}
	if p.Name == "" {
		problems = append(problems, "name is required")
	}
	if p.BotUser == "" {
		problems = append(problems, "bot_user is required")
	}
	if p.TokenEnv == "" {
		problems = append(problems, "token_env is required")
	}
	switch p.Executor {
	case ExecutorLLMLoop, ExecutorCodingCLI:
	default:
		problems = append(problems, fmt.Sprintf("unknown executor %q", p.Executor))
	}
	switch p.RepoAccess {
	case RepoNone, RepoRead, RepoReview, RepoWrite:
	default:
		problems = append(problems, fmt.Sprintf("unknown repo_access %q", p.RepoAccess))
	}
	if p.RepoAccess == RepoWrite && p.Executor != ExecutorCodingCLI {
		problems = append(problems, "repo_access write requires the coding-cli executor")
	}
	if p.Instances < 1 {
		problems = append(problems, "instances must be >= 1")
	}
	if p.WIPLimit < 1 {
		problems = append(problems, "wip_limit must be >= 1")
	}
	if len(p.Tools) == 0 {
		problems = append(problems, "at least one tool is required")
	}
	if missing := missingTools(p.Tools, DiscussionTools); len(missing) > 0 {
		problems = append(problems, "every role discusses work in item comments; missing tools: "+strings.Join(missing, ", "))
	}
	if p.Designs {
		if missing := missingTools(p.Tools, DesignTools); len(missing) > 0 {
			problems = append(problems, "design roles record designs in Windshift pages; missing tools: "+strings.Join(missing, ", "))
		}
	}
	seen := make(map[string]bool, len(p.Tools))
	for _, t := range p.Tools {
		if seen[t] {
			problems = append(problems, fmt.Sprintf("duplicate tool %q", t))
		}
		seen[t] = true
	}
	if err := p.Harness.Validate(); err != nil {
		problems = append(problems, err.Error())
	}
	seenSkill := make(map[string]bool, len(p.Skills))
	for _, s := range p.Skills {
		if seenSkill[s] {
			problems = append(problems, fmt.Sprintf("duplicate skill %q", s))
		}
		seenSkill[s] = true
	}
	if strings.TrimSpace(p.Prompt) == "" {
		problems = append(problems, "prompt is empty")
	}
	if len(problems) > 0 {
		return fmt.Errorf("role %q: %s", p.Key, strings.Join(problems, "; "))
	}
	return nil
}

// Defaults loads and validates the embedded default profiles, sorted by key.
func Defaults() ([]Profile, error) {
	entries, err := fs.Glob(files, "profiles/*.yaml")
	if err != nil {
		return nil, err
	}
	out := make([]Profile, 0, len(entries))
	keys := make(map[string]bool, len(entries))
	for _, name := range entries {
		p, err := parse(name)
		if err != nil {
			return nil, err
		}
		if keys[p.Key] {
			return nil, fmt.Errorf("duplicate role key %q", p.Key)
		}
		keys[p.Key] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// TeamProtocol returns the shared instructions prepended to every role prompt.
func TeamProtocol() string {
	b, err := files.ReadFile("prompts/team_protocol.md")
	if err != nil {
		panic(fmt.Sprintf("roles: embedded team protocol missing: %v", err))
	}
	return string(b)
}

// SystemPrompt combines the team protocol with the role prompt.
func (p *Profile) SystemPrompt() string {
	return TeamProtocol() + "\n\n" + p.Prompt
}

func parse(name string) (Profile, error) {
	raw, err := files.ReadFile(name)
	if err != nil {
		return Profile{}, err
	}
	var p Profile
	if err := yaml.Unmarshal(raw, &p); err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	if p.PromptFile == "" {
		return Profile{}, fmt.Errorf("%s: prompt is required", name)
	}
	prompt, err := files.ReadFile(path.Join("prompts", path.Base(p.PromptFile)))
	if err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	p.Prompt = string(prompt)
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

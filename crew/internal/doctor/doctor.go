// Package doctor implements `crew doctor`: connectivity, version and
// per-role MCP tool coverage checks against a Windshift instance.
package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"windshift/crew/internal/ai"
	"windshift/crew/internal/awp"
	"windshift/crew/internal/config"
	"windshift/crew/internal/mcpclient"
	"windshift/crew/roles"
)

// Status of a single check.
type Status string

const (
	OK   Status = "ok"
	Warn Status = "warn"
	Fail Status = "fail"
)

// Check is one line of the doctor report.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
}

// ToolLister is the part of the MCP client doctor needs.
type ToolLister interface {
	ListTools(ctx context.Context) ([]mcpclient.Tool, error)
	Close() error
}

// Doctor runs checks. Zero-value fields fall back to real implementations.
type Doctor struct {
	HTTPClient *http.Client
	Dial       func(ctx context.Context, endpoint, token string) (ToolLister, error)
	Getenv     func(string) string
	AI         *ai.Resolver
	// DialAWP connects to an AgenticWorkPlatform MCP endpoint (identity via
	// X-Actor-Id/X-Tenant-Id headers).
	DialAWP func(ctx context.Context, endpoint, actor, tenant string) (ToolLister, error)
	// WindshiftToken returns the bearer for Windshift checks for a role key
	// ("" = the console's identity) when the Workload Authorization Grant is
	// enabled (WAG-CONTRACT.md §5); nil reads the env tokens.
	WindshiftToken func(ctx context.Context, role string) (string, error)
}

func (d *Doctor) defaults() {
	if d.HTTPClient == nil {
		d.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if d.Dial == nil {
		d.Dial = func(ctx context.Context, endpoint, token string) (ToolLister, error) {
			return mcpclient.Dial(ctx, endpoint, token)
		}
	}
	if d.DialAWP == nil {
		d.DialAWP = func(ctx context.Context, endpoint, actor, tenant string) (ToolLister, error) {
			return awp.Dial(ctx, endpoint, actor, tenant)
		}
	}
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
}

// Run executes all checks and returns the report.
func (d *Doctor) Run(ctx context.Context, cfg *config.Config) []Check {
	d.defaults()
	team, err := cfg.Team()
	if err != nil {
		return []Check{{"config", Fail, err.Error()}}
	}
	checks := []Check{
		{"config", OK, fmt.Sprintf("%d roles enabled, %d projects", len(team), len(cfg.Projects))},
		d.checkVersion(ctx, cfg),
	}

	toolCache := map[string][]mcpclient.Tool{}
	listTools := func(token string) ([]mcpclient.Tool, error) {
		if tools, ok := toolCache[token]; ok {
			return tools, nil
		}
		c, err := d.Dial(ctx, cfg.Windshift.MCPURL(), token)
		if err != nil {
			return nil, err
		}
		defer func() { _ = c.Close() }()
		tools, err := c.ListTools(ctx)
		if err == nil {
			toolCache[token] = tools
		}
		return tools, err
	}

	if d.WindshiftToken != nil {
		token, err := d.WindshiftToken(ctx, "")
		switch {
		case err != nil:
			checks = append(checks, Check{"mcp", Fail, err.Error()})
		default:
			if tools, terr := listTools(token); terr != nil {
				checks = append(checks, Check{"mcp", Fail, terr.Error()})
			} else {
				checks = append(checks, Check{"mcp", OK, fmt.Sprintf("%d tools available at %s", len(tools), cfg.Windshift.MCPURL())})
			}
		}
	} else if token := d.Getenv(cfg.Windshift.TokenEnv); token == "" {
		checks = append(checks, Check{"mcp", Warn, fmt.Sprintf("%s is not set; skipping shared MCP check", cfg.Windshift.TokenEnv)})
	} else if tools, err := listTools(token); err != nil {
		checks = append(checks, Check{"mcp", Fail, err.Error()})
	} else {
		checks = append(checks, Check{"mcp", OK, fmt.Sprintf("%d tools available at %s", len(tools), cfg.Windshift.MCPURL())})
	}

	checks = append(checks, d.checkAWP(ctx, cfg))

	for i := range team {
		checks = append(checks, d.checkRole(ctx, &team[i], listTools))
	}
	return append(checks, d.checkAI(ctx, cfg, team)...)
}

// checkAWP reports AWP connectivity when the integration is enabled.
func (d *Doctor) checkAWP(ctx context.Context, cfg *config.Config) Check {
	if !cfg.Awp.Enabled {
		return Check{"awp", OK, "not configured (awp.enabled: false)"}
	}
	if d.DialAWP == nil {
		return Check{"awp", Fail, "no AWP dialer configured"}
	}
	c, err := d.DialAWP(ctx, cfg.Awp.MCPURL(), cfg.Awp.Actor(), cfg.Awp.Tenant())
	if err != nil {
		return Check{"awp", Fail, err.Error()}
	}
	defer func() { _ = c.Close() }()
	tools, err := c.ListTools(ctx)
	if err != nil {
		return Check{"awp", Fail, err.Error()}
	}
	return Check{"awp", OK, fmt.Sprintf("%d tools available at %s (actor %s, tenant %s)", len(tools), cfg.Awp.MCPURL(), cfg.Awp.Actor(), cfg.Awp.Tenant())}
}

// checkAI reports, per role, which connection/provider/model it resolves to
// and whether the API key is available.
func (d *Doctor) checkAI(ctx context.Context, cfg *config.Config, team []roles.Profile) []Check {
	if len(cfg.AI.Connections) == 0 {
		return []Check{{"ai", OK, "no ai.connections: all roles use Windshift's own AI (POST /rest/api/v1/ai/chat, needs token scope ai:chat)"}}
	}
	r := d.AI
	if r == nil {
		r = &ai.Resolver{Config: cfg, Getenv: d.Getenv, HTTPClient: d.HTTPClient, WindshiftToken: d.WindshiftToken}
	}
	bindings := r.Resolve(ctx, team)
	checks := make([]Check, 0, len(bindings))
	for i := range bindings {
		b := &bindings[i]
		name := "ai:" + b.Role
		switch {
		case b.Error != "":
			checks = append(checks, Check{name, Fail, b.Error})
		case b.KeyRequired() && b.APIKeyEnv == "":
			checks = append(checks, Check{name, Warn, fmt.Sprintf("connection %s has no api_key_env", b.Connection)})
		case b.KeyRequired() && !b.APIKeySet:
			checks = append(checks, Check{name, Warn, fmt.Sprintf("%s is not set (connection %s)", b.APIKeyEnv, b.Connection)})
		default:
			checks = append(checks, Check{name, OK, fmt.Sprintf("%s / %s via %s", b.ProviderType, b.Model, b.Connection)})
		}
	}
	return checks
}

func (d *Doctor) checkVersion(ctx context.Context, cfg *config.Config) Check {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.Windshift.APIURL()+"/version", http.NoBody)
	if err != nil {
		return Check{"windshift", Fail, err.Error()}
	}
	resp, err := d.HTTPClient.Do(req)
	if err != nil {
		return Check{"windshift", Fail, err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Check{"windshift", Fail, fmt.Sprintf("GET %s/version: HTTP %d", cfg.Windshift.APIURL(), resp.StatusCode)}
	}
	var v struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&v); err != nil || v.Version == "" {
		return Check{"windshift", Fail, "version endpoint did not return a Windshift version"}
	}
	return Check{"windshift", OK, fmt.Sprintf("Windshift %s (%s) at %s", v.Version, v.Commit, cfg.Windshift.URL)}
}

func (d *Doctor) checkRole(ctx context.Context, p *roles.Profile, listTools func(string) ([]mcpclient.Tool, error)) Check {
	name := "role:" + p.Key
	token := d.Getenv(p.TokenEnv)
	if d.WindshiftToken != nil {
		t, err := d.WindshiftToken(ctx, p.Key)
		if err != nil {
			return Check{name, Fail, err.Error()}
		}
		token = t
	}
	if token == "" {
		return Check{name, Warn, fmt.Sprintf("%s is not set (bot user %s)", p.TokenEnv, p.BotUser)}
	}
	tools, err := listTools(token)
	if err != nil {
		return Check{name, Fail, err.Error()}
	}
	if missing := MissingTools(p.Tools, tools); len(missing) > 0 {
		return Check{name, Fail, "tools unavailable to this token: " + strings.Join(missing, ", ")}
	}
	return Check{name, OK, fmt.Sprintf("all %d tools available", len(p.Tools))}
}

// MissingTools returns required tool names absent from available, sorted.
func MissingTools(required []string, available []mcpclient.Tool) []string {
	have := make(map[string]bool, len(available))
	for _, t := range available {
		have[t.Name] = true
	}
	var missing []string
	for _, r := range required {
		if !have[r] {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	return missing
}

// Failed reports whether any check failed.
func Failed(checks []Check) bool {
	for _, c := range checks {
		if c.Status == Fail {
			return true
		}
	}
	return false
}

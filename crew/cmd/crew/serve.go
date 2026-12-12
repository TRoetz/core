package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"windshift/crew/internal/ai"
	"windshift/crew/internal/config"
	"windshift/crew/internal/harness"
	"windshift/crew/internal/harness/omp"
	"windshift/crew/internal/mcpclient"
	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/projects"
	"windshift/crew/internal/skills"
	"windshift/crew/internal/terminals"
	"windshift/crew/roles"
	"windshift/crew/internal/wag"
	"windshift/internal/llm"
)

const negotiateMaxTokens = 1500

// defaultRoomsFile keeps negotiation rooms next to crew.yaml.
func defaultRoomsFile(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), ".crew", "rooms.json")
}

// newNegotiate builds the negotiation service. Role comments use the role's
// own token when set (CREW_TOKEN_<ROLE>), otherwise the console token. With
// the Workload Authorization Grant on (WAG-CONTRACT.md §5), every token is
// a WAG-minted access token for the role's workload identity (the console
// identity for role "") and token-endpoint errors fail closed.
func newNegotiate(cfg *config.Config, team []roles.Profile, resolver *ai.Resolver, roomsFile string, prov *wag.Provider) (*negotiate.Service, error) {
	store, err := negotiate.OpenStore(roomsFile)
	if err != nil {
		return nil, err
	}
	var tokens map[string]string
	mainToken := ""
	if prov == nil {
		tokens = map[string]string{}
		mainToken = os.Getenv(cfg.Windshift.TokenEnv)
		for i := range team {
			if t := os.Getenv(team[i].TokenEnv); team[i].TokenEnv != "" && t != "" {
				tokens[team[i].Key] = t
			}
		}
	}
	return &negotiate.Service{
		Team:  team,
		Store: store,
		Dial: func(ctx context.Context, token string) (negotiate.Conn, error) {
			return mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
		},
		Token: func(ctx context.Context, role string) (string, error) {
			if prov != nil {
				return prov.Token(ctx, role)
			}
			if t := tokens[role]; t != "" {
				return t, nil
			}
			return mainToken, nil
		},
		Complete: func(ctx context.Context, p *roles.Profile, msgs []llm.Message) (string, error) {
			return complete(ctx, resolver, p, msgs)
		},
	}, nil
}

func complete(ctx context.Context, resolver *ai.Resolver, p *roles.Profile, msgs []llm.Message) (string, error) {
	bindings := resolver.Resolve(ctx, []roles.Profile{*p})
	if len(bindings) == 0 {
		return "", errors.New("no AI binding for " + p.Key)
	}
	client, err := resolver.Client(ctx, &bindings[0])
	if err != nil {
		return "", err
	}
	ctx = llm.WithSessionID(ctx, llm.NewSessionID("crew-negotiate-"+p.Key))
	resp, err := client.Complete(ctx, llm.CompletionRequest{Model: bindings[0].Model, Messages: msgs, MaxTokens: negotiateMaxTokens})
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("the AI returned no answer")
	}
	return resp.Choices[0].Message.Content, nil
}

// newProjects builds the per-workspace view. Workspaces assigned to the
// crew in the Console are kept in projects.json next to the rooms file.
func newProjects(cfg *config.Config, team []roles.Profile, n *negotiate.Service, roomsFile string, prov *wag.Provider) (*projects.Service, error) {
	assigned, err := projects.OpenStore(filepath.Join(filepath.Dir(roomsFile), "projects.json"))
	if err != nil {
		return nil, err
	}
	svc := &projects.Service{
		Projects:     cfg.Projects,
		Team:         team,
		WindshiftURL: cfg.Windshift.URL,
		HTTP:         &http.Client{Timeout: 30 * time.Second},
		Rooms:        func() []negotiate.Room { return n.Store.List() },
		Assigned:     assigned,
	}
	if prov != nil {
		svc.Token = func(ctx context.Context) (string, error) { return prov.Token(ctx, "") }
		svc.Dial = func(ctx context.Context) (projects.Conn, error) {
			token, err := prov.Token(ctx, "")
			if err != nil {
				return nil, err
			}
			return mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
		}
		return svc, nil
	}
	token := os.Getenv(cfg.Windshift.TokenEnv)
	svc.Token = func(context.Context) (string, error) { return token, nil }
	svc.Dial = func(ctx context.Context) (projects.Conn, error) {
		return mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
	}
	return svc, nil
}

// agentHarness bundles what crew members need to run in terminals.
type agentHarness struct {
	Skills    *skills.Catalog
	Resolver  *harness.Resolver
	Terminals *terminals.Manager
}

// newAgentHarness loads the skill catalog, the registered harness adaptors
// and Console member overrides (.crew/members.json), and prepares the
// terminal manager. Agents work under .crew/agents next to crew.yaml, in a
// project path or in a governance work root. Each member reaches Windshift
// through host tools that Crew proxies with the member's own token (a WAG
// access token when the grant is enabled).
func newAgentHarness(cfg *config.Config, team []roles.Profile, stateDir string, prov *wag.Provider) (*agentHarness, error) {
	cat, err := skills.Load(cfg.Skills.Dirs)
	if err != nil {
		return nil, err
	}
	members, err := harness.OpenMembers(filepath.Join(stateDir, "members.json"))
	if err != nil {
		return nil, err
	}
	res := &harness.Resolver{
		Team: team, Members: members, Governance: cfg.Governance,
		Adapters: harness.NewRegistry(omp.New()), CheckSkills: cat.Check,
	}
	roots := slices.Clone(cfg.Governance.WorkRoots)
	paths := map[string]string{}
	for _, p := range cfg.Projects {
		if p.Path == "" {
			continue
		}
		roots = append(roots, p.Path)
		paths[p.Workspace] = p.Path
		paths[p.Key] = p.Path
	}
	mainToken := os.Getenv(cfg.Windshift.TokenEnv)
	tm := &terminals.Manager{
		Resolver: res, Skills: cat, WorkRoots: roots,
		StateRoot:  filepath.Join(stateDir, "agents"),
		ProjectDir: func(ws string) string { return paths[ws] },
		Bridge: func(role string) *harness.Bridge {
			p, ok := res.Profile(role)
			if !ok {
				return nil
			}
			if prov != nil {
				return &harness.Bridge{
					Allowed: p.Tools,
					Dial: func(ctx context.Context) (harness.MCPConn, error) {
						token, err := prov.Token(ctx, p.Key)
						if err != nil {
							return nil, err
						}
						return mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
					},
				}
			}
			token := mainToken
			if t := os.Getenv(p.TokenEnv); p.TokenEnv != "" && t != "" {
				token = t
			}
			if token == "" {
				return nil
			}
			return &harness.Bridge{
				Allowed: p.Tools,
				Dial: func(ctx context.Context) (harness.MCPConn, error) {
					return mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
				},
			}
		},
	}
	return &agentHarness{Skills: cat, Resolver: res, Terminals: tm}, nil
}

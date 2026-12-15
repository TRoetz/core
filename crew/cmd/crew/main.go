// Command crew is Windshift Crew: an AI agent team harness that uses a
// Windshift instance (over MCP/REST only) as its planning backbone.
// It ships separately from the windshift binary; see
// docs/agent-team-harness-plan.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"windshift/crew/internal/ai"
	"windshift/crew/internal/config"
	"windshift/crew/internal/console"
	"windshift/crew/internal/doctor"
	"windshift/crew/internal/knowledge"
	"windshift/crew/internal/mcpclient"
	"windshift/crew/internal/wag"
	"windshift/crew/pack"
	"windshift/crew/roles"
	"windshift/crew/web"
	"windshift/internal/version"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var cfgPath string
	root := &cobra.Command{
		Use:           "crew",
		Short:         "Windshift Crew — an AI agent team that plans and delivers work through Windshift",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.PersistentFlags().StringVarP(&cfgPath, "config", "c", "crew.yaml", "path to crew.yaml")

	load := func() (config.Config, error) { return config.Load(cfgPath) }

	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the crew version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "crew %s (%s, %s)\n", version.Version, version.Commit, version.Date)
			return err
		},
	})

	var rolesJSON bool
	rolesCmd := &cobra.Command{
		Use:   "roles",
		Short: "List the enabled agent roles",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if rolesJSON {
				return json.NewEncoder(out).Encode(team)
			}
			tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "KEY\tNAME\tEXECUTOR\tREPO\tNEGOTIATOR\tINSTANCES\tTOOLS")
			for _, p := range team {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%t\t%d\t%d\n", p.Key, p.Name, p.Executor, p.RepoAccess, p.Negotiator, p.Instances, len(p.Tools))
			}
			return tw.Flush()
		},
	}
	rolesCmd.Flags().BoolVar(&rolesJSON, "json", false, "output JSON (includes prompts)")
	root.AddCommand(rolesCmd)

	var doctorJSON bool
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check config, Windshift connectivity and per-role MCP tool access",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			d := &doctor.Doctor{}
			if prov, perr := wagForCommand(&cfg, config.StateDir(cfgPath)); perr != nil {
				return perr
			} else if prov != nil {
				d.WindshiftToken = func(ctx context.Context, role string) (string, error) {
					return prov.Token(ctx, role)
				}
			}
			checks := d.Run(ctx, &cfg)
			if err := printChecks(cmd.OutOrStdout(), checks, doctorJSON); err != nil {
				return err
			}
			if doctor.Failed(checks) {
				return errors.New("doctor found failing checks")
			}
			return nil
		},
	}
	doctorCmd.Flags().BoolVar(&doctorJSON, "json", false, "output JSON")
	root.AddCommand(doctorCmd)

	var listen, roomsFile string
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Crew Console",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			if listen != "" {
				cfg.Listen = listen
			}
			if roomsFile == "" {
				roomsFile = defaultRoomsFile(cfgPath)
			}
			// The WiP signing key exists from the first startup on, flag or
			// no flag: provisioning registers its public JWK while the Workload
			// Authorization Grant is off (WAG-CONTRACT.md §2).
			ks, err := wag.EnsureKey(filepath.Dir(roomsFile))
			if err != nil {
				return err
			}
			prov, err := wagProvider(&cfg, team, ks)
			if err != nil {
				return err
			}
			resolver := &ai.Resolver{Config: &cfg}
			if prov != nil {
				resolver.WindshiftToken = func(ctx context.Context, role string) (string, error) {
					return prov.Token(ctx, role)
				}
			}
			neg, err := newNegotiate(&cfg, team, resolver, roomsFile, prov)
			if err != nil {
				return err
			}
			proj, err := newProjects(&cfg, team, neg, roomsFile, prov)
			if err != nil {
				return err
			}
			awpSvc, err := newAwpService(&cfg, roomsFile, prov)
			if err != nil {
				return err
			}
			awpSvc.CrewProjects = crewProjectsFrom(proj)
			if awpSvc.Enabled() {
				// Best-effort: roles configured in crew are live in AWP's catalog after a
				// restart; a failure here never blocks the console (sync on demand still works).
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					if _, err := awpSvc.SyncAgents(ctx); err != nil {
						slog.Warn("awp agent sync failed; retry with 'crew awp sync-agents'", "error", err)
					} else {
						slog.Info("awp agent catalog synced")
					}
				}()
			}
			agents, err := newAgentHarness(&cfg, team, filepath.Dir(roomsFile), prov)
			if err != nil {
				return err
			}
			defer agents.Terminals.Shutdown()
			srv := &http.Server{
				Addr: cfg.Listen,
				Handler: (&console.Server{
					Team: team, Windshift: cfg.Windshift.URL, Assets: web.Dist(),
					AI:        func(ctx context.Context) ai.Overview { return resolver.Overview(ctx, team) },
					Negotiate: neg,
					Projects:  proj,
					Skills:    agents.Skills,
					Harness:   agents.Resolver,
					Terminals: agents.Terminals,
					Awp:       awpSvc,
				}).Handler(),
				ReadHeaderTimeout: 10 * time.Second,
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			errCh := make(chan error, 1)
			go func() { errCh <- srv.ListenAndServe() }()
			slog.Info("crew console listening", "addr", cfg.Listen, "windshift", cfg.Windshift.URL, "roles", len(team), "rooms", roomsFile)
			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := srv.Shutdown(shutdownCtx)
				neg.Wait()
				return err
			}
		},
	}
	serveCmd.Flags().StringVar(&listen, "listen", "", "listen address (overrides crew.yaml)")
	serveCmd.Flags().StringVar(&roomsFile, "rooms-file", "", "negotiation rooms file (default: .crew/rooms.json next to crew.yaml)")
	root.AddCommand(serveCmd)
	root.AddCommand(newAICmd(load, &cfgPath))
	root.AddCommand(newPackCmd(load, &cfgPath))
	root.AddCommand(newAgentCmd(load, &cfgPath))
	root.AddCommand(newAwpCmd(load, &cfgPath))

	root.AddCommand(newWatchCmd(func() string { return cfgPath }, load))

	return root
}

// wagProvider builds the Workload Authorization Grant token provider when
// windshift.wag.enabled is on (WAG-CONTRACT.md §5); nil otherwise. The
// console's own workload identity is the first enabled role: crew roles all
// map to the same least-privilege policy, and the console has no role of its
// own.
func wagProvider(cfg *config.Config, team []roles.Profile, ks *wag.KeyStore) (*wag.Provider, error) {
	if !cfg.Windshift.Wag.Enabled {
		return nil, nil
	}
	iss, err := cfg.WagIssuer()
	if err != nil {
		return nil, err
	}
	if len(team) == 0 {
		return nil, errors.New("windshift.wag.enabled requires at least one enabled role")
	}
	names := make(map[string]string, len(team))
	for i := range team {
		names[team[i].Key] = team[i].Name
	}
	return wag.NewProvider(iss, cfg.Windshift.URL, team[0].Key, names, ks), nil
}

// wagForCommand is wagProvider for one-shot commands: it ensures the signing
// key on demand; with the grant off it does nothing and returns nil.
func wagForCommand(cfg *config.Config, stateDir string) (*wag.Provider, error) {
	if !cfg.Windshift.Wag.Enabled {
		return nil, nil
	}
	ks, err := wag.EnsureKey(stateDir)
	if err != nil {
		return nil, err
	}
	team, err := cfg.Team()
	if err != nil {
		return nil, err
	}
	return wagProvider(cfg, team, ks)
}

func newPackCmd(load func() (config.Config, error), cfgPath *string) *cobra.Command {
	var dir string
	loadPack := func(cfg *config.Config) (*pack.Page, error) {
		if dir == "" {
			dir = cfg.Knowledge.Dir
		}
		if dir == "" {
			return pack.Default()
		}
		return pack.Load(os.DirFS(dir))
	}
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Manage the knowledge pack (templates and standards) written to Windshift pages",
	}
	cmd.PersistentFlags().StringVar(&dir, "dir", "", "pack directory (default: knowledge.dir from crew.yaml, else the built-in example pack)")

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Show the pages in the pack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			root, err := loadPack(&cfg)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			err = root.Walk(func(p *pack.Page, depth int) error {
				_, werr := fmt.Fprintf(out, "%s%s  (%s)\n", strings.Repeat("  ", depth), p.Title, p.Path)
				return werr
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "%d pages\n", root.Count())
			return err
		},
	})

	var workspace, tokenEnv string
	var parentID int
	var update, dryRun, asJSON bool
	apply := &cobra.Command{
		Use:   "apply",
		Short: "Write the pack into a Windshift workspace as pages (idempotent)",
		Long: "Creates the pack's pages in a Windshift workspace over MCP, matching existing pages by title\n" +
			"under the same parent. Existing pages are left alone unless --update is given.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			root, err := loadPack(&cfg)
			if err != nil {
				return err
			}
			if workspace == "" {
				if len(cfg.Projects) != 1 {
					return errors.New("--workspace is required unless crew.yaml has exactly one project")
				}
				workspace = cfg.Projects[0].Workspace
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Minute)
			defer cancel()
			token := ""
			prov, perr := wagForCommand(&cfg, config.StateDir(*cfgPath))
			if perr != nil {
				return perr
			}
			if prov != nil {
				if token, err = prov.Token(ctx, ""); err != nil {
					return err
				}
			} else {
				if tokenEnv == "" {
					tokenEnv = cfg.Windshift.TokenEnv
				}
				token = os.Getenv(tokenEnv)
				if token == "" {
					return fmt.Errorf("%s is not set (needs a Windshift token that can create pages in the workspace)", tokenEnv)
				}
			}
			client, err := mcpclient.Dial(ctx, cfg.Windshift.MCPURL(), token)
			if err != nil {
				return err
			}
			defer func() { _ = client.Close() }()
			opts := knowledge.Options{Workspace: workspace, Update: update, DryRun: dryRun}
			if parentID > 0 {
				opts.ParentID = &parentID
			}
			results, err := knowledge.Apply(ctx, client, root, opts)
			out := cmd.OutOrStdout()
			if asJSON {
				if jerr := json.NewEncoder(out).Encode(results); jerr != nil {
					return jerr
				}
				return err
			}
			counts := map[knowledge.Action]int{}
			for _, r := range results {
				counts[r.Action]++
				_, _ = fmt.Fprintf(out, "%-9s %s%s\n", r.Action, strings.Repeat("  ", r.Depth), r.Title)
			}
			_, _ = fmt.Fprintf(out, "%d created, %d updated, %d unchanged, %d skipped (changed; use --update), %d to create\n",
				counts[knowledge.Created], counts[knowledge.Updated], counts[knowledge.Unchanged], counts[knowledge.Skipped], counts[knowledge.Planned])
			return err
		},
	}
	apply.Flags().StringVarP(&workspace, "workspace", "w", "", "Windshift workspace key or ID (default: the only project's workspace)")
	apply.Flags().StringVar(&tokenEnv, "token-env", "", "env var with the Windshift token (default: windshift.token_env)")
	apply.Flags().IntVar(&parentID, "parent-id", 0, "place the pack under an existing page")
	apply.Flags().BoolVar(&update, "update", false, "overwrite existing pages whose content differs")
	apply.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change without writing")
	apply.Flags().BoolVar(&asJSON, "json", false, "output JSON")
	cmd.AddCommand(apply)
	return cmd
}

func newAICmd(load func() (config.Config, error), cfgPath *string) *cobra.Command {
	var asJSON, test bool
	var only string
	cmd := &cobra.Command{
		Use:   "ai",
		Short: "Show the AI connection, provider and model each role uses",
		Long: "Shows the LLM connections from crew.yaml (same providers and settings as Windshift's\n" +
			"Admin → AI connections) and the connection/provider/model each role resolves to.\n" +
			"With --test, sends Windshift's connection-test request through each role's connection.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			if only != "" {
				var filtered []roles.Profile
				for _, p := range team {
					if p.Key == only {
						filtered = append(filtered, p)
					}
				}
				if len(filtered) == 0 {
					return fmt.Errorf("unknown or disabled role %q", only)
				}
				team = filtered
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			r := &ai.Resolver{Config: &cfg}
			if prov, perr := wagForCommand(&cfg, config.StateDir(*cfgPath)); perr != nil {
				return perr
			} else if prov != nil {
				r.WindshiftToken = func(ctx context.Context, role string) (string, error) {
					return prov.Token(ctx, role)
				}
			}
			ov := r.Overview(ctx, team)
			results := map[string]string{}
			if test {
				// Probe each connection once, even when many roles share it.
				probed := map[string]string{}
				for i := range ov.Roles {
					b := &ov.Roles[i]
					key := b.Connection + "\x00" + b.Model + "\x00" + b.ProviderConfig
					res, ok := probed[key]
					if !ok {
						res = "ok"
						if perr := r.Probe(ctx, b); perr != nil {
							res = perr.Error()
						}
						probed[key] = res
					}
					results[b.Role] = res
				}
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(struct {
					ai.Overview
					Tests map[string]string `json:"tests,omitempty"`
				}{ov, results})
			}
			tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "ROLE\tCONNECTION\tPROVIDER\tMODEL\tKEY\tSTATUS")
			failed := false
			for i := range ov.Roles {
				b := &ov.Roles[i]
				status := "ready"
				if b.Error != "" {
					status, failed = "error: "+b.Error, true
				} else if res, ok := results[b.Role]; ok {
					if res != "ok" {
						failed = true
						status = "test failed: " + res
					} else {
						status = "test ok"
					}
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", b.Role, dash(b.Connection), dash(b.ProviderType), dash(b.Model), keyState(b), status)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if failed {
				return errors.New("some roles have no working AI connection")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output JSON (no secrets)")
	cmd.Flags().BoolVar(&test, "test", false, "send a test request through each role's connection")
	cmd.Flags().StringVar(&only, "role", "", "only this role")
	return cmd
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func keyState(b *ai.Binding) string {
	switch {
	case b.APIKeyEnv == "" && !b.KeyRequired():
		return "not needed"
	case b.APIKeyEnv == "":
		return "missing api_key_env"
	case b.APIKeySet:
		return b.APIKeyEnv
	default:
		return b.APIKeyEnv + " (unset)"
	}
}

func printChecks(w io.Writer, checks []doctor.Check, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(checks)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	for _, c := range checks {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(string(c.Status)), c.Name, c.Detail)
	}
	return tw.Flush()
}

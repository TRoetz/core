package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"windshift/crew/internal/awp"
	"windshift/crew/internal/config"
	"windshift/crew/internal/projects"
	"windshift/crew/internal/wag"
)

// newAwpService opens the AWP mapping store next to the rooms file and
// returns the service for cfg. prov (nil when the Workload Authorization
// Grant is off) mints the console's Windshift access token.
func newAwpService(cfg *config.Config, roomsFile string, prov *wag.Provider) (*awp.Service, error) {
	store, err := awp.OpenStore(awpStatePath(roomsFile))
	if err != nil {
		return nil, err
	}
	svc := awp.New(*cfg, store)
	svc.Wag = prov
	return svc, nil
}

// awpStatePath returns the mapping store path next to the rooms file.
func awpStatePath(roomsFile string) string {
	return filepath.Join(filepath.Dir(roomsFile), "awp.json")
}

// crewProjectsFrom derives the AWP sync source from the Console's project
// view (configured projects plus assigned workspaces).
func crewProjectsFrom(proj *projects.Service) func(ctx context.Context) ([]awp.CrewProject, error) {
	if proj == nil {
		return nil
	}
	return func(ctx context.Context) ([]awp.CrewProject, error) {
		summaries, err := proj.List(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]awp.CrewProject, 0, len(summaries))
		for _, s := range summaries {
			if !s.Configured && !s.Assigned {
				continue
			}
			key := s.Project
			if key == "" {
				key = s.Workspace.Key
			}
			if key == "" {
				continue
			}
			desc := fmt.Sprintf("Windshift workspace %s.", s.Workspace.Key)
			if s.Repo != "" {
				desc = fmt.Sprintf("Windshift workspace %s, repository %s. Synced from Windshift Crew.", s.Workspace.Key, s.Repo)
			}
			out = append(out, awp.CrewProject{
				Key: key, Workspace: s.Workspace.Key, Repo: s.Repo,
				WorkspaceID: s.Workspace.ID, Description: desc,
			})
		}
		return out, nil
	}
}

func newAwpCmd(load func() (config.Config, error), cfgPath *string) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "awp",
		Short: "Sync and relay work with an AgenticWorkPlatform instance",
	}
	newSvc := func() (*awp.Service, error) {
		cfg, err := load()
		if err != nil {
			return nil, err
		}
		prov, perr := wagForCommand(&cfg, config.StateDir(*cfgPath))
		if perr != nil {
			return nil, perr
		}
		return newAwpService(&cfg, defaultRoomsFile(*cfgPath), prov)
	}
	withCtx := func(fn func(ctx context.Context, s *awp.Service) error) error {
		s, err := newSvc()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return fn(ctx, s)
	}
	print := func(cmd *cobra.Command, v any) error {
		if jsonOut {
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		}
		return nil
	}

	status := &cobra.Command{
		Use:   "status",
		Short: "Report AWP connectivity and mapped counts",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var info awp.StatusInfo
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				info, err = s.Status(ctx)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, info); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "enabled: %t\n", info.Enabled)
			fmt.Fprintf(out, "url:     %s\nactor:   %s\ntenant:  %s\n", info.URL, info.Actor, info.Tenant)
			if info.Enabled {
				fmt.Fprintf(out, "server:  %s (%d tools)\n", info.ServerName, info.ToolCount)
			}
			fmt.Fprintf(out, "mapped:  %d projects, %d work items\n", info.ProjectsMapped, info.WorkItemsMapped)
			return nil
		},
	}

	projectsCmd := &cobra.Command{
		Use:   "projects",
		Short: "List AWP projects visible to the crew",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var list []awp.Project
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				list, err = s.Projects(ctx)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, list); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, p := range list {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", p.ID, p.Name)
			}
			return nil
		},
	}

	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "Ensure every crew project exists in AWP",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var results []awp.SyncResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				results, err = s.SyncProjects(ctx)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, results); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, r := range results {
				line := fmt.Sprintf("%s\t%s", r.Key, r.Status)
				if r.AWPProjectID != "" {
					line += "\t" + r.AWPProjectID
				}
				if r.Error != "" {
					line += "\t" + r.Error
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}

	syncAgentsCmd := &cobra.Command{
		Use:   "sync-agents",
		Short: "Ensure AWP's agent catalog matches the crew role catalog",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var results []awp.SyncResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				results, err = s.SyncAgents(ctx)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, results); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, r := range results {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", r.Key, r.Status)
			}
			return nil
		},
	}

	var workspaceID int
	pushCmd := &cobra.Command{
		Use:   "push [item keys...]",
		Short: "Push Windshift items to AWP as governed work items",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var results []awp.PushResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				results, err = s.PushItems(ctx, workspaceID, args)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, results); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, r := range results {
				line := fmt.Sprintf("%s\t%s", r.ItemKey, r.Status)
				if r.AWPWorkItemID != "" {
					line += "\t" + r.AWPWorkItemID
				}
				if r.Error != "" {
					line += "\t" + r.Error
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
	pushCmd.Flags().IntVar(&workspaceID, "workspace", 0, "Windshift workspace id (required)")
	_ = pushCmd.MarkFlagRequired("workspace")

	var postComment bool
	pullCmd := &cobra.Command{
		Use:   "pull",
		Short: "Pull AWP work item and run state for a workspace",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var results []awp.PullResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				results, err = s.PullUpdates(ctx, workspaceID, postComment)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, results); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, r := range results {
				line := fmt.Sprintf("%s\twork=%s", r.ItemKey, r.WorkState)
				if r.RunState != "" {
					line += " run=" + r.RunState
				}
				if r.Outcome != "" {
					line += " outcome=" + r.Outcome
				}
				if r.WaitingFor != "" {
					line += " waiting=" + r.WaitingFor
				}
				if r.Commented {
					line += "\t[commented]"
				}
				if r.Error != "" {
					line += "\t" + r.Error
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
	pullCmd.Flags().IntVar(&workspaceID, "workspace", 0, "Windshift workspace id (required)")
	pullCmd.Flags().BoolVar(&postComment, "comment", false, "post changed states as comments on the Windshift items")
	_ = pullCmd.MarkFlagRequired("workspace")

	var goalWorkspace int
	var goalComment bool
	goalsCmd := &cobra.Command{
		Use:   "goals",
		Short: "Relay AWP project goals into a Windshift workspace backlog",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var results []awp.GoalResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				results, err = s.PullGoals(ctx, goalWorkspace, goalComment)
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, results); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			for _, r := range results {
				line := fmt.Sprintf("%s\t%s", r.GoalID, r.Status)
				if r.ItemKey != "" {
					line += "\t" + r.ItemKey
				}
				if r.Created {
					line += "\t[created]"
				}
				if r.Commented {
					line += "\t[commented]"
				}
				if r.Error != "" {
					line += "\t" + r.Error
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
	goalsCmd.Flags().IntVar(&goalWorkspace, "workspace", 0, "Windshift workspace id (required)")
	goalsCmd.Flags().BoolVar(&goalComment, "comment", true, "post changed goal states as comments on the Windshift items")
	_ = goalsCmd.MarkFlagRequired("workspace")

	var orchWorkspace int
	orchestrateCmd := &cobra.Command{
		Use:   "orchestrate <item key>",
		Short: "Run a pushed item's plan through the AWP orchestrator",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var result awp.OrchestrateResult
			err := withCtx(func(ctx context.Context, s *awp.Service) error {
				var err error
				result, err = s.Orchestrate(ctx, orchWorkspace, args[0])
				return err
			})
			if err != nil {
				return err
			}
			if err := print(cmd, result); err != nil {
				return err
			}
			if jsonOut {
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\twork=%s run=%s\n", result.ItemKey, result.State, result.RunState)
			return nil
		},
	}
	orchestrateCmd.Flags().IntVar(&orchWorkspace, "workspace", 0, "Windshift workspace id (required)")
	_ = orchestrateCmd.MarkFlagRequired("workspace")

	for _, c := range []*cobra.Command{status, projectsCmd, syncCmd, syncAgentsCmd, pushCmd, pullCmd, orchestrateCmd, goalsCmd} {
		c.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	}
	cmd.AddCommand(status, projectsCmd, syncCmd, syncAgentsCmd, pushCmd, pullCmd, orchestrateCmd, goalsCmd)
	return cmd
}

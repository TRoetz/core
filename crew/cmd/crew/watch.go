package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"windshift/crew/internal/awp"
	"windshift/crew/internal/config"
	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/projects"
	"windshift/crew/internal/wag"
)

// newWatchCmd builds the watch command: it polls Windshift for items assigned
// to crew agents and runs each newly assigned item through the governed AWP
// pipeline (push -> orchestrate -> relay states back as item comments).
func newWatchCmd(cfgPath func() string, load func() (config.Config, error)) *cobra.Command {
	var interval time.Duration
	var once bool
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Pick up Windshift items assigned to crew agents and run them through AWP",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			roomsFile := defaultRoomsFile(cfgPath())
			ks, err := wag.EnsureKey(filepath.Dir(roomsFile))
			if err != nil {
				return err
			}
			slog.Debug("watch: keystore loaded", "kid", ks.Kid, "dir", filepath.Dir(roomsFile))
			prov, err := wagProvider(&cfg, team, ks)
			if err != nil {
				return err
			}
			proj, err := newProjects(&cfg, team, nil, roomsFile, prov)
			if err != nil {
				return err
			}
			proj.Rooms = func() []negotiate.Room { return nil }
			awpSvc, err := newAwpService(&cfg, roomsFile, prov)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			slog.Info("crew watch started", "interval", interval.String(), "windshift", cfg.Windshift.URL)
			for {
				watchPass(ctx, proj, awpSvc)
				if once {
					return nil
				}
				select {
				case <-ctx.Done():
					return nil
				case <-ticker.C:
				}
			}
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 15*time.Second, "poll interval")
	cmd.Flags().BoolVar(&once, "once", false, "run a single pass and exit")
	return cmd
}

// watchPass runs one pass: every item assigned to a crew agent without an AWP
// link is pushed, orchestrated, and the resulting states are relayed back to
// Windshift as comments on the item.
func watchPass(ctx context.Context, proj *projects.Service, awpSvc *awp.Service) {
	summaries, err := proj.List(ctx)
	if err != nil {
		slog.Warn("watch: list workspaces failed", "error", err)
		return
	}
	for _, s := range summaries {
		ws := s.Workspace.ID
		if ws == 0 {
			continue
		}
		detail, err := proj.Detail(ctx, ws)
		if err != nil {
			slog.Warn("watch: workspace detail failed", "workspace", ws, "error", err)
			continue
		}
		var keys []string
		for _, rs := range detail.Crew {
			if !rs.Member {
				continue
			}
			for _, it := range rs.Items {
				if awpSvc.Linked(ws, it.Key) {
					continue
				}
				keys = append(keys, it.Key)
			}
		}
		if len(keys) == 0 {
			continue
		}
		results, err := awpSvc.PushItems(ctx, ws, keys)
		if err != nil {
			slog.Warn("watch: push failed", "workspace", ws, "error", err)
			continue
		}
		for _, res := range results {
			if res.Error != "" {
				slog.Warn("watch: push item failed", "item", res.ItemKey, "error", res.Error)
				continue
			}
			slog.Info("watch: assigned item picked up", "workspace", ws, "item", res.ItemKey, "awp", res.AWPWorkItemID)
			runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			orch, err := awpSvc.Orchestrate(runCtx, ws, res.ItemKey)
			cancel()
			if err != nil {
				slog.Warn("watch: orchestrate failed", "item", res.ItemKey, "error", err)
				continue
			}
			slog.Info("watch: orchestrated", "item", orch.ItemKey, "state", orch.State, "run", orch.RunState)
		}
		if _, err := awpSvc.PullUpdates(ctx, ws, true); err != nil {
			slog.Warn("watch: relay failed", "workspace", ws, "error", err)
		}
	}
}

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"windshift/crew/internal/config"
	"windshift/crew/internal/harness"
	"windshift/crew/internal/terminals"
	"windshift/crew/internal/wag"
)

func newAgentCmd(load func() (config.Config, error), cfgPath *string) *cobra.Command {
	var req terminals.StartRequest
	var showThinking bool
	cmd := &cobra.Command{
		Use:   "agent <role>",
		Short: "Run a crew member's agent session in this terminal",
		Long: `Starts the member's harness (e.g. omp over RPC) with the configuration,
skills and governance from crew.yaml and the Console, then streams its output.

Type a message to prompt the agent. While it works:
  /steer <text>    interrupt and redirect it
  /follow <text>   queue a follow-up for when it finishes
  /abort           stop the current turn
  /quit            end the session
Questions and approvals from the agent are asked inline; /cancel dismisses one.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			team, err := cfg.Team()
			if err != nil {
				return err
			}
			stateDir := filepath.Dir(defaultRoomsFile(*cfgPath))
			// Flag-independent: the WiP signing key exists from the first
			// agent start on (WAG-CONTRACT.md §2).
			ks, err := wag.EnsureKey(stateDir)
			if err != nil {
				return err
			}
			prov, err := wagProvider(&cfg, team, ks)
			if err != nil {
				return err
			}
			agents, err := newAgentHarness(&cfg, team, stateDir, prov)
			if err != nil {
				return err
			}
			defer agents.Terminals.Shutdown()
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			req.Role = args[0]
			info, err := agents.Terminals.Start(ctx, req)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "%s via %s in %s (skills: %s)\n", info.Name, info.Adapter, info.WorkDir, strings.Join(info.Skills, ", "))
			return runAgentConsole(ctx, agents.Terminals, info.ID, cmd.InOrStdin(), out, showThinking)
		},
	}
	cmd.Flags().StringVar(&req.Workspace, "workspace", "", "Windshift workspace key the member works on")
	cmd.Flags().StringVar(&req.Dir, "dir", "", "working directory (default: the workspace's project path or the member's folder)")
	cmd.Flags().BoolVar(&showThinking, "thinking", false, "show the agent's thinking")
	return cmd
}

// runAgentConsole bridges a terminal session to a line-based console.
func runAgentConsole(ctx context.Context, tm *terminals.Manager, id string, in io.Reader, out io.Writer, showThinking bool) error {
	_, live, cancel, err := tm.Subscribe(id)
	if err != nil {
		return err
	}
	defer cancel()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	r := &eventPrinter{out: out, showThinking: showThinking}
	var queue []*asker
	next := func() {
		if len(queue) > 0 {
			queue[0].ask(out)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return tm.Stop(id)
		case e, ok := <-live:
			if !ok {
				return nil
			}
			r.print(e)
			switch e.Type {
			case harness.EventRequest:
				if e.Request != nil {
					queue = append(queue, &asker{req: e.Request, data: map[string]string{}})
					if len(queue) == 1 {
						next()
					}
				}
			case harness.EventRequestClosed:
				for i, a := range queue {
					if a.req.ID == e.RequestID {
						queue = append(queue[:i], queue[i+1:]...)
						if i == 0 {
							next()
						}
						break
					}
				}
			case harness.EventExit:
				return nil
			}
		case line, ok := <-lines:
			if !ok {
				return tm.Stop(id)
			}
			if len(queue) > 0 {
				a := queue[0]
				ans, done := a.feed(line, out)
				if !done {
					continue
				}
				if err := tm.Answer(ctx, id, ans); err != nil {
					_, _ = fmt.Fprintln(out, "! "+err.Error())
					a.reset()
					a.ask(out)
				}
				continue
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if trimmed == "/quit" || trimmed == "/exit" {
				return tm.Stop(id)
			}
			input, err := parseAgentInput(trimmed)
			if err == nil {
				err = tm.Send(ctx, id, input)
			}
			if err != nil {
				_, _ = fmt.Fprintln(out, "! "+err.Error())
			}
		}
	}
}

// parseAgentInput maps a console line to a session input.
func parseAgentInput(line string) (harness.Input, error) {
	cmd, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	switch cmd {
	case "/steer":
		return harness.Input{Kind: harness.InputSteer, Text: rest}, nil
	case "/follow", "/followup", "/follow_up":
		return harness.Input{Kind: harness.InputFollowUp, Text: rest}, nil
	case "/abort":
		return harness.Input{Kind: harness.InputAbort}, nil
	}
	if strings.HasPrefix(line, "/") && !strings.HasPrefix(line, "//") {
		return harness.Input{}, fmt.Errorf("unknown command %s (use /steer, /follow, /abort or /quit; start with // to send a slash)", cmd)
	}
	return harness.Input{Kind: harness.InputPrompt, Text: strings.TrimPrefix(line, "/")}, nil
}

// eventPrinter renders events as plain text.
type eventPrinter struct {
	out          io.Writer
	showThinking bool
	midLine      bool
}

func (p *eventPrinter) line(format string, args ...any) {
	if p.midLine {
		_, _ = fmt.Fprintln(p.out)
		p.midLine = false
	}
	_, _ = fmt.Fprintf(p.out, format+"\n", args...)
}

func (p *eventPrinter) print(e harness.Event) {
	switch e.Type {
	case harness.EventText:
		_, _ = io.WriteString(p.out, e.Text)
		p.midLine = !strings.HasSuffix(e.Text, "\n")
	case harness.EventThinking:
		if p.showThinking {
			_, _ = io.WriteString(p.out, e.Text)
			p.midLine = !strings.HasSuffix(e.Text, "\n")
		}
	case harness.EventInput:
		p.line("you> %s", e.Text)
	case harness.EventToolStart:
		p.line("  > %s %s", e.Tool, e.Text)
	case harness.EventToolEnd:
		if e.IsError {
			p.line("  x %s failed: %s", e.Tool, firstLine(e.Text))
		}
	case harness.EventStatus:
		if e.Text == "idle" || e.Text == "ready" {
			p.line("[%s]", e.Text)
		}
	case harness.EventNotice:
		p.line("! %s", e.Text)
	case harness.EventResult:
		if e.Text != "" {
			p.line("-- %s", e.Text)
		}
	case harness.EventExit:
		p.line("[session ended: %s]", e.Text)
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// asker collects the answer to one request, a line at a time.
type asker struct {
	req   *harness.Request
	field int
	data  map[string]string
}

func (a *asker) reset() { a.field, a.data = 0, map[string]string{} }

func (a *asker) ask(out io.Writer) {
	r := a.req
	if a.field == 0 {
		title := r.Title
		if r.Approval {
			title = "Approval needed: " + title
		}
		_, _ = fmt.Fprintf(out, "\n? %s\n", strings.TrimSpace(title))
		if r.Message != "" {
			_, _ = fmt.Fprintln(out, "  "+strings.ReplaceAll(strings.TrimSpace(r.Message), "\n", "\n  "))
		}
	}
	switch r.Kind {
	case harness.RequestSelect:
		for i, o := range r.Options {
			_, _ = fmt.Fprintf(out, "  %d) %s\n", i+1, o)
		}
		_, _ = fmt.Fprint(out, "choose> ")
	case harness.RequestConfirm:
		_, _ = fmt.Fprint(out, "y/n> ")
	case harness.RequestForm:
		f := r.Fields[a.field]
		label := f.Label
		if label == "" {
			label = f.Name
		}
		switch f.Type {
		case "checkbox":
			_, _ = fmt.Fprintf(out, "  %s [y/n]> ", label)
		case "select", "radio":
			_, _ = fmt.Fprintf(out, "  %s (%s)", label, strings.Join(f.Options, " | "))
			if f.Value != "" {
				_, _ = fmt.Fprintf(out, " [%s]", f.Value)
			}
			_, _ = fmt.Fprint(out, "> ")
		default:
			if f.Value != "" {
				_, _ = fmt.Fprintf(out, "  %s [%s]> ", label, f.Value)
			} else {
				_, _ = fmt.Fprintf(out, "  %s> ", label)
			}
		}
	default:
		_, _ = fmt.Fprint(out, "answer> ")
	}
}

// feed consumes a line; done reports that the answer is complete.
func (a *asker) feed(line string, out io.Writer) (harness.Answer, bool) {
	r := a.req
	v := strings.TrimSpace(line)
	if v == "/cancel" {
		return harness.Answer{RequestID: r.ID, Canceled: true}, true
	}
	retry := func(msg string) (harness.Answer, bool) {
		_, _ = fmt.Fprintln(out, "  "+msg)
		a.ask(out)
		return harness.Answer{}, false
	}
	switch r.Kind {
	case harness.RequestSelect:
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= len(r.Options) {
			return harness.Answer{RequestID: r.ID, Value: r.Options[n-1]}, true
		}
		for _, o := range r.Options {
			if strings.EqualFold(o, v) {
				return harness.Answer{RequestID: r.ID, Value: o}, true
			}
		}
		return retry("pick a number from the list, or /cancel")
	case harness.RequestConfirm:
		if b, ok := yesNo(v); ok {
			return harness.Answer{RequestID: r.ID, Confirmed: &b}, true
		}
		return retry("answer y or n, or /cancel")
	case harness.RequestForm:
		if len(r.Fields) == 0 {
			return harness.Answer{RequestID: r.ID, Data: a.data}, true
		}
		f := r.Fields[a.field]
		val := v
		switch f.Type {
		case "checkbox":
			b, ok := yesNo(v)
			if !ok {
				return retry("answer y or n")
			}
			val = ""
			if b {
				val = f.Value
				if val == "" {
					val = "on"
				}
			}
		case "select", "radio":
			if val == "" {
				val = f.Value
			}
			if n, err := strconv.Atoi(val); err == nil && n >= 1 && n <= len(f.Options) {
				val = f.Options[n-1]
			}
			if len(f.Options) > 0 && !containsFold(f.Options, &val) {
				return retry("pick one of: " + strings.Join(f.Options, ", "))
			}
		default:
			if val == "" {
				val = f.Value
			}
		}
		if f.Required && val == "" {
			return retry("this field is required")
		}
		a.data[f.Name] = val
		a.field++
		if a.field < len(r.Fields) {
			a.ask(out)
			return harness.Answer{}, false
		}
		return harness.Answer{RequestID: r.ID, Data: a.data}, true
	default:
		return harness.Answer{RequestID: r.ID, Value: line}, true
	}
}

func yesNo(v string) (yes, ok bool) {
	switch strings.ToLower(v) {
	case "y", "yes":
		return true, true
	case "n", "no":
		return false, true
	}
	return false, false
}

func containsFold(opts []string, v *string) bool {
	for _, o := range opts {
		if strings.EqualFold(o, *v) {
			*v = o
			return true
		}
	}
	return false
}

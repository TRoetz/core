package awp

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// RunOmpDraft asks the omp runtime for a short piece of prose in the voice of
// a colleague. ok is false when the runtime cannot answer, so callers keep a
// deterministic fallback for the thread.
func RunOmpDraft(ctx context.Context, systemPrompt, userPrompt string) (text string, ok bool) {
	dctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	out, err := exec.CommandContext(dctx, "omp", "-p", "--mode", "text", "--no-tools", "--system-prompt", systemPrompt, userPrompt).Output()
	if err != nil {
		return "", false
	}
	text = strings.TrimSpace(string(out))
	return text, text != ""
}

// HumanizeState turns a camelCase state name into readable prose
// ("awaitingAcceptance" → "awaiting acceptance").
func HumanizeState(state string) string {
	if state == "" {
		return ""
	}
	var b strings.Builder
	for i, r := range state {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r - 'A' + 'a')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// draftRelayUpdate words a work-item state change the way a colleague would
// post it: what moved and, when action is needed, what the reader should do
// next. The omp runtime drafts the prose; a deterministic sentence keeps the
// thread moving when no runtime answers.
func draftRelayUpdate(ctx context.Context, itemKey string, res PullResult) string {
	facts := &strings.Builder{}
	fmt.Fprintf(facts, "Windshift item: %s\nAWP work item: %s\nWork state: %s\nRun state: %s\n",
		itemKey, res.AWPWorkItemID, res.WorkState, res.RunState)
	if res.Outcome != "" {
		fmt.Fprintf(facts, "Outcome: %s\n", res.Outcome)
	}
	if res.WaitingFor != "" {
		fmt.Fprintf(facts, "Waiting for: %s\n", res.WaitingFor)
	}
	sys := "You are the crew coordination bot posting a status update in a Windshift work-item thread as a colleague would. " +
		"Rules: one to three sentences of plain conversational prose; say what changed and, when action is needed, what the reader should do next; " +
		"no status codes, key=value dumps, machine markers or bullet lists; use only the facts given; never invent links, identifiers or outcomes."
	if text, ok := RunOmpDraft(ctx, sys, facts.String()+"\nDraft the update now."); ok {
		return text
	}
	return relayFallback(itemKey, res)
}

// relayFallback is the no-runtime path for state updates: plain wording built
// from the same facts without a model call.
func relayFallback(itemKey string, res PullResult) string {
	msg := fmt.Sprintf("Quick update on %s: the work item is now %s", itemKey, HumanizeState(res.WorkState))
	if res.RunState != "" {
		msg += fmt.Sprintf(" and the run is %s", HumanizeState(res.RunState))
	}
	if res.Outcome != "" {
		msg += fmt.Sprintf(" (outcome: %s)", res.Outcome)
	}
	msg += "."
	switch {
	case res.WaitingFor != "":
		msg += fmt.Sprintf(" It's waiting on %s.", HumanizeState(res.WaitingFor))
	case strings.EqualFold(res.WorkState, "awaitingAcceptance"):
		msg += " It's ready for your acceptance review whenever you have a moment."
	default:
		msg += " I'll keep you posted as it moves."
	}
	return msg
}

// draftGoalUpdate words a goal status change the way a colleague would post
// it in the Windshift backlog thread tracking the goal.
func draftGoalUpdate(ctx context.Context, g AWPGoal, itemKey string) string {
	facts := &strings.Builder{}
	fmt.Fprintf(facts, "AWP goal: %s\nGoal status: %s\n", g.Title, g.Status)
	if strings.TrimSpace(g.Progress) != "" {
		fmt.Fprintf(facts, "Progress: %s\n", g.Progress)
	}
	facts.WriteString("This goal lives in the AWP project and its agents do the work there; this Windshift item tracks it in the backlog.\n")
	sys := "You are the crew coordination bot posting a status update in a Windshift work-item thread as a colleague would. " +
		"Rules: one to three sentences of plain conversational prose; say what changed and, when action is needed, what the reader should do next; " +
		"no status codes, key=value dumps, machine markers or bullet lists; use only the facts given; never invent links, identifiers or outcomes."
	if text, ok := RunOmpDraft(ctx, sys, facts.String()+"\nDraft the update now."); ok {
		return text
	}
	msg := fmt.Sprintf("Quick update on the goal \"%s\": it is now %s.", g.Title, HumanizeState(g.Status))
	if strings.TrimSpace(g.Progress) != "" {
		msg += " " + strings.TrimSpace(g.Progress) + "."
	}
	return msg
}

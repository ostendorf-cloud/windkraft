// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show what blocks runs, what needs a person, what runs and what finished",
		Long: "Shows the short answer to \"what needs me?\": what blocks runs, the tasks and caught secrets that wait for a person, the number of tasks that run and that wait for a slot, and the finished tasks not seen yet.\n" +
			"On a server with an instance label the first line names the label and the server.\n" +
			"It asks the server six small questions and prints counts and short items, never a description. With --output json it prints one object.",
		Example: "  windkraft status\n  windkraft status --output json",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.status(cmd.Context()) },
	}
}

func (a *app) status(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	s, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(s)
	}
	w := a.stdout
	if s.Instance != nil {
		_, _ = fmt.Fprintf(w, "%s  %s\n\n", oneLine(s.Instance.Label), c.Server())
	}
	if s.Blockers != nil && len(*s.Blockers) > 0 {
		_, _ = fmt.Fprintf(w, "Runs are blocked: %d\n", len(*s.Blockers))
		for _, b := range *s.Blockers {
			_, _ = fmt.Fprintf(w, "  %s\n", oneLine(blockerText(b)))
		}
		_, _ = fmt.Fprintln(w)
	}
	if s.Orchestrator != nil {
		_, _ = fmt.Fprintf(w, "The orchestrator %s\n\n", cli.NotReactingText(*s.Orchestrator))
	}
	_, _ = fmt.Fprintf(w, "Needs you: %d\n", s.NeedsYou.Total)
	proposals := false
	for _, i := range s.NeedsYou.Items {
		if p := i.Proposal; p != nil {
			proposals = true
			task := "(no task)"
			if i.Number > 0 {
				task = fmt.Sprintf("#%d  %s  %s", i.Number, oneLine(i.Project), oneLine(i.Title))
			}
			_, _ = fmt.Fprintf(w, "  proposal %s  %s: %s  %s\n", p.ID, oneLine(p.Operation), oneLine(p.Reason), task)
			continue
		}
		reason := i.Reason
		if i.HumanKind != "" {
			reason += "/" + i.HumanKind
		}
		if i.PersonReason != nil {
			reason += " (" + string(*i.PersonReason) + ")"
		}
		if i.NoReactionSince != nil {
			reason += " since " + i.NoReactionSince.UTC().Format(time.RFC3339)
		}
		if i.PassedOnReason != nil {
			reason += ": " + *i.PassedOnReason
		}
		if i.OpenProposals > 0 {
			proposals = true
			reason += fmt.Sprintf(" [%d proposed by the orchestrator]", i.OpenProposals)
		}
		if i.Hold != nil {
			reason += " [" + cli.HoldText(*i.Hold) + "]"
		}
		number, project := "-", i.Project
		if i.Number > 0 {
			number = "#" + strconv.Itoa(i.Number)
		} else {
			project = "-"
		}
		_, _ = fmt.Fprintf(w, "  %s  %s  %s  %s\n", number, oneLine(project), oneLine(reason), oneLine(i.Title))
	}
	if proposals {
		_, _ = fmt.Fprintf(w, "  %s\n", cli.ProposalNote)
	}
	if s.NeedsYou.Total > len(s.NeedsYou.Items) {
		_, _ = fmt.Fprintf(w, "  … %d more: windkraft tasks list --attention person\n", s.NeedsYou.Total-len(s.NeedsYou.Items))
	}
	slots := ""
	if s.WaitingForSlot > 0 {
		slots = fmt.Sprintf(" (%d waiting for a slot)", s.WaitingForSlot)
	}
	_, _ = fmt.Fprintf(w, "\nRunning: %d%s\n", s.Running, slots)
	_, _ = fmt.Fprintf(w, "\nFinished, not seen: %d\n", s.DoneUnseen.Total)
	for _, i := range s.DoneUnseen.Items {
		_, _ = fmt.Fprintf(w, "  #%d  %s  %s\n", i.Number, oneLine(i.Project), oneLine(i.Title))
	}
	return nil
}

// blockerText is one entry of what blocks runs: what is wrong and what to do.
func blockerText(b gen.RunBlocker) string {
	var account, runner, version, agentType string
	if b.Account != nil {
		account = *b.Account
	}
	if b.RunnerName != nil {
		runner = *b.RunnerName
	}
	if b.Version != nil && *b.Version != "" {
		version = " (version " + *b.Version + ")"
	}
	if b.AgentType != nil {
		agentType = string(*b.AgentType)
	}
	switch b.Kind {
	case gen.RunBlockerKindBillingUnknown:
		return fmt.Sprintf("Account %s has unknown billing. Set its billing in Providers.", account)
	case gen.RunBlockerKindApiWithoutBudget:
		return fmt.Sprintf("Account %s is billed by API and has no budget. Set a daily or monthly budget in Settings.", account)
	case gen.RunBlockerKindCapacityWithoutAccount:
		return fmt.Sprintf("Runner %s has no account for %s. Put an account on it in Providers.", runner, agentType)
	case gen.RunBlockerKindRunnerNotReady:
		if b.NotReady != nil {
			return fmt.Sprintf("Runner %s is not ready: %s %s", runner, cli.NotReadyAdvice(b.NotReady.Cause), b.NotReady.Reason)
		}
	case gen.RunBlockerKindRunnerDisconnected:
		if b.Since != nil {
			return fmt.Sprintf("Runner %s has not been connected since %s. Check that its host is on and has a network.", runner, b.Since.UTC().Format(time.RFC3339))
		}
	case gen.RunBlockerKindRunnerOutdated:
		return fmt.Sprintf("Runner %s%s is older than the server. Install the runner of the release of the server.", runner, version)
	}
	// A kind of a newer server.
	return strings.TrimSpace(fmt.Sprintf("%s %s%s", b.Kind, account, runner))
}

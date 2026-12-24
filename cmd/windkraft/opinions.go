// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// parseModels reads the values of --model.
func parseModels(values []string) ([]gen.RunChoice, error) {
	out := make([]gen.RunChoice, 0, len(values))
	for _, text := range values {
		r, err := cli.ParseRunChoice(text)
		if err != nil {
			return nil, usagef("--model %q: %v", text, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// checkModelCount refuses a number of models no round takes, before any request.
func checkModelCount(n int) error {
	if n < cli.MinOpinionModels || n > cli.MaxOpinionModels {
		return usagef("give --model %d to %d times, not %d", cli.MinOpinionModels, cli.MaxOpinionModels, n)
	}
	return nil
}

func (a *app) tasksOpinions() *cobra.Command {
	return &cobra.Command{
		Use:   "opinions <id|number>",
		Short: "Show what several models said about a task",
		Long: "Shows the rounds of a task, newest first, with who started each one: what the models disagree on, what all of them say, the recommendation, the decision it leaves to you, the single opinions and the cost.\n" +
			"A round runs on its own. While it runs, the command shows the stage and the state of every model.",
		Example: "  windkraft tasks opinions 42\n  windkraft tasks opinions 42 --output json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			rounds, err := c.ListOpinionRounds(cmd.Context(), task.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(rounds)
			}
			if len(rounds) == 0 {
				_, _ = fmt.Fprintf(a.stdout, "No model was asked about task #%d. windkraft tasks ask-models %d asks several.\n", task.Number, task.Number)
				return nil
			}
			for i, r := range rounds {
				if i > 0 {
					_, _ = fmt.Fprintln(a.stdout)
				}
				a.printOpinionRound(r)
			}
			return nil
		},
	}
}

func (a *app) tasksAskModels() *cobra.Command {
	var models []string
	cmd := &cobra.Command{
		Use:   "ask-models <id|number>",
		Short: "Ask several models for their view on a task",
		Long: "Starts a round: every model reads the task and gives its view without seeing the others. One run sums the views up and, when the models disagree, each reacts once and a last run writes the recommendation. A round of n models costs n+1 runs, or 2n+2 with disagreement. The task does not move.\n" +
			"A --model is key=value pairs divided by commas: provider (required), account, model and thinking. Give 2 to 5, each different. Without --model the models of `windkraft providers opinions` are asked.\n" +
			"One round runs at a time per task. `windkraft tasks opinions` shows the result.\n" +
			"With the token of the orchestrator give --log-reason. By default the request waits for a person, who sees the models before a run starts.",
		Example: "  windkraft tasks ask-models 42\n  windkraft tasks ask-models 42 --model provider=claude,model=opus --model provider=codex,thinking=high",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := parseModels(models)
			if err != nil {
				return err
			}
			if len(models) > 0 {
				if err := checkModelCount(len(list)); err != nil {
					return err
				}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			round, err := c.AskModels(cmd.Context(), task.Id, list)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(round)
			}
			_, _ = fmt.Fprintf(a.stdout, "Asked %d models about task #%d. windkraft tasks opinions %d shows the result.\n", len(round.Opinions), task.Number, task.Number)
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&models, "model", nil, "a model: provider=P[,account=A][,model=M][,thinking=T], repeatable, 2 to 5")
	return cmd
}

func (a *app) providersOpinions() *cobra.Command {
	var (
		set, clearIt bool
		models       []string
	)
	cmd := &cobra.Command{
		Use:   "opinions",
		Short: "Show or change the models that are asked about a task",
		Long: "Shows opinion_runs, the models a round asks when it names none.\n" +
			"With models set, a round also starts by itself on each new text a signed-in person has to approve, such as a concept: with 3 models that is up to 8 runs for each text. An empty list turns that off.\n" +
			"--set replaces them with the --model given, 2 to 5, each different. --clear removes them. There is no default: without them every round names its models.\n" +
			"Every round costs several runs, so choose the models with their price in mind.",
		Example: "  windkraft providers opinions --set --model provider=claude,model=opus --model provider=codex",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case set && clearIt:
				return usagef("--set and --clear exclude each other")
			case len(models) > 0 && !set:
				return usagef("--model needs --set")
			}
			list, err := parseModels(models)
			if err != nil {
				return err
			}
			if set {
				if err := checkModelCount(len(list)); err != nil {
					return err
				}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			var s gen.Settings
			if set || clearIt {
				s, err = c.SetOpinionRuns(cmd.Context(), list)
			} else {
				s, err = c.GetSettings(cmd.Context())
			}
			if err != nil {
				return err
			}
			runs := []gen.RunChoice{}
			if s.OpinionRuns != nil {
				runs = *s.OpinionRuns
			}
			if a.output == "json" {
				return a.json(map[string]any{"opinion_runs": runs})
			}
			if len(runs) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "opinion_runs: none")
				return nil
			}
			for _, r := range runs {
				_, _ = fmt.Fprintln(a.stdout, oneLine(cli.FormatRunChoice(r)))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&set, "set", false, "replace the models with the --model given")
	f.BoolVar(&clearIt, "clear", false, "remove the models")
	f.StringArrayVar(&models, "model", nil, "a model: provider=P[,account=A][,model=M][,thinking=T], repeatable, 2 to 5")
	return cmd
}

var leftOutText = map[gen.OpinionLeftOut]string{
	gen.OpinionLeftOutLimit:                "its accounts are at a limit",
	gen.OpinionLeftOutNoAccount:            "no account can run it",
	gen.OpinionLeftOutNoRunner:             "no runner took it",
	gen.OpinionLeftOutRunnerPaused:         "the runner that could run it is paused or outside its hours",
	gen.OpinionLeftOutFailed:               "its run failed",
	gen.OpinionLeftOutStopped:              "its run was stopped",
	gen.OpinionLeftOutRepositoryNotAllowed: "no runner may work on this repository",
}

// usd writes a cost. A cost no run reported is not known, which is not zero.
func usd(v *float64) string {
	if v == nil {
		return "cost unknown"
	}
	return fmt.Sprintf("about $%.2f", *v)
}

// askedBy names who asked for a round.
func askedBy(r gen.OpinionRound) string {
	switch {
	case r.ByOrchestrator:
		return "the orchestrator"
	case r.ForApproval:
		return "windkraft for the approval"
	case r.RequestedBy != nil:
		return oneLine(r.RequestedBy.GithubLogin)
	}
	return "windkraft"
}

// printOpinionRound writes a round. Everything a model wrote is stripped of control
// characters.
func (a *app) printOpinionRound(r gen.OpinionRound) {
	w := a.stdout
	state := string(r.State)
	if r.State == gen.OpinionRoundStateRunning {
		state += ", stage " + string(r.Stage)
	}
	_, _ = fmt.Fprintf(w, "Round of %s by %s: %s, %s\n", r.CreatedAt.UTC().Format(time.DateTime), askedBy(r), state, usd(r.CostUsd))
	if r.FailureDetail != nil {
		_, _ = fmt.Fprintf(w, "%s\n", oneLine(*r.FailureDetail))
	}
	names := map[int]string{}
	for _, o := range r.Opinions {
		names[o.Number] = oneLine(cli.FormatRunChoice(o.Run))
	}
	if len(r.Disputed) > 0 {
		_, _ = fmt.Fprintln(w, "\nDisputed")
		for _, p := range r.Disputed {
			_, _ = fmt.Fprintf(w, "- %s\n", oneLine(p.Statement))
			for _, pos := range p.Positions {
				reaction := ""
				if pos.Reaction != nil {
					reaction = " [" + string(*pos.Reaction)
					if pos.Reason != nil {
						reaction += ": " + oneLine(*pos.Reason)
					}
					reaction += "]"
				}
				_, _ = fmt.Fprintf(w, "    %s: %s%s\n", names[pos.Number], oneLine(pos.Position), reaction)
			}
		}
	}
	if len(r.Agreed) > 0 {
		_, _ = fmt.Fprintln(w, "\nAll say")
		for _, s := range r.Agreed {
			_, _ = fmt.Fprintf(w, "- %s\n", oneLine(s))
		}
	}
	if r.Recommendation != nil {
		_, _ = fmt.Fprintf(w, "\nRecommendation\n%s\n", safeBlock(*r.Recommendation))
	}
	if r.Decision != nil {
		_, _ = fmt.Fprintf(w, "\nYou decide\n%s\n", safeBlock(*r.Decision))
	}
	_, _ = fmt.Fprintln(w, "\nModels")
	for _, o := range r.Opinions {
		line := fmt.Sprintf("- %s: %s, %s", names[o.Number], strings.ReplaceAll(string(o.State), "_", " "), usd(o.CostUsd))
		if o.LeftOut != nil {
			line += ", " + leftOutText[*o.LeftOut]
		}
		_, _ = fmt.Fprintln(w, line)
		if o.Detail != nil {
			_, _ = fmt.Fprintf(w, "    %s\n", oneLine(*o.Detail))
		}
		if re := o.ReactionRun; re != nil {
			line := "    reaction: " + strings.ReplaceAll(string(re.State), "_", " ")
			if re.LeftOut != nil {
				line += ", " + leftOutText[*re.LeftOut]
			}
			_, _ = fmt.Fprintln(w, line)
			if re.Detail != nil {
				_, _ = fmt.Fprintf(w, "    %s\n", oneLine(*re.Detail))
			}
		}
		if o.Text != nil {
			_, _ = fmt.Fprintf(w, "    %s\n", strings.ReplaceAll(safeBlock(strings.TrimSpace(*o.Text)), "\n", "\n    "))
		}
	}
}

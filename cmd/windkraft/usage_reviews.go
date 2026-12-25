// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) usageReviewsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "usage-reviews",
		Short: "Read the reviews of the usage and what they propose to cut",
		Long: "A usage review is a run of an agent that reads the numbers of the runs of a time range and names at most five wastes, each with a cause and one proposal. It costs tokens.\n" +
			"A review runs every week when that is switched on, and whenever you ask for one.",
	}
	cmd.AddCommand(a.usageReviewsList(), a.usageReviewsShow(), a.usageReviewsRun(), a.usageReviewsCreateTask(), a.usageReviewsSettings())
	return cmd
}

func (a *app) usageReviewsList() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List the usage reviews, newest first",
		Example: "  windkraft usage-reviews list",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is at least 1")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListUsageReviews(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(list)
			}
			if len(list) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "There is no usage review yet. windkraft usage-reviews run starts one.")
				return nil
			}
			t := a.table()
			_, _ = fmt.Fprintln(t, "ID\tSTATE\tFROM\tTO\tFINDINGS")
			for _, r := range list {
				_, _ = fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%d\n", r.Id, r.State, reviewTime(r.From), reviewTime(r.To), len(r.Findings))
			}
			return t.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "the most reviews to list")
	return cmd
}

func reviewTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + "Z" }

func (a *app) usageReviewsShow() *cobra.Command {
	return &cobra.Command{
		Use:     "show [id]",
		Short:   "Show a usage review, without an ID the newest one",
		Example: "  windkraft usage-reviews show\n  windkraft usage-reviews show --output json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := ""
			if len(args) == 1 {
				ref = args[0]
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			r, err := c.FindUsageReview(cmd.Context(), ref)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			a.printUsageReview(r)
			return nil
		},
	}
}

func (a *app) printUsageReview(r gen.UsageReview) {
	_, _ = fmt.Fprintf(a.stdout, "review %s: %s\nfrom %s to %s\n", r.Id, r.State, reviewTime(r.From), reviewTime(r.To))
	if r.FailureDetail != nil {
		// An open review keeps why its last attempt ended, and it has not failed.
		what := "last attempt"
		if r.State == gen.ReviewFailed {
			what = "failed"
		}
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", what, oneLine(*r.FailureDetail))
	}
	if n := r.Numbers; n != nil && n.Totals.Runs != nil && n.Totals.TotalTokens != nil {
		_, _ = fmt.Fprintf(a.stdout, "usage of the range: %d runs, %d tokens\n", *n.Totals.Runs, *n.Totals.TotalTokens)
		if n.Totals.RunsWithoutUsage != nil && *n.Totals.RunsWithoutUsage > 0 {
			_, _ = fmt.Fprintf(a.stdout, "%d runs reported no usage\n", *n.Totals.RunsWithoutUsage)
		}
		if n.MissingSignals > 0 {
			_, _ = fmt.Fprintf(a.stdout, "%d signals with the fewest tokens were left out of the input\n", n.MissingSignals)
		}
	}
	if r.Numbers != nil && r.Numbers.PersonWait != nil {
		a.printPersonWait(*r.Numbers.PersonWait)
	}
	// The texts of the run are shown plain: they come from a model.
	if r.Comment != nil && *r.Comment != "" {
		_, _ = fmt.Fprintf(a.stdout, "\n%s\n", oneLine(*r.Comment))
	}
	if r.State == gen.ReviewDone && len(r.Findings) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "\nNo finding.")
	}
	for _, f := range r.Findings {
		_, _ = fmt.Fprintf(a.stdout, "\n%d. %s\n", f.Number, oneLine(f.Title))
		for _, ref := range f.Refs {
			_, _ = fmt.Fprintf(a.stdout, "   %s\n", oneLine(reviewRow(ref)))
		}
		_, _ = fmt.Fprintf(a.stdout, "   cause: %s\n   proposal (%s): %s\n   %s\n", oneLine(f.Cause), f.Proposal.Kind, oneLine(f.Proposal.Title), oneLine(f.Proposal.Text))
		if f.Task != nil {
			_, _ = fmt.Fprintf(a.stdout, "   task #%d: %s (%s)\n", f.Task.Number, oneLine(f.Task.Title), f.Task.State)
		}
	}
	u := r.Usage
	if u.Runs > 0 {
		_, _ = fmt.Fprintf(a.stdout, "\nthe review itself: %d runs, %d tokens\n", u.Runs, u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheCreationTokens)
	}
}

// printPersonWait writes how long the done tasks of the range waited for a person.
func (a *app) printPersonWait(w gen.UsageReviewPersonWait) {
	if w.DoneTasks == 0 {
		_, _ = fmt.Fprintln(a.stdout, "waiting for answers and approvals: no task was done in this range")
		return
	}
	total := "not recorded"
	if w.Seconds != nil {
		total = minutes(*w.Seconds)
	}
	_, _ = fmt.Fprintf(a.stdout, "waiting for answers and approvals: %s, done tasks: %d\n", total, w.DoneTasks)
	if w.UnknownTasks > 0 {
		_, _ = fmt.Fprintf(a.stdout, "done tasks with an unknown wait: %d\n", w.UnknownTasks)
	}
	for _, t := range w.Tasks {
		_, _ = fmt.Fprintf(a.stdout, "   #%d %s: %s\n", t.TaskNumber, oneLine(t.Name), minutes(t.Seconds))
	}
}

// minutes writes seconds as whole minutes, rounded as the web app does: a wait
// above 0 is never shown as none.
func minutes(seconds float64) string {
	n := int64(math.Round(seconds / 60))
	if seconds > 0 {
		n = max(n, 1)
	}
	if n == 1 {
		return "1 minute"
	}
	return strconv.FormatInt(n, 10) + " minutes"
}

// reviewRow writes one row of the numbers a finding names.
func reviewRow(r gen.UsageReviewRow) string {
	parts := []string{}
	if r.Runs != nil {
		parts = append(parts, strconv.FormatInt(*r.Runs, 10)+" runs")
	}
	if r.TotalTokens != nil {
		parts = append(parts, strconv.FormatInt(*r.TotalTokens, 10)+" tokens")
	}
	if r.Share != nil {
		parts = append(parts, fmt.Sprintf("%.1f%%", *r.Share*100))
	}
	if r.Count != nil {
		parts = append(parts, strconv.FormatInt(*r.Count, 10)+" times")
	}
	return r.Id + ": " + strings.Join(parts, ", ")
}

func (a *app) usageReviewsRun() *cobra.Command {
	var from, to string
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Start a usage review",
		Long: "Starts a review of the last 7 days, or of --from to --to, at most 31 days. It starts one run of an agent, which costs tokens.\n" +
			"Only one review is open at a time.",
		Example: "  windkraft usage-reviews run\n  windkraft usage-reviews run --from 2026-01-01T00:00:00Z --to 2026-01-31T00:00:00Z",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var in gen.UsageReviewRequest
			if (from == "") != (to == "") {
				return usagef("give --from and --to together")
			}
			if from != "" {
				start, err := time.Parse(time.RFC3339, from)
				if err != nil {
					return usagef("--from is a time such as 2026-01-01T00:00:00Z")
				}
				end, err := time.Parse(time.RFC3339, to)
				if err != nil {
					return usagef("--to is a time such as 2026-01-31T00:00:00Z")
				}
				in.From, in.To = &start, &end
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			r, err := c.RequestUsageReview(cmd.Context(), in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			_, _ = fmt.Fprintf(a.stdout, "usage review %s waits for its run. windkraft usage-reviews show %s shows it.\n", r.Id, r.Id)
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "start of the range, RFC 3339")
	cmd.Flags().StringVar(&to, "to", "", "end of the range, RFC 3339")
	return cmd
}

func (a *app) usageReviewsCreateTask() *cobra.Command {
	var (
		project, title, priority string
		backlog                  bool
	)
	cmd := &cobra.Command{
		Use:     "create-task <id> <finding>",
		Short:   "Create a task from the proposal of a finding",
		Long:    "Creates a task from the proposal of a finding in the project you name. A finding gets one task. Without --title the title of the proposal is used.",
		Example: "  windkraft usage-reviews create-task 0198c0de-0000-7000-8000-000000000000 1 --project shop",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[0])
			if err != nil {
				return usagef("a usage review is named by its ID")
			}
			number, err := strconv.Atoi(args[1])
			if err != nil || number < 1 {
				return usagef("a finding is named by its number")
			}
			if project == "" {
				return usagef("give --project")
			}
			var prio *gen.Priority
			if priority != "" {
				p, err := cli.ParsePriority(priority)
				if err != nil {
					return usageError{err}
				}
				prio = &p
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			p, err := c.FindProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			in := gen.UsageReviewTaskRequest{ProjectId: p.Id, Priority: prio}
			if title != "" {
				in.Title = &title
			}
			if backlog {
				v := gen.UsageReviewTaskRequestState("backlog")
				in.State = &v
			}
			task, err := c.CreateUsageReviewTask(cmd.Context(), id, number, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(task)
			}
			_, _ = fmt.Fprintf(a.stdout, "task #%d: %s\n", task.Number, oneLine(task.Title))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "name or ID of the project (required)")
	f.StringVar(&title, "title", "", "title of the task instead of the one of the proposal")
	f.StringVar(&priority, "priority", "", "low, normal, high or urgent")
	f.BoolVar(&backlog, "backlog", false, "keep the task in the backlog")
	return cmd
}

func (a *app) usageReviewsSettings() *cobra.Command {
	var (
		weekly                             string
		clearRun                           bool
		provider, account, model, thinking string
	)
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show or change the weekly usage review and its run choice",
		Long: "Shows whether a review runs every week, on Monday at 06:00 UTC over the last 7 days, and what runs it.\n" +
			"--weekly on or off switches it. --provider and, optionally, --account, --model and --thinking set what runs a review. --clear-run removes that choice, so default_run takes it.\n" +
			"Every review costs tokens.",
		Example: "  windkraft usage-reviews settings --weekly on --provider claude",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			given := f.Changed("provider") || f.Changed("account") || f.Changed("model") || f.Changed("thinking")
			var change cli.UsageReviewChange
			switch weekly {
			case "":
			case "on", "off":
				v := weekly == "on"
				change.Weekly = &v
			default:
				return usagef("--weekly is on or off")
			}
			if given {
				if clearRun {
					return usagef("--clear-run takes no --provider, --account, --model or --thinking")
				}
				if provider == "" {
					return usagef("a run choice needs --provider: %s", strings.Join(cli.Programs, ", "))
				}
				run, err := cli.RunChoiceOf(provider, account, model, thinking)
				if err != nil {
					return usagef("--provider: %v", err)
				}
				change.Run = &run
			}
			change.ClearRun = clearRun
			c, err := a.client()
			if err != nil {
				return err
			}
			var s gen.Settings
			if change.Weekly != nil || change.Run != nil || change.ClearRun {
				s, err = c.SetUsageReview(cmd.Context(), change)
			} else {
				s, err = c.GetSettings(cmd.Context())
			}
			if err != nil {
				return err
			}
			review := gen.UsageReviewSettings{}
			if s.UsageReview != nil {
				review = *s.UsageReview
			}
			if a.output == "json" {
				return a.json(review)
			}
			state, run := "off", "default_run"
			if review.Weekly {
				state = "on"
			}
			if review.Run != nil {
				run = cli.FormatRunChoice(*review.Run)
			}
			_, _ = fmt.Fprintf(a.stdout, "weekly: %s\nrun: %s\n", state, run)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&weekly, "weekly", "", "on or off")
	f.BoolVar(&clearRun, "clear-run", false, "remove the run choice")
	runFlags(cmd, &provider, &account, &model, &thinking)
	return cmd
}

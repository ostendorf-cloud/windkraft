// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// maxTargetTasks is the most tasks one change of the target release takes.
const maxTargetTasks = 200

// releaseNote says how publishing assigns tasks.
const releaseNote = "Tasks are assigned by the time they were finished, which stands for the merge time. It was not checked against the tag."

func (a *app) releasesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "releases", Short: "Work with the releases of one project or all", Args: cobra.NoArgs, RunE: helpRun}
	cmd.AddCommand(a.releasesList(), a.releasesShow(), a.releasesPublish(), a.releasesCheck())
	return cmd
}

// releaseProject resolves the --project flag of a releases command.
func (a *app) releaseProject(ctx context.Context, project string) (*cli.Client, gen.Project, error) {
	if strings.TrimSpace(project) == "" {
		return nil, gen.Project{}, usagef("--project is required")
	}
	c, err := a.client()
	if err != nil {
		return nil, gen.Project{}, err
	}
	p, err := c.FindProject(ctx, project)
	return c, p, err
}

func projectFlag(cmd *cobra.Command, project *string) {
	cmd.Flags().StringVar(project, "project", "", "name or ID of the project (required)")
}

func (a *app) releasesList() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the releases of one project or of all with their progress",
		Long: "With --project it lists the releases of the project: next first, then the versions, highest first.\n" +
			"Without the flag it lists, of all projects, every release that is not published, the latest published version of each project " +
			"and older ones that need a decision: the unpublished ones by project, then the published ones, newest first. " +
			"Archived projects and older published versions that need no decision are left out.\n" +
			"Each line has the number of tasks done and in each open group. -o json prints the releases as the API returns them.",
		Example: "  windkraft releases list\n  windkraft releases list --project shop-api",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Only a missing flag lists all projects: an empty variable in a
			// script must not widen the list.
			if !cmd.Flags().Changed("project") {
				return a.listAllReleases(cmd.Context())
			}
			c, p, err := a.releaseProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			list, err := c.ListReleases(cmd.Context(), p.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(list)
			}
			if len(list) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "No releases.")
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, releaseColumns)
			for _, r := range list {
				_, _ = fmt.Fprintln(w, releaseLine(r.Release, r.PublishedAt, r.Counts))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "name or ID of the project (default all projects)")
	return cmd
}

const releaseColumns = "RELEASE\tPUBLISHED\tDONE\tLATE\tRUNNING\tWAITING\tNOT STARTED"

func releaseLine(release string, published *time.Time, c gen.ReleaseCounts) string {
	return fmt.Sprintf("%s\t%s\t%s\t%d\t%d\t%d\t%d", release, publishedText(published), progressText(c),
		c.Late, c.Running, c.Waiting, c.NotStarted)
}

func (a *app) listAllReleases(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	list, err := c.ListAllReleases(ctx)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(list)
	}
	if len(list) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No releases.")
		return nil
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "PROJECT\t"+releaseColumns)
	for _, r := range list {
		_, _ = fmt.Fprintf(w, "%s\t%s\n", oneLine(r.ProjectName), releaseLine(r.Release, r.PublishedAt, r.Counts))
	}
	return w.Flush()
}

func publishedText(at *time.Time) string {
	if at == nil {
		return "-"
	}
	return at.UTC().Format(time.RFC3339)
}

// progressText is "x of y": the done tasks of all tasks of the release.
func progressText(c gen.ReleaseCounts) string {
	return fmt.Sprintf("%d of %d", c.Done, c.Done+c.Late+c.Running+c.Waiting+c.NotStarted)
}

func (a *app) releasesShow() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "show <next|version>",
		Short: "Show what is done and what is missing for a release",
		Long: "Shows the tasks of a release by group: done, late, running, waiting and not started. Canceled tasks do not count.\n" +
			"Moved out lists the tasks that were taken out of the release, with their target now, who moved them and why.\n" +
			"In a published release everything outside done needs a decision: move it with `tasks target` or take it out with `tasks target --clear`.\n" +
			"Each group shows its first 50 tasks. A published release also shows how the assignment compares with the Git tags, see `releases check`. " +
			"While there is no result: " + releaseNote,
		Example: "  windkraft releases show --project shop-api next\n  windkraft releases show --project shop-api 0.9.0 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			release, err := cli.ParseRelease(args[0])
			if err != nil {
				return usageError{err}
			}
			c, p, err := a.releaseProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			r, err := c.GetRelease(cmd.Context(), p.Id, release)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			return a.printRelease(r)
		},
	}
	projectFlag(cmd, &project)
	return cmd
}

func (a *app) printRelease(r gen.ReleaseDetail) error {
	_, _ = fmt.Fprintf(a.stdout, "%s  %s done\n", r.Release, progressText(r.Counts))
	if r.PublishedAt != nil {
		_, _ = fmt.Fprintf(a.stdout, "published %s\n", publishedText(r.PublishedAt))
		if err := a.printTagCheck(r.Release, r.TagCheck); err != nil {
			return err
		}
	}
	groups := []struct {
		name  string
		count int
		tasks []gen.TaskSummary
	}{
		{"Done", r.Counts.Done, r.Groups.Done},
		{"Late", r.Counts.Late, r.Groups.Late},
		{"Running", r.Counts.Running, r.Groups.Running},
		{"Waiting", r.Counts.Waiting, r.Groups.Waiting},
		{"Not started", r.Counts.NotStarted, r.Groups.NotStarted},
	}
	for _, g := range groups {
		if g.count == 0 {
			continue
		}
		_, _ = fmt.Fprintf(a.stdout, "\n%s (%d)\n", g.name, g.count)
		w := a.table()
		for _, t := range g.tasks {
			_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\n", t.Number, t.State, t.Priority, releaseText(t.TargetRelease, t.ReleasedIn), taskTitle(t))
		}
		if err := w.Flush(); err != nil {
			return err
		}
		if g.count > len(g.tasks) {
			_, _ = fmt.Fprintf(a.stdout, "showing %d of %d; `tasks list --release %s` lists more\n", len(g.tasks), g.count, r.Release)
		}
	}
	return a.printMovedOut(r.MovedOut)
}

// printMovedOut lists what was taken out of a release.
func (a *app) printMovedOut(moved []gen.MovedOutTask) error {
	if len(moved) == 0 {
		return nil
	}
	_, _ = fmt.Fprintf(a.stdout, "\nMoved out (%d)\n", len(moved))
	w := a.table()
	for _, m := range moved {
		by := "orchestrator"
		if !m.MovedBy.ByOrchestrator && m.MovedBy.User != nil {
			by = oneLine(m.MovedBy.User.GithubLogin)
		}
		reason := "no reason recorded"
		if m.Reason != nil {
			reason = oneLine(*m.Reason)
		}
		_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\n",
			m.Task.Number, releaseText(m.Task.TargetRelease, m.Task.ReleasedIn), by, taskTitle(m.Task), reason)
	}
	return w.Flush()
}

// tagCheckFailures says why a release is not checked, and what helps.
var tagCheckFailures = map[gen.ReleaseTagCheckFailure]string{
	gen.ReleaseTagCheckFailureNotInstalled: "the GitHub App is not installed on the repository",
	gen.ReleaseTagCheckFailureNoPermission: "the GitHub App lacks the permission Pull requests: read",
	gen.ReleaseTagCheckFailureNoTag:        "the version has no tag X.Y.Z or vX.Y.Z",
	gen.ReleaseTagCheckFailureTooLarge:     "the repository needs more requests than one check may make",
	gen.ReleaseTagCheckFailureUnreadable:   "GitHub could not be read",
}

// tagSkipReasons says why a task is not checked.
var tagSkipReasons = map[gen.ReleaseTagSkipReason]string{
	gen.ReleaseTagSkipReasonNoPullRequest:   "no pull request",
	gen.ReleaseTagSkipReasonOtherRepository: "pull request of another repository",
	gen.ReleaseTagSkipReasonNotMerged:       "pull request not merged",
	gen.ReleaseTagSkipReasonUnreadable:      "pull request or commit not readable",
}

// printTagCheck prints how the assignment of a published release compares with
// the Git tags.
func (a *app) printTagCheck(version string, c gen.ReleaseTagCheck) error {
	if c.State != gen.ReleaseTagCheckStateDone {
		_, _ = fmt.Fprintln(a.stdout, releaseNote)
		switch {
		// Without the App nothing reads the tags of a check that still waits.
		case c.Available && c.State == gen.ReleaseTagCheckStatePending:
			_, _ = fmt.Fprintln(a.stdout, "Tag check: pending, the tags are being read.")
		case c.State == gen.ReleaseTagCheckStateFailed:
			reason := "unknown reason"
			if c.Reason != nil {
				reason = cmp.Or(tagCheckFailures[*c.Reason], oneLine(string(*c.Reason)))
			}
			_, _ = fmt.Fprintf(a.stdout, "Tag check: failed, the release is not checked: %s.\n", reason)
		case c.Available:
			_, _ = fmt.Fprintln(a.stdout, "Tag check: none yet, ask for one with `releases check`.")
		default:
			_, _ = fmt.Fprintln(a.stdout, "Tag check: not available, the server has no GitHub App.")
		}
		return nil
	}
	at := "-"
	if c.CheckedAt != nil {
		at = publishedText(c.CheckedAt)
	}
	_, _ = fmt.Fprintf(a.stdout, "Tag check: done %s: %d matching, %d different, %d not checked\n", at, c.Counts.Matching, c.Counts.Different, c.Counts.NotChecked)
	if c.Counts.Different > 0 {
		_, _ = fmt.Fprintf(a.stdout, "\nTag and assignment differ (%d)\n", c.Counts.Different)
		w := a.table()
		for _, d := range c.Differences {
			assigned := "Finished, not contained"
			if d.ReleasedIn != nil {
				assigned = "Released in " + oneLine(*d.ReleasedIn)
			}
			tag := "in no version tag"
			if d.TagVersion != nil {
				tag = "first tag " + oneLine(*d.TagVersion)
			}
			_, _ = fmt.Fprintf(w, "#%d\t%s, %s\t%s\n", d.Number, assigned, tag, oneLine(d.Title))
		}
		if err := w.Flush(); err != nil {
			return err
		}
		if c.Counts.Different > len(c.Differences) {
			_, _ = fmt.Fprintf(a.stdout, "showing %d of %d\n", len(c.Differences), c.Counts.Different)
		}
	}
	if c.Counts.NotChecked > 0 {
		_, _ = fmt.Fprintf(a.stdout, "\nNot checked (%d)\n", c.Counts.NotChecked)
		w := a.table()
		for _, s := range c.NotChecked {
			_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\n", s.Number, cmp.Or(tagSkipReasons[s.Reason], oneLine(string(s.Reason))), oneLine(s.Title))
		}
		if err := w.Flush(); err != nil {
			return err
		}
		if c.Counts.NotChecked > len(c.NotChecked) {
			_, _ = fmt.Fprintf(a.stdout, "showing %d of %d\n", len(c.NotChecked), c.Counts.NotChecked)
		}
	}
	_, _ = fmt.Fprintf(a.stdout, "A fix that was cherry-picked is not found. Run `releases check %s` to compare again.\n", version)
	return nil
}

func (a *app) releasesCheck() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "check <version>",
		Short: "Compare a published version with the Git tags",
		Long: "Asks the server to compare which tasks a published version contains with the version tags X.Y.Z and vX.Y.Z of the repository. " +
			"The server reads GitHub through its GitHub App. Nothing of a task or a release changes.\n" +
			"It prints the release and does not wait: `releases show` has the result.",
		Example: "  windkraft releases check --project shop-api 0.9.0",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := cli.ParseVersion(args[0])
			if err != nil {
				return usageError{err}
			}
			c, p, err := a.releaseProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			r, err := c.CheckRelease(cmd.Context(), p.Id, version)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			if err := a.printRelease(r); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(a.stdout, "\nThe check was asked for. `windkraft releases show --project %s %s` has the result.\n", p.Id, version)
			return nil
		},
	}
	projectFlag(cmd, &project)
	return cmd
}

// releaseText is the release of a task on one line: the version that contains
// it, else its target, and both when they differ.
func releaseText(target, released *string) string {
	switch {
	case released != nil && target != nil && *target != *released:
		return oneLine(*released) + " (planned " + oneLine(*target) + ")"
	case released != nil:
		return oneLine(*released)
	case target != nil:
		return oneLine(*target)
	default:
		return "-"
	}
}

func (a *app) releasesPublish() *cobra.Command {
	var project, publishedAt string
	cmd := &cobra.Command{
		Use:   "publish <version>",
		Short: "Say that a version is published; this cannot be undone",
		Long: "Records that a version is published. It cannot be undone. A release workflow can call it after it published the release.\n" +
			"A new highest version takes over every next, and the finished tasks of the project get the version as their real one. Unfinished tasks keep their target and need a decision.\n" +
			"Repeating the call is safe. --published-at names when the version was published, when that was not now. Record older versions first.\n" +
			"Tasks are assigned by the time they were finished, which stands for the merge time. A server with the GitHub App then compares this with the Git tags; `releases show` has the result.",
		Example: "  windkraft releases publish --project shop-api 0.9.0\n  windkraft releases publish --project shop-api v0.9.0 --published-at 2026-12-22T09:00:00Z",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := cli.ParseVersion(args[0])
			if err != nil {
				return usageError{err}
			}
			var at *time.Time
			if publishedAt != "" {
				t, err := time.Parse(time.RFC3339, publishedAt)
				if err != nil {
					return usagef("--published-at is %q: use RFC 3339, such as 2026-12-22T09:00:00Z", publishedAt)
				}
				at = &t
			}
			c, p, err := a.releaseProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			r, err := c.PublishRelease(cmd.Context(), p.Id, version, at)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			return a.printRelease(r)
		},
	}
	projectFlag(cmd, &project)
	cmd.Flags().StringVar(&publishedAt, "published-at", "", "when the version was published, as RFC 3339 (default now)")
	return cmd
}

func (a *app) tasksTarget() *cobra.Command {
	var (
		release string
		clearIt bool
	)
	cmd := &cobra.Command{
		Use:   "target <id|number>... (--release <next|X.Y.Z> | --clear)",
		Short: "Set or clear the target release of tasks",
		Long: "Sets the release tasks are planned for, or clears it with --clear. It works in every state, also on finished tasks.\n" +
			"All named tasks change or none. -o json prints the tasks as the API returns them.",
		Example: "  windkraft tasks target 42 43 --release next\n  windkraft tasks target 42 --release 0.9.0\n  windkraft tasks target 42 --clear",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("release") == clearIt {
				return usagef("use --release or --clear, exactly one of them")
			}
			if len(args) > maxTargetTasks {
				return usagef("name at most %d tasks", maxTargetTasks)
			}
			var target *string
			if !clearIt {
				v, err := cli.ParseRelease(release)
				if err != nil {
					return usageError{err}
				}
				target = &v
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ids := make([]uuid.UUID, 0, len(args))
			for _, ref := range args {
				t, err := c.FindTask(cmd.Context(), ref)
				if err != nil {
					return fmt.Errorf("task %s: %w", ref, err)
				}
				ids = append(ids, t.Id)
			}
			items, err := c.SetTargetRelease(cmd.Context(), ids, target)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(items)
			}
			for _, t := range items {
				if target == nil {
					_, _ = fmt.Fprintf(a.stdout, "Took task #%d out of its release\n", t.Number)
				} else {
					_, _ = fmt.Fprintf(a.stdout, "Planned task #%d for %s\n", t.Number, *target)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&release, "release", "", "next or a version such as 0.9.0")
	cmd.Flags().BoolVar(&clearIt, "clear", false, "take the tasks out of their release")
	return cmd
}

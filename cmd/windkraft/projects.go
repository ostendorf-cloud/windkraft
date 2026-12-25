// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) projectsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "List, show, create and change projects, and lift a merge hold",
		Long: "A project is a repository with a workflow and the runners that may work on it. These commands list the projects, show one, create one and change one. lift-merge-hold lets the merges go on while the default branch is red.\n" +
			"A project is named by its ID or its name. show and update also find an archived project by name.\n" +
			"windkraft priority-groups lists the priority groups a project can be in.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.projectsListCommand(), a.projectsShow(), a.projectsCreate(), a.projectsUpdate(), a.projectsLiftMergeHold(), a.projectsConcept())
	return cmd
}

func (a *app) projectsListCommand() *cobra.Command {
	var archived bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the projects: ID and name",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.projectsList(cmd.Context(), archived) },
	}
	cmd.Flags().BoolVar(&archived, "archived", false, "list the archived projects")
	return cmd
}

func (a *app) projectsList(ctx context.Context, archived bool) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	projects, err := c.ListProjects(ctx, archived)
	if err != nil {
		return err
	}
	if a.output == "json" {
		if projects == nil {
			projects = []gen.Project{}
		}
		return a.json(projects)
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "ID\tNAME")
	for _, p := range projects {
		_, _ = fmt.Fprintf(w, "%s\t%s\n", p.Id, oneLine(p.Name))
	}
	return w.Flush()
}

func (a *app) projectsShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id|name>",
		Short: "Show a project",
		Long: "Shows the repository, the default branch, the workflow, the runners, the visibility, the default ask level, the push rule and whether the project is archived, and its priority group.\n" +
			"The project is named by ID or name, also when it is archived. -o json prints the project as the API returns it.",
		Example: "  windkraft projects show shop-api\n  windkraft projects show shop-api -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			p, err := c.FindAnyProject(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(p)
			}
			group := "none"
			if p.PriorityGroupId != nil {
				g, err := c.FindPriorityGroup(cmd.Context(), p.PriorityGroupId.String())
				if err != nil {
					return err
				}
				group = fmt.Sprintf("%d, %s", g.Position, oneLine(g.Name))
			}
			a.printProject(p, group)
			return nil
		},
	}
}

func (a *app) printProject(p gen.Project, group string) {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
	row("ID", p.Id.String())
	row("name", oneLine(p.Name))
	row("repository", oneLine(p.RepositoryUrl))
	row("default branch", oneLine(p.DefaultBranch))
	row("workflow", p.WorkflowId.String())
	runners := "every runner"
	if len(p.RunnerIds) > 0 {
		ids := make([]string, len(p.RunnerIds))
		for i, id := range p.RunnerIds {
			ids[i] = id.String()
		}
		runners = strings.Join(ids, ", ")
	}
	row("runners", runners)
	row("priority group", group)
	row("private", fmt.Sprint(p.Private))
	row("archived", fmt.Sprint(p.Archived))
	row("default ask level", oneLine(string(p.DefaultAskLevel)))
	row("require sign-off", fmt.Sprint(p.PushRule.RequireSignoff))
	row("require signature", fmt.Sprint(p.PushRule.RequireSignature))
	blocked := "none"
	if len(p.PushRule.BlockedPaths) > 0 {
		blocked = oneLine(strings.Join(p.PushRule.BlockedPaths, ", "))
	}
	row("blocked paths", blocked)
	row("created", p.CreatedAt.UTC().Format(time.RFC3339))
	row("updated", p.UpdatedAt.UTC().Format(time.RFC3339))
	if c := p.DefaultBranchChecks; c != nil {
		row("branch checks", oneLine(string(c.State))+", seen "+c.CheckedAt.UTC().Format(time.RFC3339))
		if c.Error != nil {
			row("last look", oneLine(*c.Error))
		}
		if h := c.MergeHold; h != nil {
			held := "held since " + h.Since.UTC().Format(time.RFC3339)
			if h.LiftedAt != nil {
				held = "hold lifted " + h.LiftedAt.UTC().Format(time.RFC3339)
			}
			row("merges", held)
			if h.RepairTaskNumber != nil {
				row("repair task", fmt.Sprint(*h.RepairTaskNumber))
			}
		}
		for _, r := range c.RedChecks {
			row("red check", strings.TrimSpace(oneLine(r.Name)+"  "+oneLine(r.Url)))
		}
	}
	_ = w.Flush()
}

func (a *app) projectsLiftMergeHold() *cobra.Command {
	return &cobra.Command{
		Use:   "lift-merge-hold <id|name>",
		Short: "Let the merges of a project go on while its default branch is red",
		Long: "While a check of the default branch is red, windkraft holds the merges of the project. This command lifts the current hold. " +
			"The lift covers the checks that are red now, until the branch is green. A check with another name that turns red holds the merges again.\n" +
			"-o json prints the project as the API returns it.",
		Example: "  windkraft projects lift-merge-hold shop-api",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			p, err := c.FindProject(ctx, args[0])
			if err != nil {
				return err
			}
			out, err := c.LiftMergeHold(ctx, p.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, _ = fmt.Fprintf(a.stdout, "Lifted the merge hold of project %s (%s)\n", oneLine(out.Name), out.Id)
			return nil
		},
	}
}

func (a *app) projectsCreate() *cobra.Command {
	var (
		repositoryURL, workflow, branch, askLevel string
		runners, blockedPaths                     []string
		private, signoff, signature               bool
	)
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a project",
		Long: "Creates a project with a repository and a workflow. --repository-url and --workflow are required. --workflow takes the ID or the name of a workflow.\n" +
			"A flag you leave out is not sent, so the server default applies: the branch main, every runner, a public repository and the ask level everything. --runner repeats and takes the ID or the name of a runner. --ask-level is everything or owner_decisions.\n" +
			"--require-signoff, --require-signature and --blocked-path set the push rule of the project. --blocked-path repeats and takes a pattern written like a line of a .gitignore file.\n" +
			"-o json prints the new project as the API returns it.",
		Example: "  windkraft projects create shop-api --repository-url git@github.com:example/shop-api.git --workflow default\n" +
			"  windkraft projects create blog --repository-url https://github.com/example/blog.git --workflow default --default-branch trunk --runner workstation --private",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			switch {
			case name == "":
				return usagef("the name is empty")
			case strings.TrimSpace(repositoryURL) == "":
				return usagef("--repository-url is required")
			case strings.TrimSpace(workflow) == "":
				return usagef("--workflow is required")
			}
			in := gen.ProjectCreate{Name: name, RepositoryUrl: strings.TrimSpace(repositoryURL)}
			f := cmd.Flags()
			if f.Changed("default-branch") {
				in.DefaultBranch = &branch
			}
			if f.Changed("private") {
				in.Private = &private
			}
			if f.Changed("ask-level") {
				l, err := cli.ParseAskLevel(askLevel)
				if err != nil {
					return usageError{err}
				}
				in.DefaultAskLevel = &l
			}
			if f.Changed("require-signoff") || f.Changed("require-signature") || f.Changed("blocked-path") {
				rule := gen.PushRuleWrite{}
				if f.Changed("require-signoff") {
					rule.RequireSignoff = &signoff
				}
				if f.Changed("require-signature") {
					rule.RequireSignature = &signature
				}
				if f.Changed("blocked-path") {
					rule.BlockedPaths = &blockedPaths
				}
				in.PushRule = &rule
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if in.WorkflowId, err = c.WorkflowID(ctx, workflow); err != nil {
				return err
			}
			if len(runners) > 0 {
				ids, err := a.findRunners(ctx, runners)
				if err != nil {
					return err
				}
				in.RunnerIds = &ids
			}
			p, err := c.CreateProject(ctx, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(p)
			}
			_, _ = fmt.Fprintf(a.stdout, "Created project %s (%s)\n", oneLine(p.Name), p.Id)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&repositoryURL, "repository-url", "", "the repository on GitHub, in the SSH or the HTTPS form (required)")
	f.StringVar(&workflow, "workflow", "", "the ID or the name of the workflow (required)")
	f.StringVar(&branch, "default-branch", "", "the default branch (server default: main)")
	f.StringArrayVar(&runners, "runner", nil, "a runner that may work on the project, by ID or name; repeat for more (server default: every runner)")
	f.BoolVar(&private, "private", false, "the repository is private (server default: public)")
	f.StringVar(&askLevel, "ask-level", "", "how much agents ask: everything or owner_decisions (server default: everything)")
	f.BoolVar(&signoff, "require-signoff", false, "push only commits with a Signed-off-by line (server default: off)")
	f.BoolVar(&signature, "require-signature", false, "push only signed commits (server default: off)")
	f.StringArrayVar(&blockedPaths, "blocked-path", nil, "a pattern of paths no commit may change; repeat for more")
	return cmd
}

func (a *app) projectsUpdate() *cobra.Command {
	var (
		name, repositoryURL, workflow, branch, askLevel string
		runners, blockedPaths                           []string
		allRunners, private, archive, unarchive         bool
		priorityGroup                                   string
		noPriorityGroup                                 bool
		signoff, signature, noBlockedPaths              bool
	)
	cmd := &cobra.Command{
		Use:   "update <id|name>",
		Short: "Change a project",
		Long: "Changes only the fields you give a flag for. Everything else stays as it is. Give at least one flag.\n" +
			"--runner repeats and replaces the list of runners. --all-runners lets every runner work on the project. --private=false makes the project public. --archive and --unarchive exclude each other. --priority-group puts the project into a group, --no-priority-group takes it out; they exclude each other.\n" +
			"--require-signoff, --require-signature and --blocked-path change the push rule, and a part you give no flag for stays. --blocked-path repeats and replaces the list, --no-blocked-paths empties it.\n" +
			"A new workflow applies to every task of the project that has not started. An active one on a step the new workflow lacks moves to needs_attention. A started task keeps its revision. The server refuses to archive a project and to change its repository URL while a task of it is open. The server's message is printed as it comes.\n" +
			"With the token of the orchestrator only --workflow, or the priority group alone, can be given, each with --log-reason. By default the change waits for a person, and a workflow that takes away a step or a merge of a person always does.\n" +
			"-o json prints the changed project as the API returns it.",
		Example: "  windkraft projects update shop-api --ask-level owner_decisions\n" +
			"  windkraft projects update shop-api --runner workstation --runner laptop\n" +
			"  windkraft projects update shop-api --all-runners --private=false\n" +
			"  windkraft projects update old --unarchive",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var in gen.ProjectUpdate
			given := 0
			for _, n := range []string{"name", "repository-url", "default-branch", "workflow", "runner", "all-runners", "private", "ask-level", "archive", "unarchive", "require-signoff", "require-signature", "blocked-path", "no-blocked-paths"} {
				if f.Changed(n) {
					given++
				}
			}
			grouped := f.Changed("priority-group") || f.Changed("no-priority-group")
			switch {
			case f.Changed("priority-group") && f.Changed("no-priority-group"):
				return usagef("--priority-group and --no-priority-group exclude each other")
			case f.Changed("no-priority-group") && !noPriorityGroup:
				return usagef("--no-priority-group takes no value: use --priority-group to put the project into a group")
			case given == 0 && !grouped:
				return usagef("give at least one flag that says what to change")
			case f.Changed("archive") && f.Changed("unarchive"):
				return usagef("--archive and --unarchive exclude each other")
			case f.Changed("runner") && f.Changed("all-runners"):
				return usagef("--runner and --all-runners exclude each other")
			case f.Changed("blocked-path") && f.Changed("no-blocked-paths"):
				return usagef("--blocked-path and --no-blocked-paths exclude each other")
			case f.Changed("no-blocked-paths") && !noBlockedPaths:
				return usagef("--no-blocked-paths takes no value")
			}
			if f.Changed("name") {
				in.Name = &name
			}
			if f.Changed("repository-url") {
				in.RepositoryUrl = &repositoryURL
			}
			if f.Changed("default-branch") {
				in.DefaultBranch = &branch
			}
			if f.Changed("private") {
				in.Private = &private
			}
			if f.Changed("ask-level") {
				l, err := cli.ParseAskLevel(askLevel)
				if err != nil {
					return usageError{err}
				}
				in.DefaultAskLevel = &l
			}
			switch {
			case f.Changed("archive") && !archive, f.Changed("unarchive") && !unarchive:
				return usagef("--archive and --unarchive take no value: use --unarchive to bring a project back")
			case archive:
				in.Archived = &archive
			case unarchive:
				back := false
				in.Archived = &back
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			// Two requests: the first would become a proposal and the second be lost.
			if grouped && given > 0 && c.Orchestrates() {
				return usagef("give the priority group alone")
			}
			ctx := cmd.Context()
			p, err := c.FindAnyProject(ctx, args[0])
			if err != nil {
				return err
			}
			if f.Changed("workflow") {
				id, err := c.WorkflowID(ctx, workflow)
				if err != nil {
					return err
				}
				in.WorkflowId = &id
			}
			switch {
			case allRunners && f.Changed("all-runners"):
				none := []uuid.UUID{}
				in.RunnerIds = &none
			case f.Changed("runner"):
				ids, err := a.findRunners(ctx, runners)
				if err != nil {
					return err
				}
				in.RunnerIds = &ids
			}
			if f.Changed("require-signoff") || f.Changed("require-signature") || f.Changed("blocked-path") || f.Changed("no-blocked-paths") {
				// The API replaces the whole rule, so the parts without a flag are sent as they are.
				rule := gen.PushRuleWrite{
					RequireSignoff: &p.PushRule.RequireSignoff, RequireSignature: &p.PushRule.RequireSignature, BlockedPaths: &p.PushRule.BlockedPaths,
				}
				if f.Changed("require-signoff") {
					rule.RequireSignoff = &signoff
				}
				if f.Changed("require-signature") {
					rule.RequireSignature = &signature
				}
				switch {
				case noBlockedPaths:
					rule.BlockedPaths = &[]string{}
				case f.Changed("blocked-path"):
					rule.BlockedPaths = &blockedPaths
				}
				in.PushRule = &rule
			}
			// The group is looked up first, so an unknown name changes nothing.
			var group *uuid.UUID
			if f.Changed("priority-group") {
				g, err := c.FindPriorityGroup(ctx, priorityGroup)
				if err != nil {
					return err
				}
				group = &g.Id
			}
			out := p
			if given > 0 {
				if out, err = c.UpdateProject(ctx, p.Id, in); err != nil {
					return err
				}
			}
			if grouped {
				if out, err = c.SetProjectPriorityGroup(ctx, p.Id, group); err != nil {
					if given > 0 {
						return fmt.Errorf("the other changes are saved, the priority group is not: %w", err)
					}
					return err
				}
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, _ = fmt.Fprintf(a.stdout, "Changed project %s (%s)\n", oneLine(out.Name), out.Id)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "the new name")
	f.StringVar(&repositoryURL, "repository-url", "", "the new repository URL")
	f.StringVar(&branch, "default-branch", "", "the new default branch")
	f.StringVar(&workflow, "workflow", "", "the ID or the name of the new workflow")
	f.StringArrayVar(&runners, "runner", nil, "a runner that may work on the project, by ID or name; repeat for more; replaces the list")
	f.BoolVar(&allRunners, "all-runners", false, "let every runner work on the project")
	f.BoolVar(&private, "private", false, "the repository is private; --private=false makes it public")
	f.StringVar(&askLevel, "ask-level", "", "how much agents ask: everything or owner_decisions")
	f.BoolVar(&archive, "archive", false, "archive the project")
	f.BoolVar(&unarchive, "unarchive", false, "bring an archived project back")
	f.BoolVar(&signoff, "require-signoff", false, "push only commits with a Signed-off-by line; =false turns it off")
	f.BoolVar(&signature, "require-signature", false, "push only signed commits; =false turns it off")
	f.StringArrayVar(&blockedPaths, "blocked-path", nil, "a pattern of paths no commit may change; repeat for more; replaces the list")
	f.BoolVar(&noBlockedPaths, "no-blocked-paths", false, "block no path")
	f.StringVar(&priorityGroup, "priority-group", "", "the ID or the name of the priority group")
	f.BoolVar(&noPriorityGroup, "no-priority-group", false, "take the project out of its priority group")
	return cmd
}

// findRunners resolves runners named by ID or by name, in the order given.
func (a *app) findRunners(ctx context.Context, refs []string) ([]uuid.UUID, error) {
	c, err := a.client()
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		id, err := c.RunnerID(ctx, ref)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

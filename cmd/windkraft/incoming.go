// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func (a *app) sourcesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "Work with your sources of incoming issues",
		Long: "A source is the issues of one GitHub repository or of one Linear team. An issue of a source becomes an incoming item.\n" +
			"Your sources and their items are only yours. You must be able to read the repository or team.\n" +
			"A rule starts a task by itself when the issue has one of the labels or its author is in the list. Without a rule every item waits.\n" +
			"The task of a rule waits in the backlog unless the workflow of the project has a triage approval.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.sourcesList(), a.sourcesShow(), a.sourcesCreate(), a.sourcesUpdate(), a.sourcesDelete())
	return cmd
}

func sourceID(v string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(v))
	if err != nil {
		return uuid.Nil, usagef("%q is not the ID of a source: `windkraft sources list` shows the IDs", oneLine(v))
	}
	return id, nil
}

// place names where the issues of a source come from.
func place(s gen.Source) string {
	if s.Repository != nil {
		return *s.Repository
	}
	out := ""
	if s.TeamId != nil {
		out = "team " + *s.TeamId
	}
	if s.LinearProjectId != nil && *s.LinearProjectId != "" {
		out += " project " + *s.LinearProjectId
	}
	return out
}

func (a *app) printSource(s gen.Source) error {
	if a.output == "json" {
		return a.json(s)
	}
	w := a.table()
	_, _ = fmt.Fprintf(w, "ID\t%s\nNAME\t%s\nKIND\t%s\nPLACE\t%s\nPROJECT\t%s\nENABLED\t%t\nSTART LABELS\t%s\nSTART AUTHORS\t%s\n",
		s.Id, oneLine(s.Name), s.Kind, oneLine(place(s)), s.ProjectId, s.Enabled,
		oneLine(strings.Join(s.StartLabels, ", ")), oneLine(strings.Join(s.StartAuthors, ", ")))
	return w.Flush()
}

func (a *app) sourcesList() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List your sources",
		Example: "  windkraft sources list --output json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListSources(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tKIND\tENABLED\tPLACE\tNAME")
			for _, s := range list.Items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%t\t%s\t%s\n", s.Id, s.Kind, s.Enabled, oneLine(place(s)), oneLine(s.Name))
			}
			return w.Flush()
		},
	}
}

func (a *app) sourcesShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Show a source with its rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := sourceID(args[0])
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			s, err := c.GetSource(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.printSource(s)
		},
	}
}

// sourceFlags are the fields that create and update share.
type sourceFlags struct {
	name, project, repository, team, linearProject string
	labels, authors                                []string
}

func (f *sourceFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.name, "name", "", "name of the source")
	fl.StringVar(&f.project, "project", "", "ID or name of the project that gets the tasks")
	fl.StringVar(&f.repository, "repository", "", "GitHub repository as owner/repo")
	fl.StringVar(&f.team, "team", "", "ID of the Linear team")
	fl.StringVar(&f.linearProject, "linear-project", "", "ID of the Linear project that narrows the team")
	fl.StringArrayVar(&f.labels, "start-label", nil, "an issue with this label starts a task by itself, repeatable")
	fl.StringArrayVar(&f.authors, "start-author", nil, "an issue of this author starts a task by itself, a GitHub login or a Linear email, repeatable")
}

// given returns the value of a flag, or nil when the person did not give it.
func given[T any](cmd *cobra.Command, flag string, v T) *T {
	if !cmd.Flags().Changed(flag) {
		return nil
	}
	return &v
}

func (a *app) sourcesCreate() *cobra.Command {
	var (
		f    sourceFlags
		kind string
		off  bool
	)
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a source",
		Long:  "Adds a source. You must be able to read its repository or team. A GitHub source needs --repository and takes the project with that repository when --project is missing. A Linear source needs --team and --project.",
		Example: "  windkraft sources add --kind github --name Web --repository owner/repo --start-label agent\n" +
			"  windkraft sources add --kind linear --name Engineering --team <team-id> --project web",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			k := gen.SourceKind(strings.ToLower(strings.TrimSpace(kind)))
			if k != gen.Github && k != gen.Linear {
				return usagef("--kind is %q: use github or linear", oneLine(kind))
			}
			if strings.TrimSpace(f.name) == "" {
				return usagef("--name is missing")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in := gen.SourceCreate{
				Kind: k, Name: f.name,
				Repository:      given(cmd, "repository", f.repository),
				TeamId:          given(cmd, "team", f.team),
				LinearProjectId: given(cmd, "linear-project", f.linearProject),
				StartLabels:     given(cmd, "start-label", f.labels),
				StartAuthors:    given(cmd, "start-author", f.authors),
			}
			if off {
				enabled := false
				in.Enabled = &enabled
			}
			if f.project != "" {
				p, err := c.FindProject(cmd.Context(), f.project)
				if err != nil {
					return err
				}
				in.ProjectId = &p.Id
			}
			s, err := c.CreateSource(cmd.Context(), in)
			if err != nil {
				return err
			}
			return a.printSource(s)
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&kind, "kind", "", "github or linear")
	cmd.Flags().BoolVar(&off, "disabled", false, "add the source switched off")
	return cmd
}

func (a *app) sourcesUpdate() *cobra.Command {
	var (
		f                        sourceFlags
		enable, disable, noRules bool
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change a source",
		Long:  "Changes the fields that are given. --start-label and --start-author replace their list. --no-start-rule empties both, so every item waits. The repository of a source with items cannot change.",
		Example: "  windkraft sources update <id> --disable\n" +
			"  windkraft sources update <id> --start-label agent --start-label bug",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := sourceID(args[0])
			if err != nil {
				return err
			}
			if enable && disable {
				return usagef("use --enable or --disable, not both")
			}
			if noRules && (len(f.labels) > 0 || len(f.authors) > 0) {
				return usagef("--no-start-rule cannot go with --start-label or --start-author")
			}
			if cmd.Flags().NFlag() == 0 {
				return usagef("nothing to change: give at least one flag")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in := gen.SourceUpdate{
				Name:            given(cmd, "name", f.name),
				Repository:      given(cmd, "repository", f.repository),
				TeamId:          given(cmd, "team", f.team),
				LinearProjectId: given(cmd, "linear-project", f.linearProject),
				StartLabels:     given(cmd, "start-label", f.labels),
				StartAuthors:    given(cmd, "start-author", f.authors),
			}
			if noRules {
				in.StartLabels, in.StartAuthors = &[]string{}, &[]string{}
			}
			if enable || disable {
				in.Enabled = &enable
			}
			if f.project != "" {
				p, err := c.FindProject(cmd.Context(), f.project)
				if err != nil {
					return err
				}
				in.ProjectId = &p.Id
			}
			s, err := c.UpdateSource(cmd.Context(), id, in)
			if err != nil {
				return err
			}
			return a.printSource(s)
		},
	}
	f.add(cmd)
	cmd.Flags().BoolVar(&enable, "enable", false, "switch the source on")
	cmd.Flags().BoolVar(&disable, "disable", false, "switch the source off")
	cmd.Flags().BoolVar(&noRules, "no-start-rule", false, "start nothing by itself")
	return cmd
}

func (a *app) sourcesDelete() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a source that has no items",
		Long:  "Deletes a source that has no items. A source with items can only be switched off: `windkraft sources update <id> --disable`.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := sourceID(args[0])
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			if err := c.DeleteSource(cmd.Context(), id); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]any{"deleted": id})
			}
			_, err = fmt.Fprintf(a.stdout, "Deleted the source %s\n", id)
			return err
		},
	}
}

func (a *app) incomingCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "incoming",
		Short: "Read the issues that came in",
		Long:  "Lists the items your sources made of issues. A person starts or ignores a waiting item in the web app: there is no command for it.",
		Args:  cobra.NoArgs,
		RunE:  helpRun,
	}
	cmd.AddCommand(a.incomingList())
	return cmd
}

func (a *app) incomingList() *cobra.Command {
	var (
		state string
		limit int
	)
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List incoming items, newest first",
		Example: "  windkraft incoming list\n  windkraft incoming list --state all --output json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			filter := gen.IncomingState(strings.ToLower(strings.TrimSpace(state)))
			switch filter {
			case gen.IncomingStateWaiting, gen.IncomingStateStarted, gen.IncomingStateIgnored:
			case "all":
				filter = ""
			default:
				return usagef("--state is %q: use waiting, started, ignored or all", oneLine(state))
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListIncomingItems(cmd.Context(), filter, limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(list.Items)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ISSUE\tSTATE\tSOURCE\tAUTHOR\tTITLE\tURL")
			for _, i := range list.Items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", oneLine(i.NumberLabel), i.State, oneLine(i.SourceName), oneLine(i.Author), oneLine(i.Title), oneLine(i.Url))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&state, "state", "waiting", "waiting, started, ignored or all")
	cmd.Flags().IntVar(&limit, "limit", 50, "most items to list")
	return cmd
}

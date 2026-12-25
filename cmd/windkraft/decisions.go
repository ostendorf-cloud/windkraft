// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) decisionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "decisions",
		Short: "List, search and read the decision records of the repositories",
		Long: "The decision records are the files in decisions/ on the default branch of the repositories of the projects. These commands only read: a record changes by a pull request. " +
			"A runner reports the files when it prepares a repository for a run, so a copy is as new as the last such run. " +
			"The records of the project that the settings name bind every project: their scope is global.\n" +
			"windkraft projects concept shows the concept of a project.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	var list, search decisionFlags
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List the decision records, global first",
		Long: "Lists the records of every project that is not archived, or with --project those of a project and the global ones. --scope is global or project. --status repeats: proposed, accepted, superseded or retired. Only an accepted record binds.\n" +
			"-o json prints the records as the API returns them, without their text.",
		Example: "  windkraft decisions list --project shop-api --status accepted",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.decisionsList(cmd.Context(), list, "") },
	}
	list.add(listCmd)
	searchCmd := &cobra.Command{
		Use:   "search <words>",
		Short: "Search the titles and texts of the decision records",
		Long: "Prints the best matches first, at most 200. A phrase in quotes, or and -word work as in a web search. Put a -word inside quotes with the other words, such as \"session -store\": on its own the shell command reads it as a flag. The flags narrow the search as in decisions list.\n" +
			"-o json prints the records as the API returns them, without their text.",
		Example: "  windkraft decisions search session store\n  windkraft decisions search migration --scope global",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			words := strings.TrimSpace(strings.Join(args, " "))
			if words == "" {
				return usagef("the words are empty")
			}
			return a.decisionsList(cmd.Context(), search, words)
		},
	}
	search.add(searchCmd)
	showCmd := &cobra.Command{
		Use:     "show <id>",
		Short:   "Show a decision record with its text",
		Long:    "The ID is the one of decisions list. -o json prints the record as the API returns it.",
		Example: "  windkraft decisions show 01a2a6d4-3c78-7718-8af7-000000000010",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[0])
			if err != nil {
				return usagef("%q is not the ID of a record", args[0])
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			d, err := c.GetDecision(cmd.Context(), id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(d)
			}
			a.printDecision(d)
			return nil
		},
	}
	cmd.AddCommand(listCmd, searchCmd, showCmd)
	return cmd
}

// decisionFlags are the flags of decisions list and search.
type decisionFlags struct {
	project, scope string
	statuses       []string
}

func (f *decisionFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.project, "project", "", "the records of this project and the global ones, by ID or name")
	cmd.Flags().StringVar(&f.scope, "scope", "", "global or project")
	cmd.Flags().StringArrayVar(&f.statuses, "status", nil, "proposed, accepted, superseded or retired; repeat for more")
}

func (a *app) decisionsList(ctx context.Context, f decisionFlags, words string) error {
	if f.scope != "" && !gen.DecisionScope(f.scope).Valid() {
		return usagef("--scope is %q: use global or project", f.scope)
	}
	if i := slices.IndexFunc(f.statuses, func(s string) bool { return !gen.DecisionStatus(s).Valid() }); i >= 0 {
		return usagef("--status is %q: use proposed, accepted, superseded or retired", f.statuses[i])
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	filter := cli.DecisionFilter{Words: words, Scope: f.scope, Statuses: f.statuses}
	if f.project != "" {
		p, err := c.FindProject(ctx, f.project)
		if err != nil {
			return err
		}
		filter.Project = p.Id
	}
	items, err := c.ListDecisions(ctx, filter)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(items)
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "ID\tNUMBER\tSTATUS\tSCOPE\tREPOSITORY\tTITLE")
	for _, d := range items {
		_, _ = fmt.Fprintf(w, "%s\t%04d\t%s\t%s\t%s\t%s\n", d.Id, d.Number, d.Status, d.Scope, oneLine(d.RepositoryUrl), oneLine(d.Title))
	}
	return w.Flush()
}

func (a *app) printDecision(d gen.DecisionDetail) {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, oneLine(v)) }
	row("ID", d.Id.String())
	row("number", fmt.Sprintf("%04d", d.Number))
	row("title", d.Title)
	row("status", string(d.Status))
	row("scope", string(d.Scope))
	if d.Date != nil {
		row("date", *d.Date)
	}
	if d.SupersededBy != nil {
		row("superseded by", *d.SupersededBy)
	}
	if d.RetiredTo != nil {
		row("retired to", *d.RetiredTo)
	}
	row("repository", d.RepositoryUrl)
	row("file", d.Path)
	row("link", d.Url)
	_ = w.Flush()
	_, _ = fmt.Fprintf(a.stdout, "\n%s\n", safeBlock(strings.TrimSpace(d.Body)))
}

func (a *app) projectsConcept() *cobra.Command {
	return &cobra.Command{
		Use:   "concept <id|name>",
		Short: "Show the concept of a project and what was read of its repository",
		Long: "Prints CONCEPT.md of the default branch of the repository, the commit and time of the copy, and the files of decisions/ that were not read, with the reason.\n" +
			"-o json prints the answer of the API.",
		Example: "  windkraft projects concept shop-api",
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
			concept, err := c.GetProjectConcept(cmd.Context(), p.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(concept)
			}
			if concept.Commit == nil || concept.IndexedAt == nil {
				_, _ = fmt.Fprintln(a.stdout, "Nothing was read of the repository yet. A run of a task of the project reads it.")
				return nil
			}
			_, _ = fmt.Fprintf(a.stdout, "Read at commit %s on %s.\n", oneLine(*concept.Commit), concept.IndexedAt.UTC().Format(time.RFC3339))
			if concept.Skipped != nil {
				for _, s := range *concept.Skipped {
					_, _ = fmt.Fprintf(a.stdout, "Not read: %s (%s)\n", oneLine(s.Path), s.Reason)
				}
			}
			if concept.Concept == nil {
				_, _ = fmt.Fprintln(a.stdout, "The repository has no CONCEPT.md.")
				return nil
			}
			_, _ = fmt.Fprintf(a.stdout, "\n%s\n", safeBlock(strings.TrimSpace(*concept.Concept)))
			return nil
		},
	}
}

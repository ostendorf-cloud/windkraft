// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// pageOfTurns is how many turns `orchestrator notes` looks through.
const pageOfTurns = 100

// defaultEntries is how many entries `orchestrator log` reads.
const defaultEntries = 50

func (a *app) orchestratorCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "orchestrator",
		Short: "See what the orchestrator does, or work as it from a session outside",
		Long:  "The orchestrator acts with its own token. A person turns it on, sets what it may do, accepts its proposals and takes actions back in the web app.\nshow, log, rules, notes and brief read. In the mode Outside session, a session with the token of the orchestrator runs wait, acts on the brief it prints, writes its answer with message and ends the turn with save-notes; set-time, drop-time and close-question belong to a turn too. propose-rule files a rule that waits for a person.",
		Args:  cobra.NoArgs,
		RunE:  helpRun,
	}
	cmd.AddCommand(a.orchestratorShow(), a.orchestratorLog(), a.orchestratorRules(), a.orchestratorNotes(),
		a.orchestratorWait(), a.orchestratorBrief(), a.orchestratorMessage(), a.orchestratorSaveNotes(),
		a.orchestratorSetTime(), a.orchestratorDropTime(), a.orchestratorCloseQuestion(), a.orchestratorProposeRule())
	return cmd
}

func (a *app) orchestratorShow() *cobra.Command {
	return &cobra.Command{
		Use:     "show",
		Short:   "Show the mode, the authority of each kind of action and the number of open proposals",
		Example: "  windkraft orchestrator show",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			o, err := c.GetOrchestrator(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(o)
			}
			state := "reacts"
			switch {
			case o.Mode == gen.ModeOff:
				state = "off"
			case o.NotReacting != nil:
				state = cli.NotReactingText(*o.NotReacting)
			}
			_, _ = fmt.Fprintf(a.stdout, "mode: %s\nstate: %s\nan item without a reaction goes to a person after: %d minutes\nopen proposals: %d\n\n",
				o.Mode, state, o.NoReactionMinutes, o.OpenProposals)
			t := a.table()
			_, _ = fmt.Fprintln(t, "KEY\tMODE")
			for _, item := range o.Authority {
				_, _ = fmt.Fprintf(t, "%s\t%s\n", item.Key, item.Mode)
			}
			return t.Flush()
		},
	}
}

func (a *app) orchestratorLog() *cobra.Command {
	var (
		filter cli.OrchestratorLogFilter
		limit  int
	)
	cmd := &cobra.Command{
		Use:     "log",
		Short:   "List what the orchestrator did and proposed, newest first",
		Long:    "Lists the entries of the log with their state, kind of action, task and reason.\n-o json prints the entries as the API returns them.",
		Example: "  windkraft orchestrator log\n  windkraft orchestrator log --state proposed\n  windkraft orchestrator log --key plan --limit 10 -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit must be at least 1")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			items, err := c.ListOrchestratorLog(cmd.Context(), filter, limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(append([]gen.OrchestratorLogEntry{}, items...))
			}
			t := a.table()
			_, _ = fmt.Fprintln(t, "ID\tSTATE\tKEY\tOPERATION\tTASK\tREASON")
			for _, e := range items {
				task := "-"
				if e.Task != nil {
					task = "#" + strconv.Itoa(e.Task.Number)
				}
				// Quoted: the reason is text of an agent and must not steer the terminal.
				_, _ = fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%q\n", e.Id, e.State, e.Key, e.Operation, task, e.Reason)
			}
			return t.Flush()
		},
	}
	cmd.Flags().StringVar(&filter.State, "state", "", "only this state: proposed, done, declined, refused, failed or taken_back")
	cmd.Flags().StringVar(&filter.Key, "key", "", "only this kind of action, such as plan or limits")
	cmd.Flags().IntVar(&limit, "limit", defaultEntries, "most entries")
	return cmd
}

func (a *app) orchestratorRules() *cobra.Command {
	return &cobra.Command{
		Use:     "rules",
		Short:   "List the rules of the person for the orchestrator",
		Long:    "Lists the rules. A person adds, changes and deletes them in the web app; propose-rule files one that waits for a person.",
		Example: "  windkraft orchestrator rules",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			items, err := c.ListOrchestratorRules(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(append([]gen.OrchestratorRule{}, items...))
			}
			t := a.table()
			_, _ = fmt.Fprintln(t, "ID\tON\tPROJECT\tRULE")
			for _, r := range items {
				project := "all"
				if r.ProjectName != nil {
					project = *r.ProjectName
				}
				_, _ = fmt.Fprintf(t, "%s\t%t\t%s\t%s\n", r.Id, r.Enabled, project, oneLine(printable(r.Text)))
			}
			return t.Flush()
		},
	}
}

func (a *app) orchestratorNotes() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:     "notes",
		Short:   "Show what the built-in orchestrator keeps from turn to turn",
		Long:    "Prints the newest notes. With --limit it prints the notes of the newest turns that have some.\n-o json prints the turns as the API returns them, with their state and cost.",
		Example: "  windkraft orchestrator notes\n  windkraft orchestrator notes --limit 3",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit must be at least 1")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			// Turns of the small model write no notes.
			turns, err := c.ListOrchestratorTurns(cmd.Context(), pageOfTurns)
			if err != nil {
				return err
			}
			items := []gen.OrchestratorTurn{}
			for _, t := range turns {
				if t.Notes != nil && len(items) < limit {
					items = append(items, t)
				}
			}
			if a.output == "json" {
				return a.json(items)
			}
			if len(items) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "There are no notes yet.")
				return nil
			}
			for i, t := range items {
				if i > 0 {
					_, _ = fmt.Fprintln(a.stdout)
				}
				_, _ = fmt.Fprintf(a.stdout, "turn %s of %s\n%s\n", t.Id, t.CreatedAt.UTC().Format(time.RFC3339), printable(t.Notes.Text))
				for _, open := range t.Notes.Open {
					_, _ = fmt.Fprintf(a.stdout, "open %s: %s\n", printable(open.Id), oneLine(printable(open.Text)))
				}
				for _, closed := range t.Notes.Closed {
					_, _ = fmt.Fprintf(a.stdout, "closed %s: %s\n", printable(closed.Id), oneLine(printable(closed.Reason)))
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 1, "most turns with notes")
	return cmd
}

// proposed says that the command changed nothing yet.
func (a *app) proposed(entry gen.OrchestratorLogEntry) error {
	if a.output == "json" {
		return a.json(entry)
	}
	_, err := fmt.Fprintf(a.stdout, "waits for a person: entry %s\nNothing changed yet. A person accepts or declines it in the web app.\n", entry.Id)
	return err
}

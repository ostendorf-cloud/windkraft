// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// defaultEntries is how many entries `orchestrator log` reads.
const defaultEntries = 50

func (a *app) orchestratorCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "orchestrator",
		Short: "Look at what the orchestrator may do and what it did",
		Long:  "The orchestrator acts with its own token. A person turns it on, sets what it may do, accepts its proposals and takes actions back in the web app; these commands only read.",
		Args:  cobra.NoArgs,
		RunE:  helpRun,
	}
	cmd.AddCommand(a.orchestratorShow(), a.orchestratorLog())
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

// proposed says that the command changed nothing yet.
func (a *app) proposed(entry gen.OrchestratorLogEntry) error {
	if a.output == "json" {
		return a.json(entry)
	}
	_, err := fmt.Fprintf(a.stdout, "waits for a person: entry %s\nNothing changed yet. A person accepts or declines it in the web app.\n", entry.Id)
	return err
}

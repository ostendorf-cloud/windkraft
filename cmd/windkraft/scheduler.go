// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

func (a *app) schedulerCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "scheduler",
		Short: "Show whether the scheduler is paused, its slots and what stops new runs",
		Long: "Shows whether the scheduler is paused, the tasks that run and that wait for a slot, the slots per agent program, the pauses after a usage limit and the accounts that spent their budget. Times are UTC.\n" +
			"-o json prints what the API returns.",
		Example: "  windkraft scheduler\n  windkraft scheduler -o json",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.scheduler(cmd.Context()) },
	}
}

func (a *app) scheduler(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	s, err := c.Scheduler(ctx)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(s)
	}
	paused := "no"
	if s.Paused {
		paused = "yes"
	}
	slots := ""
	if s.Waiting > 0 {
		slots = fmt.Sprintf(" (%d waiting for a slot)", s.Waiting)
	}
	_, _ = fmt.Fprintf(a.stdout, "Paused: %s\nRunning: %d%s\n\n", paused, s.RunningTasks, slots)
	w := a.table()
	_, _ = fmt.Fprintln(w, "AGENT\tRUNNING\tSLOTS")
	for _, t := range s.AgentTypes {
		_, _ = fmt.Fprintf(w, "%s\t%d\t%d\n", oneLine(string(t.AgentType)), t.Running, t.Slots)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if len(s.LimitPauses) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "\nLimit pauses")
		w = a.table()
		_, _ = fmt.Fprintln(w, "ACCOUNT\tAGENT\tPAUSED UNTIL")
		for _, p := range s.LimitPauses {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", oneLine(p.Account), oneLine(string(p.AgentType)), bucketTime(p.PausedUntil))
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	if len(s.BudgetStops) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "\nBudget stops")
		w = a.table()
		_, _ = fmt.Fprintln(w, "ACCOUNT\tPERIOD\tSPENT USD\tBUDGET USD\tUNTIL")
		for _, b := range s.BudgetStops {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%.2f\t%.2f\t%s\n", oneLine(b.Account), oneLine(string(b.Period)), b.SpentUsd, b.BudgetUsd, bucketTime(b.Until))
		}
		return w.Flush()
	}
	return nil
}

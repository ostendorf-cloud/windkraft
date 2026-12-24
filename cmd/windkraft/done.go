// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// defaultDone is how many finished tasks `tasks done` lists.
const defaultDone = 50

func (a *app) tasksAcknowledge() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "acknowledge <id|number>... | --all",
		Short: "Mark finished tasks as seen",
		Long: "Marks finished tasks as seen, so `tasks done` and `status` no longer list them. Name the tasks, or use --all for every finished task not seen yet.\n" +
			"The tasks are acknowledged in the order given. The command stops at the first error and names the task. Acknowledging a task again is safe.\n" +
			"-o json prints the acknowledged tasks as the API returns them. With --all there is nothing to print but {}, because the API answers without a body.",
		Example: "  windkraft tasks acknowledge 42\n  windkraft tasks acknowledge 42 43\n  windkraft tasks acknowledge --all",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case all && len(args) > 0:
				return usagef("name tasks or use --all, not both")
			case !all && len(args) == 0:
				return usagef("name the tasks to acknowledge, or use --all")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if all {
				if err := c.AcknowledgeAllInboxDone(ctx); err != nil {
					return err
				}
				if a.output == "json" {
					return a.json(struct{}{})
				}
				_, _ = fmt.Fprintln(a.stdout, "Acknowledged all finished tasks")
				return nil
			}
			done := []gen.Task{}
			var failure error
			for _, ref := range args {
				t, err := c.FindTask(ctx, ref)
				if err == nil {
					err = c.AcknowledgeTask(ctx, t.Id)
				}
				if err != nil {
					failure = fmt.Errorf("task %s: %w", ref, err)
					break
				}
				done = append(done, t)
				if a.output != "json" {
					_, _ = fmt.Fprintf(a.stdout, "Acknowledged task #%d\n", t.Number)
				}
			}
			if a.output == "json" && len(done) > 0 {
				var err error
				if len(args) == 1 {
					err = a.json(done[0])
				} else {
					err = a.json(done)
				}
				if err != nil {
					return err
				}
			}
			return failure
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "acknowledge every finished task not seen yet")
	return cmd
}

func (a *app) tasksDone() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "done",
		Short: "List the finished tasks not seen yet, newest first",
		Long: "Lists the tasks that finished and that nobody has acknowledged yet, newest first, with their project and the time they finished.\n" +
			"`tasks acknowledge` marks them as seen. -o json prints the list as the API returns it: items, next_cursor and total.",
		Example: "  windkraft tasks done\n  windkraft tasks done --limit 10 -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			items, total, err := c.ListInboxDone(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if items == nil {
					items = []gen.InboxDoneItem{}
				}
				return a.json(gen.InboxDoneList{Items: items, Total: total})
			}
			if len(items) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "No finished tasks that you have not seen.")
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NUMBER\tPROJECT\tFINISHED\tTITLE")
			for _, i := range items {
				_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\t%s\n", i.Task.Number, oneLine(i.ProjectName), i.DoneAt.UTC().Format(time.RFC3339), oneLine(i.Task.Title))
			}
			if err := w.Flush(); err != nil {
				return err
			}
			if total > len(items) {
				_, _ = fmt.Fprintf(a.stdout, "%d finished tasks in all; showing %d. Raise --limit to see more.\n", total, len(items))
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", defaultDone, "most tasks to list")
	return cmd
}

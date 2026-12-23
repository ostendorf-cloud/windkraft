// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func (a *app) priorityGroupsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "priority-groups",
		Short: "List, create, change and delete the priority groups of projects",
		Long: "Priority groups are an ordered list, numbered from 1. The number of the group of a project and the priority of a task set together where the task stands: high is one group forward, low one group back, and urgent stands before every group. " +
			"A project without a group counts as in the last one. windkraft projects update puts a project into a group.\n" +
			"A group is named by its ID or its name.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.priorityGroupsList(), a.priorityGroupsCreate(), a.priorityGroupsUpdate(), a.priorityGroupsDelete())
	return cmd
}

func (a *app) priorityGroupsList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the priority groups in their order: number, ID, projects and name",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			groups, err := c.ListPriorityGroups(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				if groups == nil {
					groups = []gen.PriorityGroup{}
				}
				return a.json(groups)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NUMBER\tID\tPROJECTS\tNAME")
			for _, g := range groups {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%d\t%s\n", g.Position, g.Id, g.ProjectCount, oneLine(g.Name))
			}
			return w.Flush()
		},
	}
}

func (a *app) priorityGroupsCreate() *cobra.Command {
	return &cobra.Command{
		Use:     "create <name>",
		Short:   "Create a priority group, the last one",
		Example: "  windkraft priority-groups create \"Customer work\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usagef("the name is empty")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			g, err := c.CreatePriorityGroup(cmd.Context(), name)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(g)
			}
			_, _ = fmt.Fprintf(a.stdout, "Created priority group %d, %s (%s)\n", g.Position, oneLine(g.Name), g.Id)
			return nil
		},
	}
}

func (a *app) priorityGroupsUpdate() *cobra.Command {
	var (
		name     string
		position int
	)
	cmd := &cobra.Command{
		Use:     "update <id|name>",
		Short:   "Rename a priority group or move it",
		Long:    "Give --name, --position or both. The other groups move up or down, so the numbers stay without a gap.",
		Example: "  windkraft priority-groups update \"Customer work\" --position 1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var in gen.PriorityGroupUpdate
			f := cmd.Flags()
			if f.Changed("name") {
				name = strings.TrimSpace(name)
				if name == "" {
					return usagef("the name is empty")
				}
				in.Name = &name
			}
			if f.Changed("position") {
				if position < 1 {
					return usagef("--position is %d: use 1 or more", position)
				}
				in.Position = &position
			}
			if in.Name == nil && in.Position == nil {
				return usagef("give --name or --position")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			found, err := c.FindPriorityGroup(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g, err := c.UpdatePriorityGroup(cmd.Context(), found.Id, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(g)
			}
			_, _ = fmt.Fprintf(a.stdout, "Changed priority group %d, %s (%s)\n", g.Position, oneLine(g.Name), g.Id)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the new name")
	cmd.Flags().IntVar(&position, "position", 0, "the new number of the group, 1 is the first")
	return cmd
}

func (a *app) priorityGroupsDelete() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id|name>",
		Short: "Delete a priority group",
		Long:  "Deletes the group, also with projects in it. They are then without a group and count as in the last one. The groups behind it move one number up.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			g, err := c.DeletePriorityGroup(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(g)
			}
			_, _ = fmt.Fprintf(a.stdout, "Deleted priority group %s. Projects now without a group: %d\n", oneLine(g.Name), g.ProjectCount)
			return nil
		},
	}
}

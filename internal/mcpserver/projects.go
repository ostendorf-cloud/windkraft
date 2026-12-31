// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

type (
	projectsList struct {
		Archived bool `json:"archived,omitempty" jsonschema:"list archived projects instead"`
	}
	projectShowIn struct {
		Ref string `json:"ref" jsonschema:"the ID or the name of the project, also an archived one"`
	}
	priorityGroupCreateIn struct {
		Name string `json:"name" jsonschema:"name of the new group, up to 100 characters"`
	}
	priorityGroupUpdateIn struct {
		Ref      string `json:"ref" jsonschema:"the ID or the name of the group"`
		Name     string `json:"name,omitempty" jsonschema:"the new name"`
		Position int    `json:"position,omitempty" jsonschema:"the new number of the group, 1 is the first"`
	}
	priorityGroupRefIn struct {
		Ref string `json:"ref" jsonschema:"the ID or the name of the group"`
	}
	projectPriorityGroupIn struct {
		Ref   string `json:"ref" jsonschema:"the ID or the name of the project, also an archived one"`
		Group string `json:"group,omitempty" jsonschema:"the ID or the name of the priority group; leave it out to take the project out of its group"`
		why
	}
	projectWorkflowIn struct {
		Ref      string `json:"ref" jsonschema:"the ID or the name of the project"`
		Workflow string `json:"workflow" jsonschema:"the ID or the name of the new workflow"`
		why
	}
)

func (s *Server) addProjectTools(readOnly, writes, destructive mcp.ToolAnnotations) {
	add(s, "projects_list", "List the projects with ID and name.", readOnly, s.projectsList)
	add(s, "project_show", "Show a project: repository, default branch, workflow, runners, visibility, default ask level, push rule and whether it is archived.", readOnly, s.projectShow)
	add(s, "priority_groups_list", "List the priority groups in their order, with the number of projects of each. The group of a project and the priority of a task set together where the task stands.", readOnly, s.priorityGroupsList)
	add(s, "priority_group_create", "Create a priority group, the last one.", writes, s.priorityGroupCreate)
	add(s, "priority_group_update", "Rename a priority group or move it to another number. The other groups move up or down.", writes, s.priorityGroupUpdate)
	add(s, "priority_group_delete", "Delete a priority group. Its projects are then without one and count as in the last group.", destructive, s.priorityGroupDelete)
	add(s, "project_set_workflow", "Choose the workflow of a project. It applies to every task that has not started: an active one on a step the new workflow lacks moves to needs_attention. With the token of the orchestrator give a log_reason; by default this waits for a person, and a switch that takes away a step or a merge of a person always does.", writes, s.projectSetWorkflow)
	add(s, "project_set_priority_group", "Put a project into a priority group, or take it out. With the token of the orchestrator give a log_reason; by default this waits for a person.", writes, s.projectSetPriorityGroup)
}

func (s *Server) projectsList(ctx context.Context, in projectsList) (any, error) {
	list, err := s.c.ListProjects(ctx, in.Archived)
	if err != nil {
		return nil, err
	}
	type project struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := make([]project, len(list))
	for i, p := range list {
		out[i] = project{ID: p.Id.String(), Name: p.Name}
	}
	return out, nil
}

func (s *Server) projectShow(ctx context.Context, in projectShowIn) (any, error) {
	return s.c.FindAnyProject(ctx, in.Ref)
}

func (s *Server) projectSetWorkflow(ctx context.Context, in projectWorkflowIn) (any, error) {
	if strings.TrimSpace(in.Workflow) == "" {
		return nil, errors.New("workflow is required")
	}
	p, err := s.c.FindAnyProject(ctx, in.Ref)
	if err != nil {
		return nil, err
	}
	id, err := s.c.WorkflowID(ctx, strings.TrimSpace(in.Workflow))
	if err != nil {
		return nil, err
	}
	return s.c.UpdateProject(ctx, p.Id, gen.ProjectUpdate{WorkflowId: &id})
}

func (s *Server) priorityGroupsList(ctx context.Context, _ noInput) (any, error) {
	list, err := s.c.ListPriorityGroups(ctx)
	if list == nil {
		list = []gen.PriorityGroup{}
	}
	return list, err
}

func (s *Server) priorityGroupCreate(ctx context.Context, in priorityGroupCreateIn) (any, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	return s.c.CreatePriorityGroup(ctx, name)
}

func (s *Server) priorityGroupUpdate(ctx context.Context, in priorityGroupUpdateIn) (any, error) {
	var change gen.PriorityGroupUpdate
	if name := strings.TrimSpace(in.Name); name != "" {
		change.Name = &name
	}
	if in.Position != 0 {
		change.Position = &in.Position
	}
	if change.Name == nil && change.Position == nil {
		return nil, errors.New("give name or position")
	}
	g, err := s.c.FindPriorityGroup(ctx, in.Ref)
	if err != nil {
		return nil, err
	}
	return s.c.UpdatePriorityGroup(ctx, g.Id, change)
}

func (s *Server) priorityGroupDelete(ctx context.Context, in priorityGroupRefIn) (any, error) {
	g, err := s.c.DeletePriorityGroup(ctx, in.Ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": g.Id, "name": g.Name, "projects_without_group": g.ProjectCount}, nil
}

func (s *Server) projectSetPriorityGroup(ctx context.Context, in projectPriorityGroupIn) (any, error) {
	p, err := s.c.FindAnyProject(ctx, in.Ref)
	if err != nil {
		return nil, err
	}
	var group *uuid.UUID
	if strings.TrimSpace(in.Group) != "" {
		g, err := s.c.FindPriorityGroup(ctx, in.Group)
		if err != nil {
			return nil, err
		}
		group = &g.Id
	}
	return s.c.SetProjectPriorityGroup(ctx, p.Id, group)
}

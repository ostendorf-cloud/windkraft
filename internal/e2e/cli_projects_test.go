// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// TestATokenCreatesAndChangesAProject calls the server with an API token the
// way `windkraft projects` does: it creates a project with the workflow and the
// runner found by name, changes one field and archives and unarchives it.
func TestATokenCreatesAndChangesAProject(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx := t.Context()

	workflowID, err := c.FindWorkflow(ctx, workflow.DefaultWorkflowName)
	if err != nil {
		t.Fatalf("FindWorkflow: %v", err)
	}
	runnerID, err := c.FindRunner(ctx, w.runner.Name)
	if err != nil || runnerID != w.runner.Id {
		t.Fatalf("FindRunner = %v, %v", runnerID, err)
	}
	branch := "trunk"
	created, err := c.CreateProject(ctx, gen.ProjectCreate{
		Name: "demo", RepositoryUrl: "git@github.com:example/demo.git", WorkflowId: workflowID,
		DefaultBranch: &branch, RunnerIds: &[]uuid.UUID{runnerID},
	})
	if err != nil || created.Name != "demo" || created.WorkflowId != workflowID {
		t.Fatalf("CreateProject = %+v, %v", created, err)
	}

	found, err := c.FindAnyProject(ctx, "demo")
	if err != nil || found.Id != created.Id {
		t.Fatalf("FindAnyProject = %+v, %v", found, err)
	}

	level := gen.OwnerDecisions
	changed, err := c.UpdateProject(ctx, created.Id, gen.ProjectUpdate{DefaultAskLevel: &level})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if changed.DefaultAskLevel != gen.OwnerDecisions || changed.Name != "demo" || changed.DefaultBranch != "trunk" || !slices.Equal(changed.RunnerIds, []uuid.UUID{runnerID}) {
		t.Errorf("after the change = %+v", changed)
	}

	group, err := c.CreatePriorityGroup(ctx, "Customer work")
	if err != nil || group.Position != 1 {
		t.Fatalf("CreatePriorityGroup = %+v, %v", group, err)
	}
	found1, err := c.FindPriorityGroup(ctx, "customer work")
	if err != nil || found1.Id != group.Id {
		t.Fatalf("FindPriorityGroup = %+v, %v", found1, err)
	}
	in, err := c.SetProjectPriorityGroup(ctx, created.Id, &group.Id)
	if err != nil || in.PriorityGroupId == nil || *in.PriorityGroupId != group.Id {
		t.Fatalf("put into the group = %+v, %v", in, err)
	}
	out, err := c.SetProjectPriorityGroup(ctx, created.Id, nil)
	if err != nil || out.PriorityGroupId != nil {
		t.Fatalf("take out of the group = %+v, %v", out, err)
	}

	yes, no := true, false
	if _, err := c.UpdateProject(ctx, created.Id, gen.ProjectUpdate{Archived: &yes}); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := c.FindProject(ctx, "demo"); err == nil {
		t.Error("an archived project is found as an active one")
	}
	archived, err := c.FindAnyProject(ctx, "demo")
	if err != nil || archived.Id != created.Id || !archived.Archived {
		t.Fatalf("FindAnyProject archived = %+v, %v", archived, err)
	}
	back, err := c.UpdateProject(ctx, created.Id, gen.ProjectUpdate{Archived: &no})
	if err != nil || back.Archived {
		t.Fatalf("unarchive = %+v, %v", back, err)
	}
}

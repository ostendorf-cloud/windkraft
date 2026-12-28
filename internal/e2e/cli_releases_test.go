// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenPlansAndPublishesARelease calls the server with an API token the
// way `windkraft releases` does: it creates a task with a target, plans a
// second one, publishes the version and reads the release.
func TestATokenPlansAndPublishesARelease(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx := t.Context()

	version, next := "0.9.0", windkraftcli.NextRelease
	backlog := gen.TaskCreateState("backlog")
	planned, err := c.CreateTask(ctx, gen.TaskCreate{ProjectId: w.project.Id, Title: "planned", State: &backlog, TargetRelease: &version})
	if err != nil || planned.TargetRelease == nil || *planned.TargetRelease != version {
		t.Fatalf("CreateTask = %+v, %v", planned, err)
	}
	later, err := c.CreateTask(ctx, gen.TaskCreate{ProjectId: w.project.Id, Title: "later", State: &backlog})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	items, err := c.SetTargetRelease(ctx, []uuid.UUID{later.Id}, &next)
	if err != nil || len(items) != 1 || *items[0].TargetRelease != next {
		t.Fatalf("SetTargetRelease = %+v, %v", items, err)
	}

	published, err := c.PublishRelease(ctx, w.project.Id, version, nil)
	if err != nil || published.PublishedAt == nil || published.Counts.NotStarted != 2 {
		t.Fatalf("PublishRelease = %+v, %v", published, err)
	}
	shown, err := c.GetRelease(ctx, w.project.Id, version)
	if err != nil || shown.Counts != published.Counts || len(shown.Groups.NotStarted) != 2 {
		t.Fatalf("GetRelease = %+v, %v", shown, err)
	}
	list, err := c.ListReleases(ctx, w.project.Id)
	if err != nil || len(list) != 1 || list[0].Release != version {
		t.Fatalf("ListReleases = %+v, %v", list, err)
	}
	all, err := c.ListAllReleases(ctx)
	if err != nil || len(all) != 1 || all[0].Release != version || all[0].ProjectId != w.project.Id ||
		all[0].ProjectName != w.project.Name || all[0].Counts != published.Counts {
		t.Fatalf("ListAllReleases = %+v, %v", all, err)
	}
	if _, err := c.SetTargetRelease(ctx, []uuid.UUID{planned.Id, later.Id}, nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	shown, err = c.GetRelease(ctx, w.project.Id, version)
	if err != nil || shown.Counts.NotStarted != 0 {
		t.Errorf("after taking the tasks out = %+v, %v", shown, err)
	}
	// "next" became the version, so both stand as moved out of it.
	if len(shown.MovedOut) != 2 || shown.MovedOut[0].MovedBy.User == nil || shown.MovedOut[0].Reason != nil {
		t.Errorf("moved_out = %+v", shown.MovedOut)
	}
}

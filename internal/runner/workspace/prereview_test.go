// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestPreReview(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.commit(map[string]string{"gen/out.txt": "changed", "odd\npath": "task", ".gitattributes": "* windkraft-generated\n"})
	if err := push(t.Context(), i.ws, i.taskID, 7); err != nil {
		t.Fatal(err)
	}
	req := gen.RunnerPreReview{RepositoryUrl: repoURL, Branch: branchOf(7), Target: "main"}
	first, err := i.ws.PreReview(t.Context(), req)
	if err != nil || first.Status != "clean" {
		t.Fatalf("%+v %v", first, err)
	}
	i.moveMain(map[string]string{"gen/out.txt": "other", "odd\npath": "target", "migrations/7_taken.up.sql": "up", "migrations/7_taken.down.sql": "down", "migrations/7-other.sql": "other"})
	got, err := i.ws.PreReview(t.Context(), req)
	if err != nil || got.Status != "confirmed" || len(got.Conflicts) != 1 || got.Conflicts[0] != "odd\npath" || len(got.Collisions) != 1 || got.Collisions[0].Number != "7" || got.TaskTip != first.TaskTip || got.TargetTip == first.TargetTip {
		t.Fatalf("%+v %v", got, err)
	}
}

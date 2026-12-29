// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestPreReview(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	odd := "odd\npath"
	if runtime.GOOS == "windows" {
		odd = "odd path"
	}
	i.commit(map[string]string{"gen/out.txt": "changed", odd: "task", ".gitattributes": "* windkraft-generated\n"})
	if err := push(t.Context(), i.ws, i.taskID, 7); err != nil {
		t.Fatal(err)
	}
	req := gen.RunnerPreReview{RepositoryUrl: repoURL, Branch: branchOf(7), Target: "main"}
	first, err := i.ws.PreReview(t.Context(), req)
	if err != nil || first.Status != "clean" {
		t.Fatalf("%+v %v", first, err)
	}
	i.moveMain(map[string]string{"gen/out.txt": "other", odd: "target", "migrations/7_taken.up.sql": "up", "migrations/7_taken.down.sql": "down", "migrations/7-other.sql": "other"})
	got, err := i.ws.PreReview(t.Context(), req)
	if err != nil || got.Status != "confirmed" || len(got.Conflicts) != 1 || got.Conflicts[0] != odd || len(got.Collisions) != 1 || got.Collisions[0].Number != "7" || got.TaskTip != first.TaskTip || got.TargetTip == first.TargetTip {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestPreReviewNumbersAndUnavailableHistory(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.host.git(t, i.worktree, "mv", "migrations/00001_a.sql", "migrations/1_b.sql")
	i.commit(map[string]string{"gen/out.txt": "changed", "migrations/20260101010101_a.sql": "first", "migrations/20260101010102_b.sql": "second"})
	if err := push(t.Context(), i.ws, i.taskID, 7); err != nil {
		t.Fatal(err)
	}
	req := gen.RunnerPreReview{RepositoryUrl: repoURL, Branch: branchOf(7), Target: "main"}
	i.moveMain(map[string]string{"gen/out.txt": "other", "migrations/20260101010103_c.sql": "third"})
	if got, err := i.ws.PreReview(t.Context(), req); err != nil || got.Status != "clean" {
		t.Fatalf("%+v %v", got, err)
	}
	i.moveMain(map[string]string{"migrations/20260101010101_c.sql": "new"})
	if got, err := i.ws.PreReview(t.Context(), req); err != nil || len(got.Collisions) != 1 || got.Collisions[0].Number != "20260101010101" {
		t.Fatalf("%+v %v", got, err)
	}
	req.Target = "absent"
	if got, err := i.ws.PreReview(t.Context(), req); err == nil || got.Status != "indeterminate" {
		t.Fatalf("%+v %v", got, err)
	}
	req.Target = "main"
	if err := os.Rename(i.host.remote, i.host.remote+"-gone"); err != nil {
		t.Fatal(err)
	}
	if got, err := i.ws.PreReview(t.Context(), req); err == nil || got.Status != "indeterminate" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestPreReviewSamplesLargeComparison(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	task, target := map[string]string{"code.txt": "task"}, map[string]string{"code.txt": "target"}
	for n := range 300 {
		task[fmt.Sprintf("migrations/8_task%03d.sql", n)] = "a"
		target[fmt.Sprintf("migrations/8_live%03d.sql", n)] = "b"
	}
	i.commit(task)
	if err := push(t.Context(), i.ws, i.taskID, 7); err != nil {
		t.Fatal(err)
	}
	i.moveMain(target)
	got, err := i.ws.PreReview(t.Context(), gen.RunnerPreReview{RepositoryUrl: repoURL, Branch: branchOf(7), Target: "main"})
	if err != nil || got.Status != "confirmed" || got.Truncated == nil || !*got.Truncated || len(got.Conflicts) != 1 || got.Conflicts[0] != "code.txt" || len(got.Collisions) == 0 || got.Collisions[0].Path != "migrations/8_task000.sql" {
		t.Fatalf("status %s, %d pairs, conflicts %v, error %v", got.Status, len(got.Collisions), got.Conflicts, err)
	}
	if data, err := wire.Marshal(got); err != nil || len(data) > wire.MaxTextFrame {
		t.Fatal(len(data), err)
	}
}

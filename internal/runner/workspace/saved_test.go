// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestWorkOfTasksCallsOnlyPushedWorkSaved(t *testing.T) {
	t.Parallel()
	type state struct {
		h        *host
		ws       *workspace.Workspace
		id       uuid.UUID
		worktree string
	}
	commit := func(t *testing.T, s state) {
		t.Helper()
		s.h.git(t, s.worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	}
	pushed := func(t *testing.T, s state) {
		t.Helper()
		commit(t, s)
		if err := push(context.Background(), s.ws, s.id, 3); err != nil {
			t.Fatal(err)
		}
	}
	taskDir := func(s state) string { return filepath.Dir(s.worktree) }
	tests := []struct {
		name  string
		setup func(t *testing.T, s state)
		want  string
	}{
		{"pushed work", pushed, workspace.WorkSaved},
		{"an unpushed commit", commit, workspace.WorkUnsaved},
		{"a commit on a detached HEAD", func(t *testing.T, s state) {
			pushed(t, s)
			s.h.git(t, s.worktree, "checkout", "--quiet", "--detach")
			commit(t, s)
		}, workspace.WorkUnsaved},
		{"a file that is not committed", func(t *testing.T, s state) {
			pushed(t, s)
			if err := os.WriteFile(filepath.Join(s.worktree, "notes.txt"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, workspace.WorkUnsaved},
		{"a remote branch that was deleted", func(t *testing.T, s state) {
			pushed(t, s)
			s.h.git(t, s.h.remote, "update-ref", "-d", "refs/heads/"+branchOf(3))
		}, workspace.WorkUnsaved},
		{"a repository that cannot be read", func(t *testing.T, s state) {
			pushed(t, s)
			if err := os.RemoveAll(filepath.Join(s.worktree, ".git", "objects")); err != nil {
				t.Fatal(err)
			}
		}, workspace.WorkUnknown},
		{"a remote that cannot be reached", func(t *testing.T, s state) {
			pushed(t, s)
			if err := os.RemoveAll(s.h.remote); err != nil {
				t.Fatal(err)
			}
		}, workspace.WorkUnknown},
		{"a task without its record", func(t *testing.T, s state) {
			pushed(t, s)
			entries, err := filepath.Glob(filepath.Join(taskDir(s), "*.json"))
			if err != nil || len(entries) == 0 {
				t.Fatalf("records = %v, %v", entries, err)
			}
			for _, e := range entries {
				if err := os.Remove(e); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.RemoveAll(s.worktree); err != nil {
				t.Fatal(err)
			}
		}, workspace.WorkUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			id := uuid.New()
			p, err := ws.Prepare(context.Background(), input(id, 3))
			if err != nil {
				t.Fatal(err)
			}
			tt.setup(t, state{h, ws, id, p.Worktree})
			got := workOfTasks(t, ws)
			if len(got) != 1 || got[0].Task != id.String() || got[0].State != tt.want {
				t.Fatalf("WorkOfTasks = %+v, want %s", got, tt.want)
			}
			if (got[0].State == workspace.WorkUnknown) != (got[0].Reason != "") {
				t.Errorf("state %s with the reason %q", got[0].State, got[0].Reason)
			}
		})
	}
}

func TestWorkOfTasksDoesNotPassOverWhatIsNoTask(t *testing.T) {
	t.Parallel()
	ws := newHost(t).workspace(t)
	if got := workOfTasks(t, ws); len(got) != 0 {
		t.Fatalf("a new work directory holds %+v", got)
	}
	tasks := filepath.Join(ws.Root(), "tasks")
	if err := os.MkdirAll(filepath.Join(tasks, "copy"), 0o700); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if err := os.Symlink(t.TempDir(), filepath.Join(tasks, id)); err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, w := range workOfTasks(t, ws) {
		states[w.Task] = w.State
	}
	if diff := cmp.Diff(map[string]string{"copy": workspace.WorkUnknown, id: workspace.WorkUnknown}, states); diff != "" {
		t.Errorf("states (-want +got):\n%s", diff)
	}
}

func workOfTasks(t *testing.T, ws *workspace.Workspace) []workspace.TaskWork {
	t.Helper()
	var out []workspace.TaskWork
	if err := ws.WorkOfTasks(context.Background(), func(w workspace.TaskWork) error {
		out = append(out, w)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

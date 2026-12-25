// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestHoldsUnpushedSeesWorkARemovalWouldLose(t *testing.T) {
	t.Parallel()
	type state struct {
		h        *host
		ws       *workspace.Workspace
		id       uuid.UUID
		worktree string
	}
	write := func(t *testing.T, s state, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.worktree, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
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
	tests := []struct {
		name  string
		setup func(t *testing.T, s state)
		want  bool
	}{
		{"a fresh branch", func(*testing.T, state) {}, false},
		{"a pushed branch", pushed, false},
		{"a changed file", func(t *testing.T, s state) { write(t, s, "README.md", "changed\n") }, true},
		{"an untracked file", func(t *testing.T, s state) { write(t, s, "notes.txt", "x") }, true},
		{"an ignored file", func(t *testing.T, s state) {
			write(t, s, ".gitignore", "*.log\n")
			s.h.git(t, s.worktree, "add", ".gitignore")
			pushed(t, s)
			write(t, s, "build.log", "x")
		}, false},
		{"a commit that was not pushed", commit, true},
		{"one more commit than the remote", func(t *testing.T, s state) {
			pushed(t, s)
			commit(t, s)
		}, true},
		{"a commit on another local branch", func(t *testing.T, s state) {
			s.h.git(t, s.worktree, "checkout", "--quiet", "-b", "side")
			commit(t, s)
			s.h.git(t, s.worktree, "checkout", "--quiet", branchOf(3))
		}, true},
		{"a stash", func(t *testing.T, s state) {
			write(t, s, "README.md", "changed\n")
			s.h.git(t, s.worktree, "stash", "push", "--quiet")
		}, true},
		{"a remote branch another runner rewrote", func(t *testing.T, s state) {
			pushed(t, s)
			s.h.git(t, s.h.remote, "update-ref", "refs/heads/"+branchOf(3), "refs/heads/main")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			ctx := context.Background()
			taskID := uuid.New()
			p, err := ws.Prepare(ctx, input(taskID, 3))
			if err != nil {
				t.Fatal(err)
			}
			tt.setup(t, state{h: h, ws: ws, id: taskID, worktree: p.Worktree})
			got, err := ws.HoldsUnpushed(ctx, taskID, branchOf(3))
			if err != nil || got != tt.want {
				t.Fatalf("HoldsUnpushed = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestHoldsUnpushedKeepsWhatItCannotCheck(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	if _, err := ws.Prepare(ctx, input(taskID, 3)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(h.remote); err != nil {
		t.Fatal(err)
	}
	if got, err := ws.HoldsUnpushed(ctx, taskID, branchOf(3)); !got || err == nil {
		t.Errorf("without the remote: HoldsUnpushed = %v, %v, want true and the error", got, err)
	}
	if got, err := ws.HoldsUnpushed(ctx, uuid.New(), branchOf(4)); got || err != nil {
		t.Errorf("a task without a workspace: HoldsUnpushed = %v, %v", got, err)
	}
}

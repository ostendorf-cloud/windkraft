// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Not parallel: ReadBranches reads the environment of this process.
func TestNoAnswerOfReadBranches(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := workspace.ReadBranches(ended, repoURL); !workspace.NoAnswer(err) {
		t.Errorf("an ended context: %v counts as an answer", err)
	}
	if err := workspace.ReadBranches(t.Context(), "https://github.com/example/gone"); err == nil || workspace.NoAnswer(err) {
		t.Errorf("a missing repository: %v, want an answer of git", err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := workspace.ReadBranches(t.Context(), repoURL); !workspace.NoAnswer(err) {
		t.Errorf("without git: %v counts as an answer", err)
	}
}

func TestNoAnswerOfCheckPush(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	if _, err := ws.Prepare(t.Context(), input(uuid.New(), 1)); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ws.CheckPush(ended, repoURL); !workspace.NoAnswer(err) {
		t.Errorf("an ended context: %v counts as an answer", err)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// The states of the work in the directory of a task.
const (
	WorkSaved   = "saved"
	WorkUnsaved = "unsaved"
	WorkUnknown = "unknown"
)

// TaskWork says whether the work of one directory below tasks/ is on the remote.
type TaskWork struct {
	// Task is the name of the directory, which is the ID of the task.
	Task  string `json:"task"`
	State string `json:"state"`
	// Reason says why the state is unknown.
	Reason string `json:"reason,omitempty"`
}

// WorkOfTasks looks at everything below tasks/ and gives each entry to report.
// What it cannot read or does not know is unknown, never saved.
func (w *Workspace) WorkOfTasks(ctx context.Context, report func(TaskWork) error) error {
	entries, err := os.ReadDir(filepath.Join(w.root, "tasks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the task directories: %w", err)
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := report(w.workOf(ctx, e)); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) workOf(ctx context.Context, e fs.DirEntry) TaskWork {
	out := TaskWork{Task: e.Name(), State: WorkUnknown}
	id, err := uuid.Parse(e.Name())
	if err != nil || !e.IsDir() {
		out.Reason = "this is not the directory of a task"
		return out
	}
	dir, err := w.TaskDir(id)
	if err != nil {
		out.Reason = err.Error()
		return out
	}
	// HoldsUnpushed takes a directory without both as empty. Here nothing vouches for it.
	m, ok := w.readMeta(dir)
	if !ok || m.Repository == "" || m.recordedBranch() == "" {
		out.Reason = "the record of the task cannot be read"
		return out
	}
	held, err := w.HoldsUnpushed(ctx, id, m.recordedBranch())
	switch {
	case err != nil:
		out.Reason = err.Error()
	case held:
		out.State = WorkUnsaved
	default:
		out.State = WorkSaved
	}
	return out
}

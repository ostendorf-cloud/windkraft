// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// installLocks holds one lock for each mise data folder. A lock is a channel of
// size 1, so the wait for it ends with a context.
type installLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

func (l *installLocks) get(key string) chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks == nil {
		l.locks = map[string]chan struct{}{}
	}
	if l.locks[key] == nil {
		l.locks[key] = make(chan struct{}, 1)
	}
	return l.locks[key]
}

// lockInstall is the lock of `mise install` for the run of a task. In a box the
// runs of one repository share the mise data folder, without a box all
// repositories share the one of the user. It is nil for a box without a known
// repository, which shares no folder.
func (r *Runner) lockInstall(taskID uuid.UUID, boxed bool) func(context.Context) (func(), error) {
	key := ""
	if boxed {
		var ok bool
		if key, ok = r.o.Workspace.TaskRepository(taskID); !ok {
			return nil
		}
	}
	lock := r.installs.get(key)
	return func(ctx context.Context) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select {
		case lock <- struct{}{}:
			return func() { <-lock }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

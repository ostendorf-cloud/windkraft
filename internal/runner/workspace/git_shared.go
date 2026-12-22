// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"os"
	"time"
)

// Lock takes the lock of a key and returns its release. The key names a
// repository, so one clone is never changed by two runs at once.
func (w *Workspace) Lock(key string) func() { return w.lock(key) }

// Git runs git in a directory with the credentials and the limits of the
// workspace: no prompt, no shell, and no argument that git could read as an
// option. It drops the output.
func (w *Workspace) Git(ctx context.Context, timeout time.Duration, dir string, args ...string) error {
	return git(ctx, timeout, dir, args...)
}

// GitOutput is Git and returns what git wrote to its standard output.
func (w *Workspace) GitOutput(ctx context.Context, timeout time.Duration, dir string, args ...string) (string, error) {
	return gitOutput(ctx, timeout, dir, args...)
}

// ReadBranches reads the list of branches of a repository with the environment
// of a run: no prompt and SSH in batch mode. It needs no clone, so it runs in the
// temporary directory, where no configuration of a repository applies.
func ReadBranches(ctx context.Context, url string) error {
	return git(ctx, gitQuickTimeout, os.TempDir(), "ls-remote", "--quiet", "--heads", "--", url)
}

// Timeouts of the git calls.
const (
	// FetchTimeout is the longest a fetch may take.
	FetchTimeout = gitFetchTimeout
	// QuickTimeout is the longest a local git call may take.
	QuickTimeout = gitQuickTimeout
)

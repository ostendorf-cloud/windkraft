// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// CheckWrite writes and removes a small file in the work directory.
func (w *Workspace) CheckWrite() error {
	f, err := os.CreateTemp(w.root, "ready-check-*")
	if err != nil {
		return fmt.Errorf("create a file in the work directory: %w", err)
	}
	name := f.Name()
	_, werr := f.WriteString("ready\n")
	serr := f.Sync()
	cerr := f.Close()
	rerr := os.Remove(name)
	for _, err := range []error{werr, serr, cerr, rerr} {
		if err != nil {
			return fmt.Errorf("write in the work directory: %w", err)
		}
	}
	return nil
}

// CheckPush pushes a commit of the clone of a project repository as a dry run.
// It returns nil when there is no clone or nothing in it to push.
func (w *Workspace) CheckPush(ctx context.Context, url string) error {
	repo, err := wire.ParseRepository(url)
	if err != nil {
		return nil //nolint:nilerr // Only a project repository has a clone and a push.
	}
	repoDir, err := w.repoDir(repo)
	if err != nil {
		return err
	}
	defer w.lock(repo.Key())()
	if _, err := os.Stat(filepath.Join(repoDir, "HEAD")); err != nil {
		return nil //nolint:nilerr // No clone, so there is no push to repeat.
	}
	out, err := runGit(ctx, gitQuickTimeout, w.BaseEnv(), repoDir, "for-each-ref", nil, nil,
		[]string{"for-each-ref", "--count=1", "--format=%(objectname)", "refs/remotes/origin"})
	if err != nil {
		return err
	}
	commit := strings.TrimSpace(out)
	if commit == "" {
		return nil
	}
	_, err = runGit(ctx, gitPushTimeout, w.BaseEnv(), repoDir, "push", nil, nil,
		[]string{"push", "--quiet", "--dry-run", "--", "origin", commit + ":refs/heads/windkraft-preflight-" + uuid.NewString()})
	return err
}

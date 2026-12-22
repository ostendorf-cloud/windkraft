// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"os"
)

// ReadBranches reads the list of branches of a repository with the environment
// of a run: no prompt and SSH in batch mode. It needs no clone, so it runs in the
// temporary directory, where no configuration of a repository applies.
func ReadBranches(ctx context.Context, url string) error {
	return git(ctx, gitQuickTimeout, os.TempDir(), "ls-remote", "--quiet", "--heads", "--", url)
}

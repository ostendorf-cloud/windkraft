// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// oldGoCache is the Go build cache of the runner user. Runs filled it before each got a box of
// its own, and nothing removes it.
const oldGoCache = homeDir + "/.cache/go-build"

// oldCachesStep removes the build cache that runs no longer use.
func (st *state) oldCachesStep() ops.Step {
	return st.step("old-caches", st.oldCachesCheck, st.oldCachesApply)
}

// The check and the removal run as the runner user, as inHome says.
func (st *state) oldCachesCheck(ctx context.Context) (bool, string, error) {
	res, err := st.h.user(ctx, "test -d "+oldGoCache)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return true, "The user " + runnerUser + " has no old build cache" + " (already done).", nil
	}
	allowed, err := st.allowsWithoutBox(ctx)
	if err != nil {
		return false, "", err
	}
	if allowed {
		return true, configPath + " allows work without a box, so runs may use " + oldGoCache + ": it stays.", nil
	}
	return false, "The old build cache " + oldGoCache + " is still there.", nil
}

func (st *state) oldCachesApply(ctx context.Context) error {
	_, err := st.h.run(ctx, "remove the old build cache", asUser("rm -rf -- "+oldGoCache))
	return err
}

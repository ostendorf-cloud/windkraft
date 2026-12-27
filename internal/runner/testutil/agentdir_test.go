// SPDX-License-Identifier: Elastic-2.0

package testutil_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// Agents that start together wait for all who are ahead of them, and on a slow host one of them
// waits for many seconds. The clock is the fake one of synctest.
func TestLockAgentDirWaitsOutALongQueue(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		unlock, err := testutil.LockAgentDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(30*time.Second, unlock)

		unlockSecond, err := testutil.LockAgentDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		unlockSecond()
	})
}

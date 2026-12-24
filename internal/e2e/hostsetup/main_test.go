// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

// Package hostsetup adds a runner host with its command and runs the operations of the host on a
// real system: Ubuntu with systemd and sshd in a container, and the real downloads. The runner is
// the one of this tree, and one test updates to a published release.
package hostsetup

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

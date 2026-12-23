// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

// Package hostsetup runs the system check and the setup of a runner host against a real sshd:
// Ubuntu with systemd in a container, a login user that is not root, and the real downloads.
// The runner is the one of this tree. A machine added with the command of a host runs in the same
// container, and one test updates to a published release.
package hostsetup

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

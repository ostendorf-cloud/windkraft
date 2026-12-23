// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// host is the git of one test: its own configuration and the repositories that
// stand in for GitHub. It sets nothing for the process, so tests run in parallel.
type host struct {
	env []string
	// remote is the bare repository example/shop.
	remote string
}

func newHost(t *testing.T) *host {
	t.Helper()
	remote, env := testutil.GitRemoteEnv(t, "example", "shop")
	return &host{env: env, remote: remote}
}

// git runs git as this host.
func (h *host) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testutil.GitEnv(t, h.env, dir, args...)
}

// workspace is a runner of this host in a directory of its own.
func (h *host) workspace(t *testing.T) *workspace.Workspace {
	t.Helper()
	return h.workspaceAt(t, t.TempDir())
}

// workspaceAt is a runner of this host in root.
func (h *host) workspaceAt(t *testing.T, root string) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ws.Environ = func() []string { return append(os.Environ(), h.env...) }
	return ws
}

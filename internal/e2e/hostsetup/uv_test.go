// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// yamllint is a tool mise installs from PyPI.
const yamllint = "1.37.1"

// installsFromPyPI proves that mise installs a PyPI tool with the uv of the setup, as the runner user
// with the PATH of the service. Once one repository installed uv through mise, there is a uv shim
// without a version, and the shims are first on that PATH: in a folder that sets no uv version the
// shim has to reach the uv of the setup.
func (c *container) installsFromPyPI(t *testing.T, token string) {
	t.Helper()
	v, err := setup.LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	const unit = "/etc/systemd/system/windkraft-runner.service"
	path := strings.TrimSpace(c.shell(t, "sed -n 's/^Environment=PATH=//p' "+unit))
	if !strings.Contains(path, "/mise/shims:") {
		t.Fatalf("the PATH of the service does not start with the shims: %q", path)
	}

	// Each mktemp is a folder of its own, and mise trusts only the one it works in.
	script := `set -e
cd "$(mktemp -d)"
export MISE_TRUSTED_CONFIG_PATHS="$PWD"
mise install uv@` + v.UV.Version + `
mise reshim
test -x "$HOME/.local/share/mise/shims/uv"
cd "$(mktemp -d)"
export MISE_TRUSTED_CONFIG_PATHS="$PWD"
printf '[tools]\nyamllint = "` + yamllint + `"\n' > mise.toml
mise install
yamllint --version
`
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	// -e with a name alone passes the value on from the environment of the test, so the token is in
	// no command line. mise needs it when the API limit of GitHub is used up.
	cmd := exec.CommandContext(ctx, c.engine, "exec", "-e", "GITHUB_TOKEN", c.name, //nolint:gosec // The engine is the developer's own COMPOSE setting.
		"runuser", "-u", "windkraft", "--", "env", "HOME="+runnerHome, "PATH="+path, "sh", "-c", script)
	out, err := cmd.CombinedOutput()
	text := hide(string(out), token)
	if err != nil {
		t.Fatalf("install yamllint with the shims first on PATH: %v\n%s", err, text)
	}
	if !strings.Contains(text, "yamllint "+yamllint) {
		t.Fatalf("yamllint --version does not print %s:\n%s", yamllint, text)
	}
	t.Logf("yamllint from PyPI with the shims first on PATH:\n%s", text)
}

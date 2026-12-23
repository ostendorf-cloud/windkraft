// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// findsPinnedPrograms proves that the runner user, with the PATH of the service, gets the pinned
// mise and gh from /usr/local/bin.
func (c *container) findsPinnedPrograms(t *testing.T) {
	t.Helper()
	v, err := setup.LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	const unit = "/etc/systemd/system/windkraft-runner.service"
	path := strings.TrimSpace(c.shell(t, "sed -n 's/^Environment=PATH=//p' "+unit))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for name, version := range map[string]string{"mise": v.Mise.Version, "gh": v.Gh.Version} {
		out, err := c.command(ctx, "exec", c.name, "runuser", "-u", "windkraft", "--", "env", "HOME="+runnerHome, "PATH="+path,
			"sh", "-ec", "command -v "+name+"\n"+name+" --version")
		if err != nil {
			t.Fatalf("%s as the runner user: %v\n%s", name, err, out)
		}
		if !strings.HasPrefix(out, "/usr/local/bin/"+name+"\n") || !strings.Contains(out, strings.TrimPrefix(version, "v")) {
			t.Errorf("%s is not the pinned %s from /usr/local/bin:\n%s", name, version, out)
		}
	}
}

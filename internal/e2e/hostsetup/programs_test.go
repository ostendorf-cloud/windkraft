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

func (c *container) servicePath(t *testing.T) string {
	t.Helper()
	const unit = "/etc/systemd/system/windkraft-runner.service"
	return strings.TrimSpace(c.shell(t, "sed -n 's/^Environment=PATH=//p' "+unit))
}

// findsPinnedPrograms proves that the runner user, with the PATH of the service, gets the pinned
// mise and gh from /usr/local/bin.
func (c *container) findsPinnedPrograms(t *testing.T) {
	t.Helper()
	v, err := setup.LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	path := c.servicePath(t)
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

func (c *container) runsBoxedTools(t *testing.T) {
	t.Helper()
	path := c.servicePath(t)
	for _, test := range []struct{ name, script, want string }{
		{"rg", `printf 'no match\nmatch\n' | rg -x match`, "match\n"},
		{"jq", `printf '{"value":42}\n' | jq -e .value`, "42\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			out, err := c.command(ctx, "exec", c.name, "runuser", "-u", "windkraft", "--",
				"env", "-i", "HOME="+runnerHome, "PATH="+path,
				"bwrap", "--unshare-user", "--unshare-pid", "--unshare-ipc", "--new-session",
				"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
				"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin", "--ro-bind", "/sbin", "/sbin",
				"--ro-bind", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
				"--ro-bind-try", "/lib32", "/lib32", "--ro-bind-try", "/libx32", "/libx32",
				"--ro-bind", "/etc", "/etc", "--ro-bind", "/opt", "/opt",
				"sh", "-ec", test.script)
			if err != nil {
				t.Fatalf("run in box: %v\n%s", err, out)
			}
			if out != test.want {
				t.Errorf("got %q, want %q", out, test.want)
			}
		})
	}
}

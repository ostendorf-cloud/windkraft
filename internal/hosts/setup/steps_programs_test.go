// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

var oldAptSources = []string{
	"/etc/apt/sources.list.d/windkraft-github-cli.sources",
	"/etc/apt/sources.list.d/windkraft-mise.sources",
}

func stepKeys(steps []gen.HostStep) []string {
	keys := make([]string, 0, len(steps))
	for _, s := range steps {
		keys = append(keys, s.Key)
	}
	return keys
}

// earlierRelease turns a set up host into one of a release that installed gh and mise with apt.
func earlierRelease(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, "0.9.0")
	if steps, ok := r.run(tokenBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	for _, name := range []string{"mise", "gh"} {
		r.fake.Remove("/usr/local/bin/" + name)
		r.fake.Remove("/opt/windkraft-runner/" + name)
		r.fake.Install(name, "1.0.0")
	}
	for _, p := range append(slices.Clone(oldAptSources), "/etc/apt/keyrings/github-cli.gpg", "/etc/apt/keyrings/mise.asc") {
		r.fake.SetContent(p, "of an earlier release")
	}
	current := r.fake.Content(credentialPath)
	r.fake.SetContent(credentialPath, strings.ReplaceAll(current, "/usr/local/bin/gh", "/usr/bin/gh"))
	return r
}

// keptFromEarlierRelease checks what neither a setup nor an update takes away.
func keptFromEarlierRelease(t *testing.T, r *rig) {
	t.Helper()
	for _, name := range []string{"mise", "gh"} {
		if !r.fake.Exists("/usr/local/bin/" + name) {
			t.Errorf("%s is not linked", name)
		}
		if !r.fake.HasPackage(name) {
			t.Errorf("the package %s was removed", name)
		}
	}
	for _, p := range []string{"/etc/apt/keyrings/github-cli.gpg", "/etc/apt/keyrings/mise.asc"} {
		if !r.fake.Exists(p) {
			t.Errorf("%s was deleted", p)
		}
	}
	if got := r.fake.Content(credentialPath); !strings.Contains(got, "!/usr/local/bin/gh auth git-credential") || strings.Contains(got, "/usr/bin/gh") {
		t.Errorf("credential = %q", got)
	}
}

func TestSetupInstallsMiseAndGhFromTheirReleases(t *testing.T) {
	r := newRig(t, "0.9.0")
	steps, ok := r.run(baseBody())
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	keys := stepKeys(steps)
	if i := slices.Index(keys, "uv"); i < 0 || !slices.Equal(keys[i:i+4], []string{"uv", "mise", "gh", "agents"}) {
		t.Errorf("steps = %v", keys)
	}
	commands := strings.Join(r.fake.Applied(), "\n")
	for _, want := range []string{
		"'mise/bin/mise'", "'gh_2.108.0_linux_amd64/bin/gh'",
		"'/opt/windkraft-runner/mise/v2026.12.16/mise' '/usr/local/bin/mise'", "'/opt/windkraft-runner/gh/v2.108.0/gh' '/usr/local/bin/gh'",
	} {
		if !strings.Contains(commands, want) {
			t.Errorf("no command holds %s", want)
		}
	}
	for _, name := range []string{"mise", "gh"} {
		if !r.fake.Exists("/usr/local/bin/"+name) || r.fake.HasPackage(name) {
			t.Errorf("%s: not linked, or installed as a package", name)
		}
	}
	got := changes(t, r, func() { steps, ok = r.run(baseBody()) })
	if !ok || len(got) > 0 {
		t.Fatalf("the second setup: ok = %v, changes = %v", ok, got)
	}
	for _, key := range []string{"mise", "gh"} {
		if m := step(steps, key).Message; !strings.Contains(m, "already done") {
			t.Errorf("%s = %q", key, m)
		}
	}
}

// Without Claude Code no repository of a third party is left, and the package lists of a fresh host
// are still read before the install.
func TestSetupWithoutClaudeCodeReadsThePackageListsFirst(t *testing.T) {
	r := newRig(t, "0.9.0")
	body := baseBody()
	body.Agents.Claude = ptr(false)
	steps, ok := r.run(body)
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	history := r.fake.History()
	install := slices.IndexFunc(history, func(c string) bool { return strings.Contains(c, "Timeout=300 install") })
	update := slices.IndexFunc(history, func(c string) bool { return strings.Contains(c, "Timeout=300 update") })
	if update < 0 || install < 0 || update > install {
		t.Errorf("apt-get update is command %d, the install is command %d", update, install)
	}
	if m := step(steps, "apt-repositories").Message; !strings.Contains(m, "No apt repository") {
		t.Errorf("apt-repositories = %q", m)
	}
}

func TestSetupOnAHostOfAnEarlierRelease(t *testing.T) {
	r := earlierRelease(t)
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	for _, p := range oldAptSources {
		if r.fake.Exists(p) {
			t.Errorf("%s is still there", p)
		}
	}
	keptFromEarlierRelease(t, r)
}

func TestUpdateOfAHostOfAnEarlierRelease(t *testing.T) {
	r := earlierRelease(t)
	got := changes(t, r, func() {
		if steps, ok := r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	keptFromEarlierRelease(t, r)
	for _, c := range got {
		if strings.Contains(c, "apt-get") && (strings.Contains(c, " remove") || strings.Contains(c, " purge")) {
			t.Errorf("a package is removed: %s", c)
		}
	}
}

func TestUpdateWithAnOutdatedLoginKeepsTheOrderOfTheSteps(t *testing.T) {
	r := earlierRelease(t)
	login := r.hostLogin()
	steps, ok := r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]hosts.Step, error) {
		return r.setup.UpdateSteps(target, id, &login)
	})
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	want := []string{"packages", "uv", "mise", "gh", "agents", "logins", "plugins", "runner-binary", "git-access"}
	keys := stepKeys(steps)
	if i := slices.Index(keys, "packages"); i < 0 || !slices.Equal(keys[i:i+len(want)], want) {
		t.Errorf("steps = %v", keys)
	}
}

func TestMiseAndGhFailAsUVDoes(t *testing.T) {
	for _, tt := range []struct {
		name, key, want string
		prepare         func(r *rig)
	}{
		{"no pin of mise", "mise", "no pinned download of mise for the architecture arm64", func(r *rig) { r.fake.Arch = "aarch64"; r.setup.DropProgramArchive("mise", "arm64") }},
		{"no pin of gh", "gh", "no pinned download of gh for the architecture arm64", func(r *rig) { r.fake.Arch = "aarch64"; r.setup.DropProgramArchive("gh", "arm64") }},
		{"another checksum of mise", "mise", "does not match the pinned SHA256 checksum", func(r *rig) { r.fake.FailDownload = "mise-v" }},
		{"another checksum of gh", "gh", "does not match the pinned SHA256 checksum", func(r *rig) { r.fake.FailDownload = "gh_2" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, "0.9.0")
			tt.prepare(r)
			steps, ok := r.run(baseBody())
			if f := failedStep(steps); ok || f.Key != tt.key || !strings.Contains(f.Message, tt.want) {
				t.Fatalf("failed step = %s %q, want %s containing %q", f.Key, f.Message, tt.key, tt.want)
			}
			if r.fake.Exists("/usr/local/bin/" + tt.key) {
				t.Errorf("%s was linked", tt.key)
			}
		})
	}
}

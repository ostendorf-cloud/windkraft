// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

const (
	credentialPath = "/var/lib/windkraft/.config/git/windkraft/credential" //nolint:gosec // a path, not a credential
	rewriteRule    = "[url \"https://github.com/\"]\n\tinsteadOf = git@github.com:\n\tinsteadOf = ssh://git@github.com/\n"
)

func tokenBody() gen.HostSetup {
	b := baseBody()
	b.GhToken = ptr("ghp_git_access_123456")
	return b
}

// oldHost sets a host up with a token and then puts the credential file of 0.8.0 on it.
func oldHost(t *testing.T) (r *rig, current string) {
	t.Helper()
	r = newRig(t, "0.8.0")
	if steps, ok := r.run(tokenBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	current = r.fake.Content(credentialPath)
	r.fake.SetContent(credentialPath, strings.TrimSuffix(current, rewriteRule))
	return r, current
}

func TestCredentialFileComesWithTheToken(t *testing.T) {
	r := newRig(t, "0.8.0")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if r.fake.Exists(credentialPath) {
		t.Error("a setup without a token wrote the credential file")
	}
	if steps, ok := r.run(tokenBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if got := r.fake.Content(credentialPath); !strings.HasSuffix(got, rewriteRule) {
		t.Errorf("credential = %q", got)
	}
}

// git itself applies the written rule, also when the system configuration holds the same one.
func TestCredentialFileRewritesSSHAddresses(t *testing.T) {
	r := newRig(t, "0.8.0")
	if steps, ok := r.run(tokenBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	dir := t.TempDir()
	global, system, empty := filepath.Join(dir, "global"), filepath.Join(dir, "system"), filepath.Join(dir, "empty")
	for path, content := range map[string]string{global: r.fake.Content(credentialPath), system: rewriteRule, empty: ""} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, systemConfig := range []string{empty, system} {
		for _, address := range []string{"git@github.com:owner/repository.git", "ssh://git@github.com/owner/repository.git"} {
			cmd := exec.CommandContext(t.Context(), "git", "ls-remote", "--get-url", address) //nolint:gosec // fixed arguments
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+global, "GIT_CONFIG_SYSTEM="+systemConfig, "GIT_CONFIG_NOSYSTEM=0")
			out, err := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); err != nil || got != "https://github.com/owner/repository.git" {
				t.Errorf("%s with %s: %q, %v", address, filepath.Base(systemConfig), got, err)
			}
		}
	}
}

func TestRepeatWithoutATokenRefreshesTheCredentialFile(t *testing.T) {
	r, current := oldHost(t)
	before := fileSums(r.fake)
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if got := r.fake.Content(credentialPath); got != current {
		t.Errorf("credential = %q", got)
	}
	for path, sum := range fileSums(r.fake) {
		if path != credentialPath && before[path] != sum {
			t.Errorf("%s changed", path)
		}
	}
}

func TestUpdateRefreshesTheCredentialFile(t *testing.T) {
	r, current := oldHost(t)
	before := fileSums(r.fake)
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if got := r.fake.Content(credentialPath); got != current {
		t.Errorf("credential = %q", got)
	}
	after := fileSums(r.fake)
	if len(after) != len(before) {
		t.Errorf("files: %d before, %d after", len(before), len(after))
	}
	for path, sum := range after {
		if path != credentialPath && before[path] != sum {
			t.Errorf("%s changed", path)
		}
	}
	keys := make([]string, 0, len(steps))
	for _, s := range steps {
		keys = append(keys, s.Key)
	}
	if i := slices.Index(keys, "git-access"); i < 0 || keys[i-1] != "runner-binary" || keys[i+1] != "runner-unit" {
		t.Errorf("steps = %v", keys)
	}
	var again []gen.HostStep
	got := changes(t, r, func() { again, ok = r.update(t.Context()) })
	if !ok || len(got) > 0 || !strings.Contains(step(again, "git-access").Message, "already done") {
		t.Errorf("second update: ok = %v, changes = %v, step = %+v", ok, got, step(again, "git-access"))
	}
}

func TestUpdateOfAHostWithoutAGitHubLogin(t *testing.T) {
	r := newRig(t, "0.8.0")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	steps, ok := r.update(t.Context())
	if !ok || r.fake.Exists(credentialPath) {
		t.Fatalf("ok = %v, failed = %+v", ok, failedStep(steps))
	}
	if m := step(steps, "git-access").Message; !strings.Contains(m, "no GitHub login") {
		t.Errorf("message = %q", m)
	}
}

func TestTheCheckRunsAgainOnARunningService(t *testing.T) {
	for _, kind := range []string{"setup", "update"} {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, "0.8.0")
			if steps, ok := r.run(tokenBody()); !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			r.fake.CheckFails = "problem: git cannot read acme/shop"
			var steps []gen.HostStep
			var ok bool
			if kind == "setup" {
				steps, ok = r.run(tokenBody())
			} else {
				steps, ok = r.update(t.Context())
			}
			f := failedStep(steps)
			if ok || f.Key != "runner-check" || !strings.Contains(f.Message, "the service keeps running") || !strings.Contains(f.Message, "cannot read acme/shop") {
				t.Fatalf("ok = %v, failed = %+v", ok, f)
			}
			if !r.fake.Active {
				t.Error("the service was stopped")
			}
			if kind == "update" && (r.reg.enabled || !strings.HasSuffix(f.Message, hosts.RunnerStaysDisabled)) {
				t.Errorf("enabled = %v, message = %q", r.reg.enabled, f.Message)
			}
		})
	}
}

func TestTheStepShowsTheWarningsOfTheCheck(t *testing.T) {
	r := newRig(t, "0.8.0")
	if steps, ok := r.run(tokenBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	r.fake.CheckOutput = "the host is ready\nwarning: not proven for ghp_git_access_123456\n"
	var steps []gen.HostStep
	var ok bool
	got := changes(t, r, func() { steps, ok = r.run(tokenBody()) })
	if !ok || len(got) > 0 {
		t.Fatalf("ok = %v, changes = %v", ok, got)
	}
	m := step(steps, "runner-check").Message
	if !strings.Contains(m, "already done") || !strings.Contains(m, "warning: not proven for [hidden]") || strings.Contains(m, "the host is ready") {
		t.Errorf("message = %q", m)
	}
}

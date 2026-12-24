// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// fullBody is a setup with both agents besides Claude Code.
func fullBody() gen.HostSetup {
	b := baseBody()
	b.Agents = gen.HostSetupAgents{Codex: ptr(true), Antigravity: ptr(true)}
	return b
}

// setUp runs a setup on the rig and fails the test when it fails.
func (r *rig) setUp() {
	r.t.Helper()
	if steps, ok := r.run(fullBody()); !ok {
		r.t.Fatalf("setup failed: %+v", failedStep(steps))
	}
}

// added lists the commands that changed the host between two lists of Applied.
func added(before, after []string) []string {
	var out []string
	rest := slices.Clone(before)
	for _, c := range after {
		if i := slices.Index(rest, c); i >= 0 {
			rest = slices.Delete(rest, i, i+1)
			continue
		}
		out = append(out, c)
	}
	return out
}

func changes(t *testing.T, r *rig, run func()) []string {
	t.Helper()
	before := r.fake.Applied()
	run()
	return added(before, r.fake.Applied())
}

func TestSecondSetupRunsNothingThatChanges(t *testing.T) {
	r := newRig(t, "0.7.1")
	// The person has a key of their own, so the SSH step has something to turn off.
	r.fake.Keys["/root/.ssh/authorized_keys"] = publicKeyLine(t)
	r.setUp()
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.run(fullBody()); !ok {
			t.Fatalf("repeat failed: %+v", failedStep(steps))
		}
	})
	if len(got) > 0 {
		t.Errorf("the second setup changed the host: %v", got)
	}
	for _, s := range steps {
		switch s.Key {
		case "connect", "privileges", "os", "arch", "systemd", "disk", "plugins", "sign-in", "smoke-run":
			continue
		}
		if !strings.Contains(s.Message, "already done") {
			t.Errorf("step %s on repeat: %q", s.Key, s.Message)
		}
	}
}

func TestUpdateBumpsOnlyWhatChanged(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.BumpVersions()
	r.reg.enabled = true
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	var installs, downloads int
	for _, c := range got {
		switch {
		case strings.HasPrefix(c, "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 update"), c == "apt-mark hold claude-code":
		case strings.HasPrefix(c, "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install"):
			installs++
			if !strings.Contains(c, "claude-code=99.0.0-1") {
				t.Errorf("the package claude-code is not at the new version: %s", c)
			}
		case strings.Contains(c, "tar -xzf") && strings.Contains(c, "codex") && strings.Contains(c, "99.0.0"):
			downloads++
		default:
			t.Errorf("the update changed something else: %s", c)
		}
	}
	if installs != 1 || downloads != 1 {
		t.Errorf("installs = %d, agent downloads = %d, commands = %v", installs, downloads, got)
	}
	for _, key := range []string{"packages", "agents"} {
		if m := step(steps, key).Message; strings.Contains(m, "already done") {
			t.Errorf("step %s applied a change and says: %q", key, m)
		}
	}
	for _, key := range []string{"runner-binary", "restart", "runner-check"} {
		if m := step(steps, key).Message; !strings.Contains(m, "already done") {
			t.Errorf("step %s applied without a change: %q", key, m)
		}
	}
	if !slices.Equal(r.reg.setEnabled, []bool{false, true}) || !r.reg.enabled {
		t.Errorf("the runner was set to %v, enabled = %v", r.reg.setEnabled, r.reg.enabled)
	}
}

// codexDir is the folder of the pinned Codex on a host.
func codexDir(t *testing.T) string {
	t.Helper()
	v, err := setup.LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	return "/opt/windkraft-runner/agents/codex/" + v.Agents["codex"].Version
}

// A host that an earlier release set up has the pinned Codex without its second program.
func TestUpdateRepairsACodexWithoutItsSecondProgram(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	missing := codexDir(t) + "/codex-code-mode-host"
	r.fake.Remove(missing)
	r.reg.enabled = true
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	if !r.fake.Exists(missing) {
		t.Errorf("the update did not install %s: %v", missing, got)
	}
	got = changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("second update failed: %+v", failedStep(steps))
		}
	})
	if m := step(steps, "agents").Message; !strings.Contains(m, "already done") {
		t.Errorf("agents on the second update: %q, commands = %v", m, got)
	}
}

func TestUpdateToANewReleaseRestartsTheService(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	// The server is now a newer release: the same host, another Setup.
	newer, err := newSetup(r, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	r.setup = newer
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	if !slices.Contains(got, "systemctl restart windkraft-runner.service") {
		t.Errorf("no restart in %v", got)
	}
	// Again: nothing is left to do.
	got = changes(t, r, func() {
		if steps, ok := r.update(t.Context()); !ok {
			t.Fatalf("second update failed: %+v", failedStep(steps))
		}
	})
	if len(got) > 0 {
		t.Errorf("the second update changed the host: %v", got)
	}
}

func TestUpdateDrainsTheRunnerAndEnablesItAgain(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.SetDrain(time.Millisecond, 30*time.Second, 0)
	r.reg.live, r.reg.liveAfter = 2, []int{1, 0}
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if !slices.Equal(r.reg.setEnabled, []bool{false, true}) || !r.reg.enabled || r.reg.live != 0 {
		t.Errorf("set = %v, enabled = %v, live = %d", r.reg.setEnabled, r.reg.enabled, r.reg.live)
	}
}

func TestUpdateKeepsARunnerEnabledByNobodyDisabled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.reg.enabled = false
	if steps, ok := r.update(t.Context()); !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if r.reg.enabled || slices.Contains(r.reg.setEnabled, true) {
		t.Errorf("the update enabled a runner that a person had disabled: %v", r.reg.setEnabled)
	}
}

func TestUpdateThatWaitsTooLongEnablesTheRunnerAgain(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.SetDrain(time.Millisecond, 30*time.Millisecond, 0)
	r.reg.live = 1
	r.setup.BumpVersions()
	var steps []gen.HostStep
	got := changes(t, r, func() { steps, _ = r.update(t.Context()) })
	f := failedStep(steps)
	if f.Key != "drain" || !strings.Contains(f.Message, "A run is still active on the runner. Pause the runner on the Runners page, wait until its runs have ended, run Update, then resume it.") {
		t.Errorf("failed step = %+v", f)
	}
	if !r.reg.enabled || !slices.Equal(r.reg.setEnabled, []bool{false, true}) {
		t.Errorf("the runner was not enabled again: %v, enabled = %v", r.reg.setEnabled, r.reg.enabled)
	}
	if len(got) > 0 {
		t.Errorf("the update changed the host: %v", got)
	}
	if strings.Contains(f.Message, hosts.RunnerStaysDisabled) {
		t.Error("the message says the runner stays disabled, but it is enabled")
	}
}

func TestUpdateStepAfterTheDrainSaysTheRunnerStaysDisabled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	newer, err := newSetup(r, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	r.setup = newer
	r.fake.FailDownload = "windkraft-runner_"
	steps, ok := r.update(t.Context())
	f := failedStep(steps)
	if ok || f.Key != "runner-binary" || !strings.HasSuffix(f.Message, hosts.RunnerStaysDisabled) {
		t.Fatalf("ok = %v, failed step = %+v", ok, f)
	}
	if r.reg.enabled {
		t.Error("the runner was enabled although the update failed")
	}
}

// The operation reaches its time limit, or the server stops it, after the drain disabled the runner.
func TestUpdateThatIsStoppedAfterTheDrainLeavesTheNote(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.BumpVersions()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.fake.Hook = func(c string) {
		if strings.Contains(c, "Timeout=300 install") {
			cancel()
		}
	}
	steps, ok := r.update(ctx)
	f := failedStep(steps)
	if ok || f.Key == "" || !strings.HasSuffix(f.Message, hosts.RunnerStaysDisabled) {
		t.Fatalf("ok = %v, failed step = %+v", ok, f)
	}
	if r.reg.enabled {
		t.Error("the runner is enabled")
	}
}

func TestDrainLeavesTimeForTheStepsAfterIt(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setup.SetDrain(time.Second, 20*time.Minute, 15*time.Minute)
	if got := r.setup.DrainBudget(t.Context()); got != 20*time.Minute {
		t.Errorf("without a limit: %v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Minute)
	defer cancel()
	if got := r.setup.DrainBudget(ctx); got != 20*time.Minute {
		t.Errorf("with 45 minutes: %v", got)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 25*time.Minute)
	defer cancel()
	if got := r.setup.DrainBudget(ctx); got < 9*time.Minute || got > 10*time.Minute {
		t.Errorf("with 25 minutes left, the wait leaves 15 of them: %v", got)
	}
	ctx, cancel = context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if got := r.setup.DrainBudget(ctx); got != 0 {
		t.Errorf("with 1 minute left: %v", got)
	}
}

func TestUpdateOfADevBuildStopsBeforeTheRunnerIsDisabled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	dev, err := newSetup(r, "dev")
	if err != nil {
		t.Fatal(err)
	}
	r.setup = dev
	steps, ok := r.update(t.Context())
	if ok || failedStep(steps).Key != "installed" || len(r.reg.setEnabled) > 0 {
		t.Errorf("ok = %v, failed = %+v, set = %v", ok, failedStep(steps), r.reg.setEnabled)
	}
}

func TestUpdateReadsTheInstalledAgents(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = gen.HostSetupAgents{Codex: ptr(true)}
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if m := step(steps, "installed").Message; !strings.Contains(m, "codex") || strings.Contains(m, "antigravity") {
		t.Errorf("installed = %q", m)
	}
}

// A host that was set up before windkraft installed uv gets it with an update.
func TestUpdateInstallsUVOnAHostWithoutIt(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.Remove("/usr/local/bin/uv")
	r.fake.Remove("/opt/windkraft-runner/uv")
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if !r.fake.Exists("/usr/local/bin/uv") {
		t.Error("uv is not linked")
	}
	if m := step(steps, "installed").Message; strings.Contains(m, "uv") {
		t.Errorf("uv is no agent program: %q", m)
	}
}

func TestUpdateReplacesAnOlderUVAndNothingElse(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.BumpUV()
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	var downloads int
	for _, c := range got {
		switch {
		case strings.HasPrefix(c, "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 update"):
		case strings.Contains(c, "tar -xzf") && strings.Contains(c, "/opt/windkraft-runner/uv/99.0.0/uv"):
			downloads++
		default:
			t.Errorf("the update changed something else: %s", c)
		}
	}
	if downloads != 1 {
		t.Errorf("uv downloads = %d, commands = %v", downloads, got)
	}
}

// --- guard ---

func TestUpdateAndRemoveRefuseAHostThatIsNotOurs(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*rig)
		want    string
	}{
		{"user with another home", func(r *rig) { r.fake.Home = "/home/windkraft" }, "another home or shell"},
		{"user in another group", func(r *rig) { r.fake.Groups = "windkraft docker" }, "groups"},
		{"configuration of another server", func(r *rig) {
			r.fake.SetContent("/etc/windkraft-runner/config.yaml", "server: https://other.example.com\ntoken_file: /etc/windkraft-runner/token\n")
		}, "points to another server"},
		{"token of another runner", func(r *rig) { r.fake.SetContent("/etc/windkraft-runner/token", "wkr_another_runner_token\n") }, "does not belong to the runner of this host"},
		{"release link that points elsewhere", func(r *rig) { r.fake.Link("/opt/windkraft-runner/current", "/tmp/elsewhere") }, "not a link into"},
		{"release link out of the folder", func(r *rig) { r.fake.Link("/opt/windkraft-runner/current", "/opt/windkraft-runner/../../etc") }, "not a link into"},
	}
	for _, kind := range []string{"update", "remove"} {
		for _, tt := range tests {
			t.Run(kind+" "+tt.name, func(t *testing.T) {
				r := newRig(t, "0.7.1")
				r.setUp()
				tt.prepare(r)
				var steps []gen.HostStep
				var ok bool
				got := changes(t, r, func() {
					if kind == "update" {
						steps, ok = r.update(t.Context())
					} else {
						steps, ok = r.remove()
					}
				})
				f := failedStep(steps)
				if ok || f.Key != "guard" || !strings.Contains(f.Message, tt.want) {
					t.Fatalf("ok = %v, failed = %+v", ok, f)
				}
				if len(got) > 0 || len(r.reg.setEnabled) > 0 || r.reg.cutOffCalls > 0 {
					t.Errorf("a command ran after the guard: %v, set = %v, cut = %d", got, r.reg.setEnabled, r.reg.cutOffCalls)
				}
				for _, s := range steps {
					if s.Key != "guard" && s.State != gen.HostStepStateSucceeded && s.State != gen.HostStepStateSkipped && s.State != gen.HostStepStateFailed {
						t.Errorf("step %s is %s", s.Key, s.State)
					}
				}
			})
		}
	}
}

func TestUpdateNeedsEveryRemnant(t *testing.T) {
	for _, path := range []string{"/etc/windkraft-runner/config.yaml", "/etc/windkraft-runner/token", "/opt/windkraft-runner/current"} {
		t.Run(path, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.setUp()
			r.fake.Remove(path)
			steps, ok := r.update(t.Context())
			if f := failedStep(steps); ok || f.Key != "guard" || !strings.Contains(f.Message, "missing") {
				t.Errorf("ok = %v, failed = %+v", ok, f)
			}
		})
	}
}

func TestGuardNeverSendsTheToken(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	for _, c := range r.host.Commands() {
		if strings.Contains(c, canaryToken) {
			t.Errorf("the token is in a command: %s", c)
		}
	}
}

// --- remove ---

func TestRemoveDeletesTheRunnerAndKeepsThePackages(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	// A link in the home must not lead the removal anywhere.
	r.fake.SetContent("/etc/passwd", "root:x:0:0\n")
	r.fake.Symlinks["/var/lib/windkraft/work/x"] = "/etc"
	steps, ok := r.remove()
	if !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	notSaidAlreadyDone(t, steps)
	if r.fake.UserExists {
		t.Error("the user is still there")
	}
	for _, p := range []string{
		"/var/lib/windkraft", "/var/lib/windkraft/work", "/etc/windkraft-runner", "/etc/windkraft-runner/config.yaml", "/etc/windkraft-runner/token",
		"/opt/windkraft-runner", "/opt/windkraft-runner/current", "/usr/local/bin/codex", "/usr/local/bin/agy", "/usr/local/bin/uv", "/usr/local/bin/mise", "/usr/local/bin/gh", "/usr/local/bin/windkraft-runner",
		"/etc/systemd/system/windkraft-runner.service", "/etc/systemd/system/windkraft-plugins-update.service", "/etc/systemd/system/windkraft-plugins-update.timer",
		"/etc/systemd/system/windkraft-mise-prune.service", "/etc/systemd/system/windkraft-mise-prune.timer",
	} {
		if r.fake.Exists(p) {
			t.Errorf("%s is still there", p)
		}
	}
	for _, p := range []string{"/etc/apt/keyrings/claude-code.asc", "/etc/passwd"} {
		if !r.fake.Exists(p) {
			t.Errorf("%s was deleted", p)
		}
	}
	for _, p := range []string{"claude-code", "git"} {
		if !r.fake.HasPackage(p) {
			t.Errorf("the package %s was removed", p)
		}
	}
	if r.reg.cutOffCalls != 1 || r.reg.enabled {
		t.Errorf("cut off %d times, enabled = %v", r.reg.cutOffCalls, r.reg.enabled)
	}
	if m := step(steps, "packages-stay").Message; !strings.Contains(m, "/etc/apt/keyrings/mise.asc") || !strings.Contains(m, "claude-code") || !strings.Contains(m, "host record") {
		t.Errorf("packages-stay = %q", m)
	}
}

// Only the constant paths and the units are named by a command that deletes.
func TestRemoveIsPathSafe(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.Symlinks["/var/lib/windkraft/work/x"] = "/etc"
	r.fake.SetContent("/etc/passwd", "root:x:0:0\n")
	got := changes(t, r, func() {
		if steps, ok := r.remove(); !ok {
			t.Fatalf("remove failed: %+v", failedStep(steps))
		}
	})
	allowed := []string{
		"rm -rf --one-file-system -- '/var/lib/windkraft'",
		"rm -rf --one-file-system -- '/etc/windkraft-runner'",
		"rm -rf --one-file-system -- '/opt/windkraft-runner'",
		"rm -f -- '/usr/local/bin/codex'",
		"rm -f -- '/usr/local/bin/agy'",
		"rm -f -- '/usr/local/bin/uv'",
		"rm -f -- '/usr/local/bin/mise'",
		"rm -f -- '/usr/local/bin/gh'",
		"rm -f -- '/usr/local/bin/windkraft-runner'",
		"rm -f -- '/etc/systemd/system/windkraft-runner.service' '/opt/windkraft-runner/plugins-update' '/etc/systemd/system/windkraft-plugins-update.service' '/etc/systemd/system/windkraft-plugins-update.timer' '/etc/systemd/system/windkraft-mise-prune.service' '/etc/systemd/system/windkraft-mise-prune.timer'",
		"userdel -r windkraft",
		"systemctl disable --now windkraft-runner.service windkraft-plugins-update.timer windkraft-mise-prune.timer",
		"systemctl daemon-reload",
	}
	for _, c := range got {
		for _, verb := range []string{"rm ", "userdel", "systemctl", "pkill", "chown", "chmod"} {
			if !strings.HasPrefix(c, verb) {
				continue
			}
			if !slices.Contains(allowed, c) && !strings.HasPrefix(c, "pkill -u windkraft;") {
				t.Errorf("a command deletes or changes something that is not on the list: %s", c)
			}
		}
	}
	if !r.fake.Exists("/etc/passwd") {
		t.Error("/etc/passwd was deleted")
	}
	for _, c := range r.host.Commands() {
		if strings.Contains(c, "/etc/passwd") || strings.Contains(c, "work/x") {
			t.Errorf("a command names a path of the home: %s", c)
		}
	}
}

func TestRemoveOnlyDeletesLinksIntoTheRunnerFolder(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.Link("/usr/local/bin/codex", "/usr/bin/other-codex")
	r.fake.Link("/usr/local/bin/uv", "/usr/bin/other-uv")
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	if !r.fake.Exists("/usr/local/bin/codex") {
		t.Error("a link that points elsewhere was deleted")
	}
	if !r.fake.Exists("/usr/local/bin/uv") {
		t.Error("a uv that points elsewhere was deleted")
	}
	if r.fake.Exists("/usr/local/bin/agy") {
		t.Error("the link into the runner folder is still there")
	}
}

func TestRemoveRefusesWhileARunIsActive(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.reg.live = 1
	var steps []gen.HostStep
	var ok bool
	got := changes(t, r, func() { steps, ok = r.remove() })
	f := failedStep(steps)
	if ok || f.Key != "idle" || f.Message != hosts.MsgRunActive {
		t.Fatalf("ok = %v, failed = %+v", ok, f)
	}
	if len(got) > 0 || len(r.reg.setEnabled) > 0 || !r.reg.enabled {
		t.Errorf("changes = %v, set = %v, enabled = %v", got, r.reg.setEnabled, r.reg.enabled)
	}
}

func TestRemoveThatStoppedHalfwayContinues(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.FailUserdel = 1
	steps, ok := r.remove()
	f := failedStep(steps)
	if ok || f.Key != "user" || r.reg.cutOffCalls != 0 {
		t.Fatalf("ok = %v, failed = %+v, cut = %d", ok, f, r.reg.cutOffCalls)
	}
	if !r.fake.Exists("/var/lib/windkraft") {
		t.Error("the home was deleted although the user stayed")
	}
	steps, ok = r.remove()
	if !ok {
		t.Fatalf("the second remove failed: %+v", failedStep(steps))
	}
	for _, key := range []string{"idle", "units"} {
		if m := step(steps, key).Message; !strings.Contains(m, "already done") {
			t.Errorf("step %s on the second run: %q", key, m)
		}
	}
	if r.fake.UserExists || r.reg.cutOffCalls != 1 {
		t.Errorf("user = %v, cut = %d", r.fake.UserExists, r.reg.cutOffCalls)
	}
}

func TestRemoveAgainChangesNothing(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.remove(); !ok {
			t.Fatalf("the second remove failed: %+v", failedStep(steps))
		}
	})
	if len(got) > 0 || r.reg.cutOffCalls != 1 {
		t.Errorf("changes = %v, cut = %d", got, r.reg.cutOffCalls)
	}
	for _, key := range []string{"idle", "units", "user", "config", "files", "registration"} {
		if m := step(steps, key).Message; !strings.Contains(m, "already done") {
			t.Errorf("step %s on the second run: %q", key, m)
		}
	}
}

func TestRemoveOfAnUnreachableHostChangesNothing(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.port = l.Addr().(*net.TCPAddr).Port
	// The listener keeps the port and drops every connection, so no other process can answer on it.
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	var steps []gen.HostStep
	var ok bool
	got := changes(t, r, func() { steps, ok = r.remove() })
	if ok || failedStep(steps).Key != "connect" {
		t.Fatalf("ok = %v, failed = %+v", ok, failedStep(steps))
	}
	if len(got) > 0 || r.reg.cutOffCalls != 0 || len(r.reg.setEnabled) > 0 || !r.reg.enabled {
		t.Errorf("changes = %v, cut = %d, set = %v", got, r.reg.cutOffCalls, r.reg.setEnabled)
	}
}

func TestRemoveNamesTheTasksWithUnpushedWork(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	pushed, unpushed, unknown := uuid.New(), uuid.New(), uuid.New()
	r.reg.tasks = map[uuid.UUID]int64{pushed: 5, unpushed: 712}
	r.fake.Unpushed = map[string]int{pushed.String(): 0, unpushed.String(): 3, unknown.String(): 1, "../../etc": 2}
	steps, ok := r.remove()
	if !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	m := step(steps, "unpushed-work").Message
	if !strings.Contains(m, "#712") || strings.Contains(m, "#5") || strings.Contains(m, "etc") || !strings.Contains(m, "1 more") {
		t.Errorf("unpushed-work = %q", m)
	}
	// The work is read as the runner user, and no hook or monitor of the repository runs.
	var read bool
	for _, c := range r.host.Commands() {
		if strings.Contains(c, "rev-list --count --branches --not --remotes") {
			read = true
			if !strings.Contains(c, "runuser -u windkraft -- ") || !strings.Contains(c, "core.hooksPath=/dev/null") || !strings.Contains(c, "core.fsmonitor=") {
				t.Errorf("the read of the work is not safe: %s", c)
			}
		}
	}
	if !read {
		t.Error("the work was not read")
	}
}

func TestRemoveWithoutUnpushedWorkSaysSo(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	steps, ok := r.remove()
	if !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	if m := step(steps, "unpushed-work").Message; !strings.Contains(m, "No task") {
		t.Errorf("unpushed-work = %q", m)
	}
}

// newSetup builds another Setup for the host of the rig: the server of another release.
func newSetup(r *rig, version string) (*setup.Setup, error) {
	opt := r.setup.Options()
	opt.Version = version
	s, err := setup.New(opt)
	if err != nil {
		return nil, err
	}
	s.SetRestart(time.Millisecond, time.Millisecond, 30*time.Second)
	return s, nil
}

func TestRemoveDoesNotCallAFailedReadNoUnpushedWork(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.FailRunuser = "runuser: Authentication failure"
	steps, ok := r.remove()
	if !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	m := step(steps, "unpushed-work").Message
	if strings.Contains(m, "No task") || !strings.Contains(m, "unknown") || !strings.Contains(m, "Authentication failure") {
		t.Errorf("unpushed-work = %q", m)
	}
}

func TestRemoveAgainSaysTheWorkIsGone(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	steps, ok := r.remove()
	if !ok {
		t.Fatalf("second remove failed: %+v", failedStep(steps))
	}
	if m := step(steps, "unpushed-work").Message; !strings.Contains(m, "already gone") {
		t.Errorf("unpushed-work = %q", m)
	}
}

// A check that cannot run fails the step at once, as in every other operation: its apply does not run.
func TestUpdateCheckThatErrorsDoesNotApplyAndSaysTheRunnerStaysDisabled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.setup.BumpVersions()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.fake.Hook = func(c string) {
		if strings.Contains(c, "${Package}") {
			cancel()
		}
	}
	var steps []gen.HostStep
	var ok bool
	got := changes(t, r, func() { steps, ok = r.update(ctx) })
	f := failedStep(steps)
	if ok || f.Key != "packages" || !strings.HasSuffix(f.Message, hosts.RunnerStaysDisabled) || !strings.Contains(f.Message, "could not run") {
		t.Fatalf("ok = %v, failed = %+v", ok, f)
	}
	for _, c := range got {
		if strings.Contains(c, "apt-get") {
			t.Errorf("the apply ran after a failed check: %s", c)
		}
	}
}

// A person signs a further account in with windkraft-runner, so the setup puts it on the PATH, and
// a host that was set up before gets the link with the next update.
func TestSetupPutsTheRunnerOnThePath(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	const link = "/usr/local/bin/windkraft-runner"
	if !r.fake.Exists(link) {
		t.Fatal("the setup made no link")
	}
	r.fake.Remove(link)
	if steps, ok := r.update(t.Context()); !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if !r.fake.Exists(link) {
		t.Error("the update did not make the missing link")
	}
}

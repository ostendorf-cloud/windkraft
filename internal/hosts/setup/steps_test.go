// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// selfProgram is the program on the machine that the runner is installed from.
const selfProgram = "/opt/windkraft-host/current/windkraft-runner"

//nolint:gosec // A canary the tests look for, not a credential.
const canaryToken = "wkr_CANARY_RUNNER_TOKEN_1f9"

type capacity = ops.Capacity

type fakeRegistrar struct {
	programs []string
	calls    int
	// capacity is what the last registration asked for.
	capacity []capacity
	// gone makes the registrar report that the runner of the host was deleted.
	gone bool
	// cut is set by CutOff: the host has no runner then.
	cut bool
	// enabled is the flag of the runner.
	enabled bool
	// away keeps an enabled runner from being connected, and notReady is the reason a connected one gives.
	away         bool
	notReady     string
	outsideHours bool
	// comes says whether an away runner has connected by now.
	comes func() bool
	// live is the number of live runs. After each call of LiveRuns it takes the next of liveAfter, when there is one.
	live      int
	liveAfter []int
	// onLive runs when the runs are read.
	onLive func()
	// owner is the token hash the runner of the host owns.
	owner        []byte
	setEnabled   []bool
	cutOffCalls  int
	failSetState error
	// failResume fails every try to enable the runner.
	failResume error
	// tasks maps the ID of a task to its number.
	tasks map[uuid.UUID]int64
	// What the operations noted about the login of the host.
	loginVersion *int64
	loginPlugins []string
	hasLogin     *bool
}

func (r *fakeRegistrar) LoginStarting(context.Context, uuid.UUID) error {
	if r.loginVersion == nil {
		r.loginVersion = new(int64)
	}
	return nil
}

func (r *fakeRegistrar) LoginSent(_ context.Context, _ uuid.UUID, v int64) error {
	r.loginVersion = &v
	return nil
}

func (r *fakeRegistrar) SetLoginPlugins(_ context.Context, _ uuid.UUID, ids []string) error {
	r.loginPlugins = append([]string(nil), ids...)
	return nil
}

func (r *fakeRegistrar) SetHasLogin(_ context.Context, _ uuid.UUID, has bool) error {
	r.hasLogin = &has
	return nil
}

func (r *fakeRegistrar) LoginRemoved(context.Context, uuid.UUID) error {
	r.loginVersion, r.loginPlugins, r.hasLogin = nil, nil, new(false)
	return nil
}

func (r *fakeRegistrar) HasRunner(context.Context, uuid.UUID) (bool, error) {
	return r.calls > 0 && !r.gone && !r.cut, nil
}

func (r *fakeRegistrar) Register(_ context.Context, _ uuid.UUID, p ops.RegisterParams) (ops.Registration, error) {
	r.calls++
	r.capacity = p.Capacity
	r.gone, r.cut, r.enabled = false, false, true
	r.owner = token.Hash(canaryToken)
	return ops.Registration{RunnerID: uuid.New(), Token: canaryToken, Created: true}, nil
}

func (r *fakeRegistrar) Enabled(context.Context, uuid.UUID) (bool, error) {
	return r.enabled && r.calls > 0 && !r.cut, nil
}

func (r *fakeRegistrar) SetEnabled(_ context.Context, _ uuid.UUID, on bool) (bool, error) {
	if r.failSetState != nil && !on {
		return false, r.failSetState
	}
	if r.failResume != nil && on {
		return false, r.failResume
	}
	was := r.enabled
	r.enabled = on
	r.setEnabled = append(r.setEnabled, on)
	return was, nil
}

// Connection is connected when the runner is enabled, unless the test keeps it away.
func (r *fakeRegistrar) Connection(ctx context.Context, id uuid.UUID) (ops.RunnerConnection, error) {
	if r.programs != nil {
		return ops.RunnerConnection{RunnerID: id, ConnectionID: uuid.New(), Connected: true, AgentTypes: r.programs}, nil
	}
	on, err := r.Enabled(ctx, id)
	if err != nil || !on || (r.away && (r.comes == nil || !r.comes())) {
		return ops.RunnerConnection{}, err
	}
	return ops.RunnerConnection{Connected: true, NotReady: r.notReady, OutsideHours: r.outsideHours}, nil
}

func (r *fakeRegistrar) LiveRuns(context.Context, uuid.UUID) (int, error) {
	if r.onLive != nil {
		r.onLive()
	}
	n := r.live
	if len(r.liveAfter) > 0 {
		r.live, r.liveAfter = r.liveAfter[0], r.liveAfter[1:]
	}
	return n, nil
}

func (r *fakeRegistrar) CutOff(context.Context, uuid.UUID) error {
	r.cutOffCalls++
	r.cut, r.enabled = true, false
	return nil
}

func (r *fakeRegistrar) RunnerOwnsToken(_ context.Context, _ uuid.UUID, hash []byte) (bool, error) {
	return !r.cut && r.owner != nil && bytes.Equal(hash, r.owner), nil
}

func (r *fakeRegistrar) TaskNumbers(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	out := map[uuid.UUID]int64{}
	for _, id := range ids {
		if n, ok := r.tasks[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}

type rig struct {
	t      *testing.T
	fake   *setuptest.Host
	host   *hoststest.Host
	reg    *fakeRegistrar
	setup  *setup.Setup
	hostID uuid.UUID
	// store is the stored login the operations use.
	store runnerlogin.Login
}

// hostLogin is the store and what the host has of it, as the handlers give it to an operation.
func (r *rig) hostLogin() ops.HostLogin {
	return ops.HostLogin{Login: r.store, Version: r.reg.loginVersion, Installed: r.reg.loginPlugins}
}

func newRig(t *testing.T, version string) *rig {
	t.Helper()
	fake := setuptest.New()
	host := hoststest.New(nil)
	host.Handle(fake.Answer)
	reg := &fakeRegistrar{}
	s, err := setup.New(setup.Options{Version: version, ServerURL: "https://windkraft.example.com", Registrar: reg, SelfProgram: selfProgram})
	if err != nil {
		t.Fatal(err)
	}
	// The limit only ends a connection that hangs, so a slow machine does not reach it.
	// A test that expects the failure sets a short one itself.
	s.SetReconnect(time.Millisecond, 10*time.Millisecond, 30*time.Second)
	s.SetRestart(time.Millisecond, time.Millisecond, 30*time.Second)
	s.SetConnect(time.Millisecond, 30*time.Second)
	return &rig{t: t, fake: fake, host: host, reg: reg, setup: s, hostID: uuid.New()}
}

// run runs a setup and returns its steps.
func (r *rig) run(body gen.HostSetup) ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runWith(r.t.Context(), body)
}

// runWith runs a setup that ctx can stop.
func (r *rig) runWith(ctx context.Context, body gen.HostSetup) ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runOp(ctx, func(t ops.Target, id uuid.UUID) ([]ops.Step, error) {
		return r.setup.Steps(t, id, body, r.hostLogin())
	})
}

// update runs an update.
func (r *rig) update(ctx context.Context) ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runOp(ctx, func(t ops.Target, id uuid.UUID) ([]ops.Step, error) { return r.setup.UpdateSteps(t, id, nil, nil) })
}

// remove runs a remove.
func (r *rig) remove() ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runOp(r.t.Context(), func(t ops.Target, id uuid.UUID) ([]ops.Step, error) { return r.setup.RemoveSteps(t, id, false) })
}

// removeSaved runs the strict remove of a rented host.
func (r *rig) removeSaved() ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runOp(r.t.Context(), func(t ops.Target, id uuid.UUID) ([]ops.Step, error) { return r.setup.RemoveSteps(t, id, true) })
}

// hostID is the host of the rig: the same one in every operation.
func (r *rig) runOp(ctx context.Context, build func(ops.Target, uuid.UUID) ([]ops.Step, error)) ([]gen.HostStep, bool) {
	r.t.Helper()
	steps, err := build(ops.Target{Prove: r.host.Prove}, r.hostID)
	if err != nil {
		r.t.Fatal(err)
	}
	var last []gen.HostStep
	ok := ops.Run(ctx, steps, &ops.Session{Remote: r.host}, time.Now, func(l []gen.HostStep) { last = append([]gen.HostStep(nil), l...) })
	return last, ok
}

func ptr[T any](v T) *T { return &v }

func baseBody() gen.HostSetup {
	return gen.HostSetup{Agents: &gen.HostSetupAgents{}, RunnerName: ptr("Build Host 1"), AllowedRepositories: &[]string{"acme/shop"}}
}

func step(steps []gen.HostStep, key string) gen.HostStep {
	for _, s := range steps {
		if s.Key == key {
			return s
		}
	}
	return gen.HostStep{}
}

func failedStep(steps []gen.HostStep) gen.HostStep {
	for _, s := range steps {
		if s.State == gen.HostStepStateFailed {
			return s
		}
	}
	return gen.HostStep{}
}

// notSaidAlreadyDone is for an operation on a host where every step had something to apply.
func notSaidAlreadyDone(t *testing.T, steps []gen.HostStep) {
	t.Helper()
	for _, s := range steps {
		// The step box finds bubblewrap, which the step packages installed, and only tests it.
		// A new host has no old build cache.
		if s.Key != "box" && s.Key != "old-caches" && strings.Contains(s.Message, "already done") {
			t.Errorf("step %s did its work and says: %q", s.Key, s.Message)
		}
	}
}

func TestSetupThenRepeatChangesNothing(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Codex: ptr(true), Antigravity: ptr(true)}
	steps, ok := r.run(body)
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	notSaidAlreadyDone(t, steps)
	if r.reg.calls != 1 {
		t.Errorf("registrations = %d, want 1", r.reg.calls)
	}
	signIn := ops.SignInFromMessage(step(steps, "sign-in").Message)
	if len(signIn) != 3 || signIn[0].AgentType != gen.Claude || !strings.Contains(signIn[2].Command, "agy login --no-browser") {
		t.Errorf("sign-in = %+v", signIn)
	}
	if !r.fake.Active || !r.fake.Enabled {
		t.Error("the service is not enabled and started")
	}
	for _, file := range []string{"codex", "codex-code-mode-host"} {
		if path := codexDir(t) + "/" + file; !r.fake.Exists(path) {
			t.Errorf("%s was not installed", path)
		}
	}
	before := len(r.fake.Applied())
	steps, ok = r.run(body)
	if !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if after := len(r.fake.Applied()); after != before {
		t.Errorf("the repeat changed the host: %d commands more: %v", after-before, r.fake.Applied()[before:])
	}
	if r.reg.calls != 1 {
		t.Errorf("the repeat registered again: %d", r.reg.calls)
	}
	for _, key := range []string{"user", "apt-repositories", "packages", "uv", "mise", "gh", "agents", "runner-binary", "register", "logins", "plugins", "service", "runner-check"} {
		if m := step(steps, key).Message; !strings.Contains(m, "already done") && key != "plugins" {
			t.Errorf("step %s on repeat: %q", key, m)
		}
	}
}

func TestSetupInstallsUVWithoutAnAgentToChoose(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents.Claude = new(bool)
	steps, ok := r.run(body)
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if !r.fake.Exists("/usr/local/bin/uv") {
		t.Error("uv is not linked")
	}
	// The archive of uv holds its programs in a folder that is named after the architecture.
	if commands := strings.Join(r.fake.Applied(), "\n"); !strings.Contains(commands, "uv-x86_64-unknown-linux-musl/uv") {
		t.Error("the setup does not unpack uv from the folder of its archive")
	}
	got := changes(t, r, func() { steps, ok = r.run(body) })
	if !ok || len(got) > 0 {
		t.Fatalf("the second setup: ok = %v, changes = %v", ok, got)
	}
	if m := step(steps, "uv").Message; !strings.Contains(m, "already done") {
		t.Errorf("uv = %q", m)
	}
	// Claude Code is a choice too, so the message must not claim that it was installed.
	if m := step(steps, "agents").Message; m != "Codex and Antigravity were not chosen." {
		t.Errorf("agents = %q", m)
	}
}

// The runner comes from the program of the service, which the script of the command downloads from
// the releases and verifies. This holds the address of the releases.
func TestSetupInstallsTheRunnerFromItsOwnProgram(t *testing.T) {
	r := newRig(t, "1.2.3")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	commands := strings.Join(r.fake.Applied(), "\n")
	if !strings.Contains(commands, "install -m 0755 -o root -g root '"+selfProgram+"' /opt/windkraft-runner/1.2.3/windkraft-runner") || strings.Contains(commands, "windkraft-runner_") {
		t.Errorf("the runner is not installed from the program of the service: %s", commands)
	}
	if _, base, _, _ := r.setup.Release(); base != "https://github.com/ostendorf-cloud/windkraft/releases/download/" {
		t.Errorf("releases = %q", base)
	}
}

func TestSetupSteps(t *testing.T) {
	tests := []struct {
		name    string
		version string
		prepare func(*setuptest.Host, *rig)
		body    func(*gen.HostSetup)
		failed  string
		want    string
		after   func(*testing.T, *setuptest.Host)
	}{
		{
			name: "key with another checksum", version: "0.7.1", failed: "apt-repositories", want: "does not match the pinned SHA-256",
			prepare: func(f *setuptest.Host, _ *rig) { f.FailKeySum = true },
			after: func(t *testing.T, f *setuptest.Host) {
				for p := range f.Files {
					if strings.HasSuffix(p, ".sources") {
						t.Errorf("%s was written although the key failed", p)
					}
				}
			},
		},
		{
			name: "key with another fingerprint", version: "0.7.1", failed: "apt-repositories", want: "does not have the pinned fingerprint",
			prepare: func(f *setuptest.Host, _ *rig) { f.FailKeyFpr = true },
		},
		{
			name: "user with sudo", version: "0.7.1", failed: "user", want: "has sudo rights",
			prepare: func(f *setuptest.Host, _ *rig) { f.UserExists, f.Sudoers = true, "/etc/sudoers.d/windkraft\n" },
			after: func(t *testing.T, f *setuptest.Host) {
				for _, c := range f.Applied() {
					if strings.Contains(c, "useradd") || strings.Contains(c, "install -d") {
						t.Errorf("the step changed the host: %s", c)
					}
				}
			},
		},
		{
			name: "user with an extra group", version: "0.7.1", failed: "user", want: "must be in its own group only",
			prepare: func(f *setuptest.Host, _ *rig) { f.UserExists, f.Groups = true, "windkraft docker" },
		},
		{
			name: "no pin for the architecture", version: "0.7.1", failed: "agents", want: "no pinned download of codex for the architecture arm64",
			prepare: func(f *setuptest.Host, r *rig) { f.Arch = "aarch64"; r.setup.DropArchive("codex", "arm64") },
			body:    func(b *gen.HostSetup) { b.Agents.Codex = ptr(true) },
		},
		{
			name: "agent download with another checksum", version: "0.7.1", failed: "agents", want: "does not match the pinned SHA256 checksum",
			prepare: func(f *setuptest.Host, _ *rig) { f.FailDownload = "codex" },
			body:    func(b *gen.HostSetup) { b.Agents.Codex = ptr(true) },
		},
		{
			name: "no pin of uv for the architecture", version: "0.7.1", failed: "uv", want: "no pinned download of uv for the architecture arm64",
			prepare: func(f *setuptest.Host, r *rig) { f.Arch = "aarch64"; r.setup.DropUVArchive("arm64") },
		},
		{
			name: "uv download with another checksum", version: "0.7.1", failed: "uv", want: "does not match the pinned SHA256 checksum",
			prepare: func(f *setuptest.Host, _ *rig) { f.FailDownload = "uv-x86_64" },
			after: func(t *testing.T, f *setuptest.Host) {
				if f.Exists("/usr/local/bin/uv") {
					t.Error("uv was linked although the checksum failed")
				}
			},
		},
		{
			name: "a server without a release version", version: "dev", failed: "runner-binary", want: "no release version",
		},
		{
			name: "runner check fails", version: "0.7.1", failed: "runner-check", want: "the service stays stopped",
			prepare: func(f *setuptest.Host, _ *rig) { f.CheckFails = "problem: git has no identity" },
			after: func(t *testing.T, f *setuptest.Host) {
				if f.Active {
					t.Error("the service was started")
				}
			},
		},
		{
			name: "duplicate plugin installs are removed", version: "0.7.1", failed: "",
			prepare: func(f *setuptest.Host, _ *rig) {
				f.Installed = `{"version":2,"plugins":{"skills@market":[{"scope":"user","gitCommitSha":"x"},{"scope":"project","projectPath":"/w/1"},{"scope":"project","projectPath":"/w/2"}]}}`
			},
			body: func(b *gen.HostSetup) {
				b.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "acme/skills", Ref: ptr("v1.0.0"), Plugin: "skills@market"}}
			},
			after: func(t *testing.T, f *setuptest.Host) {
				if _, ok := f.Files["/var/lib/windkraft/.claude/plugins/installed_plugins.json"]; !ok {
					t.Error("installed_plugins.json was not rewritten")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, tt.version)
			if tt.prepare != nil {
				tt.prepare(r.fake, r)
			}
			body := baseBody()
			if tt.body != nil {
				tt.body(&body)
			}
			steps, ok := r.run(body)
			if tt.failed == "" {
				if !ok {
					t.Fatalf("setup failed: %+v", failedStep(steps))
				}
			} else {
				f := failedStep(steps)
				if ok || f.Key != tt.failed || !strings.Contains(f.Message, tt.want) {
					t.Fatalf("failed step = %s %q, want %s containing %q", f.Key, f.Message, tt.failed, tt.want)
				}
			}
			if tt.after != nil {
				tt.after(t, r.fake)
			}
		})
	}
}

// privateKey makes an OpenSSH private key for a test.
func privateKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

func TestLoginsNeverInACommandLine(t *testing.T) {
	r := newRig(t, "0.7.1")
	key := privateKey(t)
	body := baseBody()
	body.GitName, body.GitEmail = ptr("Canary Name"), ptr("canary-mail@example.com")
	body.SigningKey = ptr(key)
	body.GhToken = ptr("ghp_CANARY_GH_TOKEN_55")
	body.ClaudeEnv = ptr("ANTHROPIC_CANARY=claude-canary-value-77")
	body.MiseEnv = ptr("GITHUB_TOKEN=mise-canary-value-99")
	body.ClaudeSettings = ptr(`{"env":{"X":"settings-canary-value-11"}}`)
	steps, ok := r.run(body)
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	canaries := []string{"Canary Name", "canary-mail@example.com", strings.TrimSpace(key), "ghp_CANARY_GH_TOKEN_55", "claude-canary-value-77", "mise-canary-value-99", "settings-canary-value-11", canaryToken}
	runs := r.host.Runs()
	for _, run := range runs {
		for _, c := range canaries {
			if strings.Contains(run.Command, c) {
				t.Errorf("a command line holds a login: %.80s", run.Command)
			}
		}
	}
	for _, s := range steps {
		for _, c := range canaries {
			if strings.Contains(s.Message, c) {
				t.Errorf("the message of %s holds a login", s.Key)
			}
		}
	}
	// Each secret arrived on the input of the command that writes its file.
	want := map[string]string{
		"/var/lib/windkraft/.config/gh/hosts.yml":             "ghp_CANARY_GH_TOKEN_55",
		"/var/lib/windkraft/.ssh/signing_key":                 strings.TrimSpace(key),
		"/etc/windkraft-runner/claude.env":                    "claude-canary-value-77",
		"/etc/windkraft-runner/mise.env":                      "mise-canary-value-99",
		"/var/lib/windkraft/.claude/settings.json":            "settings-canary-value-11",
		"/var/lib/windkraft/.config/git/windkraft/user-email": "canary-mail@example.com",
		"/etc/windkraft-runner/token":                         canaryToken,
		"/var/lib/windkraft/.config/git/allowed_signers":      "canary-mail@example.com ssh-ed25519",
	}
	for path, secret := range want {
		found := false
		for _, run := range runs {
			if strings.Contains(run.Command, "mv -fT") && strings.Contains(run.Command, path) && strings.Contains(string(run.Stdin), secret) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s did not arrive on the input of its write command", path)
		}
	}
}

func TestFailureMessageHidesLogins(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.CheckFails = "gh: bad credentials ghp_CANARY_GH_TOKEN_55 and " + canaryToken
	body := baseBody()
	body.GhToken = ptr("ghp_CANARY_GH_TOKEN_55")
	steps, ok := r.run(body)
	f := failedStep(steps)
	if ok || f.Key != "runner-check" {
		t.Fatalf("failed step = %+v", f)
	}
	if strings.Contains(f.Message, "ghp_CANARY_GH_TOKEN_55") || strings.Contains(f.Message, canaryToken) || !strings.Contains(f.Message, "[hidden]") {
		t.Errorf("message = %q", f.Message)
	}
}

func TestSetupStopsAtAConflictingAptSource(t *testing.T) {
	const foreign = "/etc/apt/sources.list.d/github-cli.list"
	// aptChanges are the changes of the step apt-repositories and of the ones after it.
	aptChanges := func(commands []string) []string {
		var out []string
		for _, c := range commands {
			if strings.Contains(c, "apt-get") || strings.Contains(c, "/etc/apt/") {
				out = append(out, c)
			}
		}
		return out
	}
	check := func(t *testing.T, steps []gen.HostStep, ok bool) {
		t.Helper()
		f := failedStep(steps)
		if ok || f.Key != "apt-repositories" {
			t.Fatalf("failed step = %+v", f)
		}
		for _, want := range []string{foreign, "Remove the entry", "Conflicting values set for option Signed-By"} {
			if !strings.Contains(f.Message, want) {
				t.Errorf("message %q lacks %q", f.Message, want)
			}
		}
	}
	t.Run("first setup", func(t *testing.T) {
		r := newRig(t, "0.7.1")
		r.fake.SourceConflicts = []string{foreign}
		steps, ok := r.run(baseBody())
		check(t, steps, ok)
		if got := aptChanges(r.fake.Applied()); len(got) != 0 {
			t.Errorf("the host changed: %v", got)
		}
	})
	t.Run("repeat with the files of windkraft in place", func(t *testing.T) {
		r := newRig(t, "0.7.1")
		if steps, ok := r.run(baseBody()); !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		steps, ok := r.run(baseBody())
		if !ok || !strings.Contains(step(steps, "apt-repositories").Message, "already done") {
			t.Fatalf("repeat without a conflict: %+v", step(steps, "apt-repositories"))
		}
		before := len(r.fake.Applied())
		r.fake.SourceConflicts = []string{foreign}
		steps, ok = r.run(baseBody())
		check(t, steps, ok)
		if after := r.fake.Applied(); len(after) != before {
			t.Errorf("the host changed: %d commands more", len(after)-before)
		}
	})
}

func fileSums(f *setuptest.Host) map[string]string {
	out := map[string]string{}
	for path, file := range f.Files {
		out[path] = file.Sum()
	}
	return out
}

func TestRepeatWithoutLoginsKeepsTheFiles(t *testing.T) {
	r := newRig(t, "0.7.1")
	key := privateKey(t)
	body := baseBody()
	body.GitName, body.GitEmail = ptr("Some Person"), ptr("person@example.com")
	body.SigningKey = ptr(key)
	body.GhToken = ptr("ghp_keep_me_123456")
	body.ClaudeEnv = ptr("CLAUDE_CODE_OAUTH_TOKEN=keep-this-oauth-token")
	body.MiseEnv = ptr("GITHUB_TOKEN=keep-this-mise-token")
	body.ClaudeSettings = ptr(`{"theme":"dark"}`)
	body.ClaudeJson = ptr(`{"x":1}`)
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	before := fileSums(r.fake)

	// The same host, the form without any login.
	empty := baseBody()
	steps, ok := r.run(empty)
	if !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	after := fileSums(r.fake)
	for path, sum := range before {
		if after[path] != sum {
			t.Errorf("%s changed on a repeat without logins", path)
		}
	}
	if len(after) != len(before) {
		t.Errorf("files: %d before, %d after", len(before), len(after))
	}

	// A repeat that gives one login keeps the others, the git identity and the signing included.
	only := baseBody()
	only.GhToken = ptr("ghp_new_token_654321")
	if steps, ok := r.run(only); !ok {
		t.Fatalf("repeat with one login failed: %+v", failedStep(steps))
	}
	changed := after
	after = fileSums(r.fake)
	for path, sum := range changed {
		want := sum
		if path == "/var/lib/windkraft/.config/gh/hosts.yml" {
			if after[path] == sum {
				t.Error("the new token was not written")
			}
			continue
		}
		if after[path] != want {
			t.Errorf("%s changed although its login was not given", path)
		}
	}
}

func TestEnvKeepsTheLoginsAndAddsTheUsageLine(t *testing.T) {
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	// A person put a token into the file by hand, and the line of the setup is gone.
	r.fake.SetContent("/etc/windkraft-runner/claude.env", "CLAUDE_CODE_OAUTH_TOKEN=by-hand\n")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	got := r.fake.Content("/etc/windkraft-runner/claude.env")
	if !strings.Contains(got, "CLAUDE_CODE_OAUTH_TOKEN=by-hand") || !strings.Contains(got, "DISABLE_EXTRA_USAGE_COMMAND=1") {
		t.Errorf("claude.env = %q", got)
	}
}

func pluginBody(ref string) gen.HostSetup {
	b := baseBody()
	b.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "acme/skills", Ref: ptr(ref), Plugin: "skills@market"}}
	return b
}

func TestAnotherPluginRefMovesThePin(t *testing.T) {
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(pluginBody("v1.0.0")); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if got := r.fake.Marketplaces["market"]; got != "v1.0.0" {
		t.Fatalf("pin = %q", got)
	}
	// The same pin changes nothing.
	n := len(r.fake.Applied())
	if steps, ok := r.run(pluginBody("v1.0.0")); !ok || len(r.fake.Applied()) != n {
		t.Fatalf("repeat changed the host or failed: %+v", failedStep(steps))
	}
	if steps, ok := r.run(pluginBody("v2.0.0")); !ok {
		t.Fatalf("new pin failed: %+v", failedStep(steps))
	}
	if got := r.fake.Marketplaces["market"]; got != "v2.0.0" {
		t.Errorf("pin = %q, want v2.0.0", got)
	}
}

// TestCommitRefPinsByTheMarketplaceEntry: a commit ref belongs to the marketplace, so
// the entry of the plugin decides which commit the install must record.
func TestCommitRefPinsByTheMarketplaceEntry(t *testing.T) {
	t.Parallel()
	const (
		ref   = "1657301b81098a34999b00dd260c1f4cbd84c8c7"
		sha   = "522986dabe61efd8bee711a6ffe30df679cf6195"
		other = "0000000000000000000000000000000000000000"
	)
	entry := func(source string) string {
		return `{"name":"market","plugins":[{"name":"other","source":"./other"},{"name":"skills","source":` + source + `}]}`
	}
	pinned := entry(`{"source":"url","url":"https://github.com/acme/other.git","sha":"` + sha + `"}`)
	unpinned := entry(`{"source":"url","url":"https://github.com/acme/other.git"}`)
	path := entry(`"./skills"`)
	const refusal = `skills@market comes from another repository and its marketplace pins no commit for it, so "ref" cannot be a commit`
	for _, tc := range []struct {
		name, ref, catalog, recorded string
		// failed is a part of the message of the failed step, empty when the setup passes.
		failed  string
		install bool
	}{
		{name: "entry with sha", ref: ref, catalog: pinned, recorded: sha, install: true},
		{name: "entry with sha, another commit", ref: ref, catalog: pinned, recorded: ref, failed: "not at the pinned commit", install: true},
		{name: "entry without sha", ref: ref, catalog: unpinned, recorded: ref, failed: refusal},
		{name: "path entry", ref: ref, catalog: path, recorded: ref, install: true},
		{name: "path entry, another commit", ref: ref, catalog: path, recorded: other, failed: "not at the pinned commit", install: true},
		{name: "no entry", ref: ref, catalog: `{"name":"market","plugins":[]}`, recorded: ref, failed: "has no entry for skills@market"},
		{name: "no marketplace.json", ref: ref, recorded: ref, failed: "is missing or cannot be read"},
		{name: "invalid marketplace.json", ref: ref, catalog: `{"plugins":[`, recorded: ref, failed: "is not valid"},
		{name: "tag, entry without sha", ref: "v1.0.0", catalog: unpinned, recorded: sha, install: true},
		{name: "no ref, entry without sha", catalog: unpinned, recorded: sha, install: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			r.fake.Catalogs = map[string]setuptest.Catalog{"acme/skills": {Name: "market", JSON: tc.catalog}}
			r.fake.InstallSha = tc.recorded
			body := pluginBody(tc.ref)
			if tc.ref == "" {
				(*body.Plugins)[0].Ref = nil
			}
			steps, ok := r.run(body)
			if ok != (tc.failed == "") {
				t.Fatalf("ok = %v, failed step %+v", ok, failedStep(steps))
			}
			if got := failedStep(steps); tc.failed != "" && (got.Key != "plugins" || !strings.Contains(got.Message, tc.failed)) {
				t.Errorf("failed step = %+v, want plugins with %q", got, tc.failed)
			}
			installed := strings.Contains(strings.Join(r.fake.Applied(), "\n"), "claude plugin install")
			if installed != tc.install {
				t.Errorf("claude plugin install ran = %v, want %v", installed, tc.install)
			}
			if tc.failed != "" {
				return
			}
			n := len(r.fake.Applied())
			if steps, ok := r.run(body); !ok || len(r.fake.Applied()) != n {
				t.Errorf("a repeat: ok = %v, %+v, changes %v", ok, failedStep(steps), r.fake.Applied()[n:])
			}
		})
	}
}

func TestRunnerDeletedInTheAppIsRegisteredAgain(t *testing.T) {
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	r.reg.gone = true
	steps, ok := r.run(baseBody())
	if !ok || r.reg.calls != 2 {
		t.Fatalf("ok = %v, registrations = %d, step = %+v", ok, r.reg.calls, step(steps, "register"))
	}
}

func TestLinksInTheHomeAreNeverFollowedAsRoot(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.GhToken = ptr("ghp_link_test_123456")
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	// An agent run left links where the setup writes: files and folders of the home.
	links := []string{
		"/var/lib/windkraft/.claude/settings.json",
		"/var/lib/windkraft/.claude.json",
		"/var/lib/windkraft/work",
	}
	for _, l := range links {
		r.fake.Symlinks[l] = "/etc/passwd"
	}
	if steps, ok := r.run(body); !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if len(r.fake.ThroughLinks) > 0 {
		t.Errorf("root changed through links: %v", r.fake.ThroughLinks)
	}
	if len(r.fake.Symlinks) > 0 {
		t.Errorf("links left in place: %v", r.fake.Symlinks)
	}
}

func TestAddProgramDrainsAndVerifiesTheNewReport(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setup.SetDrain(time.Millisecond, time.Second, 0)
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatal(failedStep(steps))
	}
	r.reg.live, r.reg.liveAfter = 1, []int{0}
	r.reg.programs = []string{"claude"}
	form := gen.HostSetup{AddAgent: new(gen.AddCodex)}
	if steps, ok := r.run(form); ok || !strings.Contains(failedStep(steps).Message, "did not report codex") || !r.reg.enabled || r.reg.live != 0 {
		t.Fatalf("missing report: %+v", failedStep(steps))
	}
	r.reg.enabled = false
	r.reg.programs = []string{"claude", "codex"}
	if steps, ok := r.run(form); !ok || r.reg.enabled || r.reg.calls != 1 || !strings.Contains(step(steps, "agents").Message, "stays paused. Resume it on the Runners page") {
		t.Fatalf("retry: %+v", steps)
	}
	r.reg.enabled = true
	if steps, ok := r.run(form); !ok || !r.reg.enabled || strings.Contains(step(steps, "agents").Message, "paused") {
		t.Fatalf("retry of a resumed runner: %+v", steps)
	}
}

func TestAddProgramRefusesTruncatedConfiguration(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatal(failedStep(steps))
	}
	const path = "/etc/windkraft-runner/config.yaml"
	full := r.fake.Content(path) + "\n#" + strings.Repeat("x", 1<<20) + "\nother: keep\n"
	r.fake.SetContent(path, full)
	before := len(r.reg.setEnabled)
	steps, ok := r.run(gen.HostSetup{AddAgent: new(gen.AddCodex)})
	if ok || !strings.Contains(failedStep(steps).Message, "complete runner configuration") || len(r.reg.setEnabled) != before || r.fake.Content(path) != full {
		t.Fatalf("incomplete read: %+v", failedStep(steps))
	}
}

func TestAddProgramWithAnActiveRunSaysToInstallAgain(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]bool{"too long": false, "stopped": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			if steps, ok := r.run(baseBody()); !ok {
				t.Fatal(failedStep(steps))
			}
			ctx, want := t.Context(), "wait until its runs have ended, start the installation again, then resume it."
			r.setup.SetDrain(time.Millisecond, 30*time.Millisecond, 0)
			if stop {
				r.setup.SetDrain(time.Millisecond, time.Hour, 0)
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				r.reg.onLive = cancel
				want = "the installation stopped while it waited"
			}
			r.reg.live = 1
			steps, ok := r.runWith(ctx, gen.HostSetup{AddAgent: new(gen.AddCodex)})
			f := failedStep(steps)
			if ok || !strings.Contains(f.Message, want) || strings.Contains(strings.ToLower(f.Message), "update") || strings.Contains(f.Message, hosts.RunnerStaysDisabled) || !r.reg.enabled {
				t.Fatalf("enabled = %v, step = %+v", r.reg.enabled, f)
			}
		})
	}
}

// The operation reaches its time limit after the drain.
func TestAddProgramThatIsStoppedRestoresThePause(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		paused bool
		resume error
	}{
		"running":       {},
		"paused before": {paused: true},
		"resume fails":  {resume: errors.New("the database is away")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			if steps, ok := r.run(baseBody()); !ok {
				t.Fatal(failedStep(steps))
			}
			r.reg.programs = []string{"claude", "codex"}
			r.reg.enabled, r.reg.failResume = !tc.paused, tc.resume
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r.fake.Hook = func(c string) {
				if c == "systemctl restart windkraft-runner.service" {
					cancel()
				}
			}
			form := gen.HostSetup{AddAgent: new(gen.AddCodex)}
			steps, ok := r.runWith(ctx, form)
			f := failedStep(steps)
			if ok || f.Key != "agents" || r.reg.enabled != (!tc.paused && tc.resume == nil) || strings.HasSuffix(f.Message, hosts.RunnerStaysDisabled) != (tc.resume != nil) {
				t.Fatalf("enabled = %v, step = %+v", r.reg.enabled, f)
			}
			// A person resumes the runner when the step says so, then starts the installation again.
			r.fake.Hook, r.reg.failResume = nil, nil
			r.reg.enabled = !tc.paused
			if steps, ok = r.run(form); !ok || r.reg.enabled == tc.paused {
				t.Fatalf("retry: enabled = %v, steps = %+v", r.reg.enabled, steps)
			}
		})
	}
}

// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
)

const (
	gitDir     = "/var/lib/windkraft/.config/git/windkraft/"
	userName   = gitDir + "user-name"
	userEmail  = gitDir + "user-email"
	signing    = gitDir + "signing"
	credential = gitDir + "credential"
	signKey    = "/var/lib/windkraft/.ssh/signing_key"
	signers    = "/var/lib/windkraft/.config/git/allowed_signers"
	ghLogin    = "/var/lib/windkraft/.config/gh/hosts.yml"
	configYAML = "/etc/windkraft-runner/config.yaml"
)

//nolint:gosec // A canary the tests look for, not a credential.
const storedToken = "ghp_CANARY_STORED_TOKEN_77"

func testKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(pem.EncodeToMemory(block)))
}

// fullStore is a store with every value, at version 1.
func fullStore(t *testing.T) runnerlogin.Login {
	t.Helper()
	return runnerlogin.Login{
		Version:    1,
		GitName:    runnerlogin.Field{Value: "Stored Bot", Version: 1},
		GitEmail:   runnerlogin.Field{Value: "stored@example.com", Version: 1},
		GhToken:    runnerlogin.Field{Value: storedToken, Version: 1},
		SigningKey: runnerlogin.Field{Value: testKey(t), Version: 1},
	}
}

// login runs the operation logins.
func (r *rig) login() ([]gen.HostStep, bool) {
	r.t.Helper()
	return r.runOp(r.t.Context(), func(t ops.Target, id uuid.UUID) ([]ops.Step, error) {
		return r.setup.LoginSteps(t, id, r.hostLogin())
	})
}

// change bumps the store and lets edit change it.
func (r *rig) change(edit func(l *runnerlogin.Login, v int64)) {
	r.store.Version++
	edit(&r.store, r.store.Version)
}

func (r *rig) mustSetUp(body gen.HostSetup) []gen.HostStep {
	r.t.Helper()
	steps, ok := r.run(body)
	if !ok {
		r.t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	return steps
}

func (r *rig) mustLogin() []gen.HostStep {
	r.t.Helper()
	steps, ok := r.login()
	if !ok {
		r.t.Fatalf("logins failed: %+v", failedStep(steps))
	}
	return steps
}

// changedBy lists the commands an operation used to change the host.
func (r *rig) changedBy(op func()) []string {
	before := len(r.fake.History())
	op()
	return r.fake.History()[before:]
}

func noSecret(t *testing.T, steps []gen.HostStep, secrets ...string) {
	t.Helper()
	for _, s := range steps {
		for _, secret := range secrets {
			if strings.Contains(s.Message, secret) {
				t.Errorf("the message of %s holds a stored value: %s", s.Key, s.Message)
			}
		}
	}
}

func TestSetupTakesTheStoredLogin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	steps := r.mustSetUp(baseBody())
	for path, want := range map[string]string{userName: "Stored Bot", userEmail: "stored@example.com", ghLogin: storedToken, signKey: "OPENSSH PRIVATE KEY"} {
		if got := r.fake.Content(path); !strings.Contains(got, want) {
			t.Errorf("%s lacks %q", path, want)
		}
	}
	if r.reg.loginVersion == nil || *r.reg.loginVersion != 1 || r.reg.hasLogin == nil || !*r.reg.hasLogin {
		t.Errorf("noted version %v, has login %v", r.reg.loginVersion, r.reg.hasLogin)
	}
	noSecret(t, steps, storedToken, "OPENSSH PRIVATE KEY")
	if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
		t.Errorf("a second run changed the host: %v", got)
	}
}

func TestASentValueWinsUntilTheStoreChanges(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	body := baseBody()
	body.GitName = ptr("Form Bot")
	r.mustSetUp(body)
	if got := r.fake.Content(userName); !strings.Contains(got, "Form Bot") {
		t.Fatalf("user-name = %q", got)
	}
	if *r.reg.loginVersion != 1 {
		t.Errorf("the host does not count as current: %d", *r.reg.loginVersion)
	}
	r.change(func(l *runnerlogin.Login, v int64) {
		l.GhToken = runnerlogin.Field{Value: "ghp_NEXT_TOKEN_1", Version: v}
	})
	r.mustLogin()
	if got := r.fake.Content(userName); !strings.Contains(got, "Stored Bot") {
		t.Errorf("the next change does not overwrite the sent value: %q", got)
	}
}

func TestLoginsReplacesAndRestartsNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	config := r.fake.Content(configYAML)
	r.change(func(l *runnerlogin.Login, v int64) {
		l.GhToken = runnerlogin.Field{Value: "ghp_NEXT_TOKEN_1", Version: v}
	})
	changed := r.changedBy(func() {
		noSecret(t, r.mustLogin(), "ghp_NEXT_TOKEN_1")
	})
	if !strings.Contains(r.fake.Content(ghLogin), "ghp_NEXT_TOKEN_1") {
		t.Error("the token was not replaced")
	}
	for _, cmd := range changed {
		if strings.Contains(cmd, "systemctl") {
			t.Errorf("the service was touched: %s", cmd)
		}
	}
	if r.fake.Content(configYAML) != config {
		t.Error("config.yaml changed")
	}
	if *r.reg.loginVersion != 2 {
		t.Errorf("version = %d, want 2", *r.reg.loginVersion)
	}
}

func TestClearedFieldsAreRemoved(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		field func(*runnerlogin.Login) *runnerlogin.Field
		gone  []string
	}{
		"name":  {func(l *runnerlogin.Login) *runnerlogin.Field { return &l.GitName }, []string{userName}},
		"email": {func(l *runnerlogin.Login) *runnerlogin.Field { return &l.GitEmail }, []string{userEmail}},
		// The config that makes git sign goes with the key, so a commit still works.
		"signing key": {func(l *runnerlogin.Login) *runnerlogin.Field { return &l.SigningKey }, []string{signing, signKey, signers}},
		"token":       {func(l *runnerlogin.Login) *runnerlogin.Field { return &l.GhToken }, []string{ghLogin, credential}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			r.store = fullStore(t)
			r.mustSetUp(baseBody())
			for _, p := range tt.gone {
				if !r.fake.Exists(p) {
					t.Fatalf("%s was not written", p)
				}
			}
			r.change(func(l *runnerlogin.Login, v int64) { *tt.field(l) = runnerlogin.Field{Version: v} })
			r.mustLogin()
			for _, p := range tt.gone {
				if r.fake.Exists(p) {
					t.Errorf("%s is still there", p)
				}
			}
			if r.reg.hasLogin == nil || *r.reg.hasLogin {
				t.Error("the host still counts as having a login")
			}
			if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
				t.Errorf("a second run changed the host: %v", got)
			}
		})
	}
}

func TestANeverSetFieldKeepsTheFileOfTheHost(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.GitName = ptr("By Hand")
	r.mustSetUp(body)
	r.change(func(l *runnerlogin.Login, v int64) { l.GhToken = runnerlogin.Field{Value: storedToken, Version: v} })
	r.mustLogin()
	if !strings.Contains(r.fake.Content(userName), "By Hand") {
		t.Errorf("user-name = %q", r.fake.Content(userName))
	}
}

func TestAHostThatMissedAClearRemovesLater(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	r.change(func(l *runnerlogin.Login, v int64) { l.GhToken = runnerlogin.Field{Version: v} })
	// The host was offline. Another change comes before it is reached.
	r.change(func(l *runnerlogin.Login, v int64) { l.GitName = runnerlogin.Field{Value: "Later Bot", Version: v} })
	r.mustLogin()
	if r.fake.Exists(ghLogin) {
		t.Error("the token is still there")
	}
	// A login entered by hand after the clear survives an unrelated change.
	r.fake.SetContent(ghLogin, "github.com:\n  oauth_token: by-hand\n")
	r.change(func(l *runnerlogin.Login, v int64) { l.GitName = runnerlogin.Field{Value: "Last Bot", Version: v} })
	r.mustLogin()
	if !strings.Contains(r.fake.Content(ghLogin), "by-hand") {
		t.Errorf("the login entered by hand is gone: %q", r.fake.Content(ghLogin))
	}
}

func listOf(ids ...string) []gen.HostSetupPlugin {
	out := []gen.HostSetupPlugin{}
	for _, id := range ids {
		out = append(out, gen.HostSetupPlugin{Marketplace: "acme/" + id[strings.IndexByte(id, '@')+1:], Plugin: id})
	}
	return out
}

func TestPluginsOfTheList(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.store.Plugins = listOf("one@skills")
	r.mustSetUp(baseBody())
	if !strings.Contains(r.fake.Installed, "one@skills") || !slices.Equal(r.reg.loginPlugins, []string{"one@skills"}) {
		t.Fatalf("installed %s, noted %v", r.fake.Installed, r.reg.loginPlugins)
	}
	if strings.Contains(r.fake.Content(configYAML), "required_plugins") {
		t.Error("a plugin of the list is required")
	}
	// A plugin a person installed, which the list then names too: the list never owns it.
	r.fake.Installed = strings.Replace(r.fake.Installed, `"plugins":{`, `"plugins":{"hand@other":[{"scope":"user"}],`, 1)
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = listOf("two@skills", "hand@other") })
	config := r.fake.Content(configYAML)
	r.mustLogin()
	if strings.Contains(r.fake.Installed, "one@skills") || !strings.Contains(r.fake.Installed, "two@skills") {
		t.Errorf("installed %s", r.fake.Installed)
	}
	if !slices.Equal(r.reg.loginPlugins, []string{"two@skills"}) {
		t.Errorf("noted %v", r.reg.loginPlugins)
	}
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = listOf() })
	r.mustLogin()
	if strings.Contains(r.fake.Installed, "two@skills") || !strings.Contains(r.fake.Installed, "hand@other") {
		t.Errorf("installed %s", r.fake.Installed)
	}
	if r.fake.Content(configYAML) != config {
		t.Error("config.yaml changed")
	}
	if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
		t.Errorf("a second run changed the host: %v", got)
	}
}

func TestPluginsRepeatAfterAFailure(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = listOf("one@skills") })
	// The command prints a stored value: it must not reach a message.
	r.fake.FailPlugin = "no access with " + storedToken
	steps, ok := r.login()
	if ok || failedStep(steps).Key != "plugins" {
		t.Fatalf("ok = %v, failed = %+v", ok, failedStep(steps))
	}
	noSecret(t, steps, storedToken)
	if *r.reg.loginVersion != 1 {
		t.Errorf("a failed operation counts as current: %d", *r.reg.loginVersion)
	}
	r.fake.FailPlugin = ""
	r.mustLogin()
	if !strings.Contains(r.fake.Installed, "one@skills") || *r.reg.loginVersion != 2 {
		t.Errorf("installed %s, version %d", r.fake.Installed, *r.reg.loginVersion)
	}
}

func TestLoginsGuard(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	r.fake.SetContent(configYAML, "server: https://elsewhere.example.com\n")
	changed := r.changedBy(func() {
		if steps, ok := r.login(); ok || failedStep(steps).Key != "guard" {
			t.Fatalf("ok = %v, failed = %+v", ok, failedStep(steps))
		}
	})
	if len(changed) != 0 {
		t.Errorf("changed %v", changed)
	}
}

func TestRemoveForgetsTheLogin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	if r.reg.loginVersion != nil || len(r.reg.loginPlugins) != 0 || *r.reg.hasLogin {
		t.Errorf("version %v, plugins %v, has %v", r.reg.loginVersion, r.reg.loginPlugins, *r.reg.hasLogin)
	}
}

func TestUpdateBringsAnOutdatedHostUp(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	r.change(func(l *runnerlogin.Login, v int64) {
		l.GhToken = runnerlogin.Field{Value: "ghp_NEXT_TOKEN_1", Version: v}
	})
	login := r.hostLogin()
	steps, ok := r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
		plan := &hostwire.PluginPlan{Entries: login.Login.Plugins, Installed: login.Installed}
		login.Login.Plugins = nil
		login.Installed = nil
		return r.setup.UpdateSteps(target, id, &login, plan)
	})
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if !strings.Contains(r.fake.Content(ghLogin), "ghp_NEXT_TOKEN_1") || *r.reg.loginVersion != 2 {
		t.Error("the update did not send the login")
	}
}

func TestLoginCheck(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	probe := func() {
		steps, ok := r.runOp(t.Context(), func(_ ops.Target, id uuid.UUID) ([]ops.Step, error) {
			return append(ops.CheckSteps(), r.setup.LoginCheckStep(id)), nil
		})
		if !ok {
			t.Fatalf("the check failed: %+v", failedStep(steps))
		}
		if step(steps, "login").Message == "" {
			t.Error("the step says nothing")
		}
	}
	if probe(); r.reg.hasLogin == nil || *r.reg.hasLogin {
		t.Error("a new host has a login")
	}
	r.store = fullStore(t)
	r.mustSetUp(baseBody())
	r.reg.hasLogin = nil
	if probe(); r.reg.hasLogin == nil || !*r.reg.hasLogin {
		t.Error("a set up host has no login")
	}
}

func pinned(ref string, ids ...string) []gen.HostSetupPlugin {
	out := listOf(ids...)
	for i := range out {
		out[i].Ref = ptr(ref)
	}
	return out
}

// listRig is a host that was set up with a list of plugins.
func listRig(t *testing.T, list []gen.HostSetupPlugin) *rig {
	t.Helper()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.store.Plugins = list
	r.mustSetUp(baseBody())
	return r
}

// toList changes the list, runs logins and checks that a second run changes nothing.
func (r *rig) toList(list []gen.HostSetupPlugin) []gen.HostStep {
	r.t.Helper()
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = list })
	steps := r.mustLogin()
	if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
		r.t.Errorf("a second run changed the host: %v", got)
	}
	return steps
}

// wantPlugins checks which of the plugins are installed, and what the list owns.
func (r *rig) wantPlugins(installed []string, noted ...string) {
	r.t.Helper()
	for _, id := range []string{"one@skills", "two@skills", "hand@skills"} {
		if got, want := strings.Contains(r.fake.Installed, `"`+id+`"`), slices.Contains(installed, id); got != want {
			r.t.Errorf("%s installed = %v, want %v", id, got, want)
		}
	}
	got := slices.Sorted(slices.Values(r.reg.loginPlugins))
	if !slices.Equal(got, noted) {
		r.t.Errorf("noted %v, want %v", got, noted)
	}
}

func TestAFailedInstallCanBeTakenOffTheList(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf())
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = listOf("one@skills") })
	r.fake.FailPlugin = "not found in marketplace"
	if _, ok := r.login(); ok {
		t.Fatal("the failed install passed")
	}
	r.fake.FailPlugin = ""
	r.toList(listOf())
	r.wantPlugins(nil)
}

func TestAPluginUninstalledByHandCanBeTakenOffTheList(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf("one@skills"))
	r.fake.Installed = `{"version":2,"plugins":{}}`
	r.toList(listOf())
	r.wantPlugins(nil)
}

func TestAnotherPluginAtANewRef(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills"))
	r.toList(pinned("v2.0.0", "two@skills"))
	r.wantPlugins([]string{"two@skills"}, "two@skills")
	if got := r.fake.Marketplaces["skills"]; got != "v2.0.0" {
		t.Errorf("marketplace at %q", got)
	}
}

func TestANewRefOfTheList(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills", "two@skills"))
	r.toList(pinned("v2.0.0", "one@skills", "two@skills"))
	r.wantPlugins([]string{"one@skills", "two@skills"}, "one@skills", "two@skills")
	if got := r.fake.Marketplaces["skills"]; got != "v2.0.0" {
		t.Errorf("marketplace at %q", got)
	}
}

func TestAForeignPluginKeepsItsMarketplace(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills"))
	r.fake.Installed = strings.Replace(r.fake.Installed, `"plugins":{`, `"plugins":{"hand@skills":[{"scope":"user"}],`, 1)
	steps := r.toList(pinned("v2.0.0", "one@skills", "two@skills"))
	r.wantPlugins([]string{"one@skills", "hand@skills"}, "one@skills")
	msg := step(steps, "plugins").Message
	for _, want := range []string{`one@skills stays at "v1.0.0"`, "two@skills is not installed", "another plugin uses its marketplace"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q: %s", want, msg)
		}
	}
}

func TestTwoRefsOfOneMarketplace(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills"))
	steps := r.toList(append(pinned("v1.0.0", "one@skills"), pinned("v2.0.0", "two@skills")...))
	r.wantPlugins([]string{"one@skills"}, "one@skills")
	if msg := step(steps, "plugins").Message; !strings.Contains(msg, "two@skills is not installed") {
		t.Errorf("message: %s", msg)
	}
}

// from moves the marketplace of the plugins to the repository of another owner.
func from(owner string, list []gen.HostSetupPlugin) []gen.HostSetupPlugin {
	for i := range list {
		list[i].Marketplace = owner + list[i].Marketplace[strings.IndexByte(list[i].Marketplace, '/'):]
	}
	return list
}

func (r *rig) wantRepo(want string) {
	r.t.Helper()
	if got := r.fake.MarketRepos["skills"]; got != want {
		r.t.Errorf("marketplace from %q, want %q", got, want)
	}
}

func TestANewRepositoryOfTheList(t *testing.T) {
	t.Parallel()
	for name, id := range map[string]string{"an installed plugin": "one@skills", "a plugin that is not installed": "two@skills"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := listRig(t, listOf("one@skills"))
			r.toList(from("fork", listOf(id)))
			r.wantPlugins([]string{id}, id)
			r.wantRepo("fork/skills")
		})
	}
}

func TestAnotherCaseOfTheRepositoryIsTheSame(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf("one@skills"))
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = from("ACME", listOf("one@skills")) })
	for _, cmd := range r.changedBy(func() { r.mustLogin() }) {
		if strings.Contains(cmd, "claude plugin") {
			t.Errorf("the plugin was touched: %s", cmd)
		}
	}
}

func TestAForeignPluginKeepsItsRepository(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf("one@skills"))
	r.fake.Installed = strings.Replace(r.fake.Installed, `"plugins":{`, `"plugins":{"hand@skills":[{"scope":"user"}],`, 1)
	steps := r.toList(from("fork", listOf("one@skills", "two@skills")))
	r.wantPlugins([]string{"one@skills", "hand@skills"}, "one@skills")
	r.wantRepo("acme/skills")
	msg := step(steps, "plugins").Message
	for _, want := range []string{"one@skills stays from acme/skills", "two@skills is not installed", "another plugin uses its marketplace"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q: %s", want, msg)
		}
	}
}

func TestTwoRepositoriesOfOneMarketplace(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf("one@skills"))
	steps := r.toList(append(listOf("one@skills"), from("fork", listOf("two@skills"))...))
	r.wantPlugins([]string{"one@skills"}, "one@skills")
	r.wantRepo("acme/skills")
	if msg := step(steps, "plugins").Message; !strings.Contains(msg, "two@skills is not installed") {
		t.Errorf("message: %s", msg)
	}
}

func TestANewRepositoryOfASetupFile(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	for _, owner := range []string{"acme", "fork"} {
		body := baseBody()
		list := from(owner, listOf("one@skills"))
		body.Plugins = &list
		r.mustSetUp(body)
		r.wantRepo(owner + "/skills")
		r.wantPlugins([]string{"one@skills"})
	}
}

func TestTheListRefusesACommitThatPinsNothing(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf())
	r.fake.Catalogs = map[string]setuptest.Catalog{
		"acme/skills": {Name: "skills", JSON: `{"plugins":[{"name":"one","source":{"source":"github","repo":"else/one"}}]}`},
	}
	r.change(func(l *runnerlogin.Login, _ int64) {
		l.Plugins = pinned(strings.Repeat("a", 40), "one@skills")
	})
	steps, ok := r.login()
	if ok || failedStep(steps).Key != "plugins" || !strings.Contains(failedStep(steps).Message, "another repository") {
		t.Fatalf("ok = %v, failed = %+v", ok, failedStep(steps))
	}
	r.wantPlugins(nil, "one@skills")
	r.toList(listOf())
	r.wantPlugins(nil)
}

// setupFileRig is a host whose setup file named a plugin with a ref, so the list does not own it.
func setupFileRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	body := baseBody()
	list := pinned("v1.0.0", "one@skills")
	body.Plugins = &list
	r.mustSetUp(body)
	r.wantPlugins([]string{"one@skills"})
	return r
}

func (r *rig) wantRef(want string) {
	r.t.Helper()
	if got := r.fake.Marketplaces["skills"]; got != want {
		r.t.Errorf("marketplace at %q, want %q", got, want)
	}
}

func TestTheListTakesOverAPluginOfASetupFile(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		list      []gen.HostSetupPlugin
		ref, repo string
		installed []string
		noted     []string
		moved     string
	}{
		"no ref":             {listOf("one@skills"), "", "acme/skills", []string{"one@skills"}, nil, "acme/skills at the default branch"},
		"another ref":        {pinned("v2.0.0", "one@skills"), "v2.0.0", "acme/skills", []string{"one@skills"}, nil, `acme/skills at "v2.0.0"`},
		"another repository": {from("fork", listOf("one@skills")), "", "fork/skills", []string{"one@skills"}, nil, "fork/skills at the default branch"},
		"with a new plugin":  {listOf("two@skills", "one@skills"), "", "acme/skills", []string{"one@skills", "two@skills"}, []string{"two@skills"}, "acme/skills at the default branch"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := setupFileRig(t)
			msg := step(r.toList(tc.list), "plugins").Message
			r.wantRef(tc.ref)
			r.wantRepo(tc.repo)
			r.wantPlugins(tc.installed, tc.noted...)
			if want := "one@skills 1.2.3 (installed or updated on 2026-01-02)"; !strings.Contains(msg, want) {
				t.Errorf("the message lacks %q: %s", want, msg)
			}
			// Only the plugin that was there is moved. A new one is installed.
			if want := ` Moved: one@skills from acme/skills at "v1.0.0" to ` + tc.moved + "."; !strings.Contains(msg, want) {
				t.Errorf("the message lacks %q: %s", want, msg)
			}
			// The plugin was there without the list, so it stays when it leaves the list.
			r.toList(listOf())
			r.wantPlugins([]string{"one@skills"})
		})
	}
}

func TestAPluginThatWouldNotComeBackKeepsItsMarketplace(t *testing.T) {
	t.Parallel()
	r := setupFileRig(t)
	steps := r.toList(append(pinned("v2.0.0", "two@skills"), pinned("v3.0.0", "one@skills")...))
	r.wantPlugins([]string{"one@skills"})
	r.wantRef("v1.0.0")
	msg := step(steps, "plugins").Message
	for _, want := range []string{"two@skills is not installed: another plugin uses its marketplace", `one@skills stays at "v1.0.0"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q: %s", want, msg)
		}
	}
}

func TestAListedPluginThatWouldNotComeBackKeepsItsMarketplace(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills"))
	steps := r.toList(append(pinned("v2.0.0", "two@skills"), pinned("v1.0.0", "one@skills")...))
	r.wantPlugins([]string{"one@skills"}, "one@skills")
	r.wantRef("v1.0.0")
	msg := step(steps, "plugins").Message
	if want := "two@skills is not installed: another plugin uses its marketplace"; !strings.Contains(msg, want) {
		t.Errorf("the message lacks %q: %s", want, msg)
	}
}

func TestATakeOverRepeatsAfterAFailure(t *testing.T) {
	t.Parallel()
	r := setupFileRig(t)
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = listOf("one@skills") })
	r.fake.FailPlugin = "no network"
	steps, ok := r.login()
	if ok {
		t.Fatal("the failed install passed")
	}
	if msg, want := failedStep(steps).Message, `move one@skills from acme/skills at "v1.0.0"`; !strings.Contains(msg, want) {
		t.Errorf("the message lacks %q: %s", want, msg)
	}
	r.fake.FailPlugin = ""
	r.mustLogin()
	r.wantRef("")
	r.wantPlugins([]string{"one@skills"}, "one@skills")
}

func TestAPluginOfASetupFileAtTheRefOfTheListIsNotMoved(t *testing.T) {
	t.Parallel()
	r := setupFileRig(t)
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = pinned("v1.0.0", "one@skills") })
	var steps []gen.HostStep
	for _, cmd := range r.changedBy(func() { steps = r.mustLogin() }) {
		if strings.Contains(cmd, "claude plugin") {
			t.Errorf("the plugin was touched: %s", cmd)
		}
	}
	if msg := step(steps, "plugins").Message; strings.Contains(msg, "Moved:") {
		t.Errorf("message: %s", msg)
	}
	r.wantPlugins([]string{"one@skills"})
}

func TestNativePluginSync(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		claude, codex, agy bool
	}{
		{"codex", false, true, false}, {"antigravity", false, false, true}, {"mixed", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			r.store = fullStore(t)
			r.store.Plugins = listOf("one@skills")
			body := baseBody()
			body.Agents = &gen.HostSetupAgents{Claude: &tc.claude, Codex: &tc.codex, Antigravity: &tc.agy}
			r.mustSetUp(body)
			if r.fake.CodexPlugin != tc.codex || r.fake.AgyPlugin != tc.agy || !slices.Equal(r.reg.loginPlugins, []string{"one@skills"}) {
				t.Fatalf("codex %v agy %v recorded %v", r.fake.CodexPlugin, r.fake.AgyPlugin, r.reg.loginPlugins)
			}
			if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
				t.Errorf("second sync changed %v", got)
			}
			r.fake.NativeDisabled = true
			r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = nil })
			r.mustLogin()
			if r.fake.CodexPlugin || r.fake.AgyPlugin || len(r.reg.loginPlugins) != 0 {
				t.Fatal("managed plugin remains")
			}
		})
	}
}

func TestNativeSetupOverrideAndAddedProgram(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}
	list := pinned(strings.Repeat("a", 40), "one@skills")
	body.Plugins = &list
	r.mustSetUp(body)
	if !r.fake.CodexPlugin || len(r.reg.loginPlugins) != 0 || !strings.Contains(r.fake.Content(configYAML), "one@skills") {
		t.Fatal("setup override was not required separately from the list")
	}
	body.Agents.Antigravity = new(true)
	r.mustSetUp(body)
	if !r.fake.AgyPlugin {
		t.Fatal("added program lacks plugin")
	}
	if got := r.changedBy(func() { r.mustSetUp(body) }); len(got) != 0 {
		t.Errorf("unchanged setup changed %v", got)
	}
}

func TestNativeSetupRefusesAnUnverifiedPin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Antigravity: new(true)}
	list := pinned(strings.Repeat("b", 40), "one@skills")
	body.Plugins = &list
	steps, ok := r.run(body)
	if ok || r.fake.AgyPlugin || !strings.Contains(failedStep(steps).Message, "cannot verify acme/skills") {
		t.Fatalf("pin mismatch: %+v", failedStep(steps))
	}
}

func TestCodexRepinsEveryCachedPlugin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.store.Plugins = listOf("one@skills", "two@skills")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}
	r.mustSetUp(body)
	r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = pinned("v2", "one@skills", "two@skills") })
	r.fake.FailPlugin = "cannot refresh with " + storedToken
	steps, ok := r.login()
	if ok || !strings.Contains(failedStep(steps).Message, "cannot refresh with") {
		t.Fatalf("interrupted update: %+v", failedStep(steps))
	}
	noSecret(t, steps, storedToken)
	want := strings.Repeat("c", 40)
	if r.fake.CodexRevision != want || r.fake.SecondRevision != strings.Repeat("a", 40) {
		t.Fatal("expected only the first plugin to be updated")
	}
	// HEAD already matches. Only the second plugin's files are stale.
	r.fake.FailPlugin = ""
	r.mustLogin()
	if r.fake.CodexRevision != want || r.fake.SecondRevision != want {
		t.Fatalf("cached revisions %q and %q", r.fake.CodexRevision, r.fake.SecondRevision)
	}
	if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
		t.Errorf("unchanged sync changed %v", got)
	}
}

func TestNativeSyncRestoresStoredSource(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.store.Plugins = listOf("one@skills")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true), Antigravity: new(true)}
	override := pinned("v2", "one@skills")
	body.Plugins = &override
	r.mustSetUp(body)
	if want := strings.Repeat("c", 40); r.fake.CodexRevision != want || r.fake.AgyRevision != want {
		t.Fatal("override missing")
	}
	r.mustLogin()
	if want := strings.Repeat("a", 40); r.fake.CodexRevision != want || r.fake.AgyRevision != want {
		t.Fatal("override remains")
	}
	if got := r.changedBy(func() { r.mustLogin() }); len(got) != 0 {
		t.Errorf("unchanged sync changed %v", got)
	}
}

func TestNativeDisabledPersonalPlugin(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"codex", "antigravity"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			r.store = fullStore(t)
			r.store.Plugins = listOf("one@skills")
			body := baseBody()
			body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(name == "codex"), Antigravity: new(name == "antigravity")}
			r.fake.NativeDisabled = true
			r.fake.CodexPlugin = name == "codex"
			r.fake.AgyPlugin = name == "antigravity"
			steps, ok := r.run(body)
			if ok || !strings.Contains(failedStep(steps).Message, "disabled") || len(r.reg.loginPlugins) != 0 || r.fake.CodexRevision != "" || r.fake.AgyRevision != "" {
				t.Fatalf("personal plugin: %+v, owned %v", failedStep(steps), r.reg.loginPlugins)
			}
		})
	}
}

func TestCodexMarketplaceChanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		wanted []string
	}{
		{"replace", []string{"two@skills"}}, {"new first", []string{"two@skills", "one@skills"}}, {"relist", []string{"one@skills"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "0.7.1")
			r.store = fullStore(t)
			r.store.Plugins = listOf("one@skills")
			body := baseBody()
			body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}
			r.mustSetUp(body)
			if tc.name == "relist" {
				r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = nil })
				r.mustLogin()
			}
			r.change(func(l *runnerlogin.Login, _ int64) { l.Plugins = pinned("v2", tc.wanted...) })
			r.mustLogin()
			want := strings.Repeat("c", 40)
			if r.fake.CodexPlugin != slices.Contains(tc.wanted, "one@skills") || r.fake.CodexPlugin && r.fake.CodexRevision != want || slices.Contains(tc.wanted, "two@skills") && r.fake.SecondRevision != want {
				t.Fatalf("cached revisions %q and %q", r.fake.CodexRevision, r.fake.SecondRevision)
			}
		})
	}
}

func TestCodexConflictingSources(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}
	list := append(listOf("one@skills"), pinned("v2", "two@skills")...)
	body.Plugins = &list
	steps, ok := r.run(body)
	if ok || !strings.Contains(failedStep(steps).Message, "one@skills and two@skills") || r.fake.CodexPlugin {
		t.Fatalf("conflict: %+v", failedStep(steps))
	}
}

func TestCodexProtectsAnotherPlugin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}
	list := listOf("one@skills")
	body.Plugins = &list
	r.mustSetUp(body)
	list = pinned("v2", "two@skills")
	steps, ok := r.run(body)
	if ok || !strings.Contains(failedStep(steps).Message, "one@skills uses it") || r.fake.SecondRevision != "" {
		t.Fatalf("foreign plugin: %+v", failedStep(steps))
	}
}

func TestAntigravityConflictingNames(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true), Antigravity: new(true)}
	list := append(listOf("one@a"), pinned("v2", "one@b")...)
	body.Plugins = &list
	steps, ok := r.run(body)
	if ok || !strings.Contains(failedStep(steps).Message, "antigravity plugins one@a and one@b") || r.fake.AgyPlugin || r.fake.CodexPlugin {
		t.Fatalf("conflict: %+v", failedStep(steps))
	}
}

func TestUpdateRestoresNativePluginsWithoutLogin(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0.7.1")
	r.store = fullStore(t)
	r.store.Plugins = listOf("one@skills")
	body := baseBody()
	body.Agents = &gen.HostSetupAgents{Claude: new(false), Codex: new(true), Antigravity: new(true)}
	r.mustSetUp(body)
	r.fake.CodexPlugin, r.fake.AgyPlugin = false, false
	update := func() ([]gen.HostStep, bool) {
		return r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
			return r.setup.UpdateSteps(target, id, nil, &hostwire.PluginPlan{Entries: r.store.Plugins, Installed: r.reg.loginPlugins})
		})
	}
	version := r.reg.loginVersion
	r.fake.FailPlugin = "cannot install with " + storedToken
	failed, success := update()
	if success || !strings.Contains(failedStep(failed).Message, "Send login") || !strings.Contains(failedStep(failed).Message, ops.RunnerStaysDisabled) {
		t.Fatalf("install: %+v", failedStep(failed))
	}
	noSecret(t, failed, storedToken)
	r.fake.FailPlugin = ""
	for range 2 {
		steps, ok := update()
		if !ok || !r.fake.CodexPlugin || !r.fake.AgyPlugin || r.reg.loginVersion != version {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
		var keys []string
		for _, s := range steps {
			keys = append(keys, s.Key)
		}
		if slices.Contains(keys, "logins") || slices.Index(keys, "plugins") != slices.Index(keys, "agents")+1 || slices.Index(keys, "runner-binary") != slices.Index(keys, "plugins")+1 {
			t.Fatal(keys)
		}
	}
	r.fake.NativeDisabled = true
	steps, ok := update()
	if ok || !strings.Contains(failedStep(steps).Message, "Send login") {
		t.Fatalf("disabled: %+v", failedStep(steps))
	}
}

func TestManagedCheckKeepsWarningsWhenUpdateFails(t *testing.T) {
	t.Parallel()
	r := listRig(t, pinned("v1.0.0", "one@skills"))
	r.fake.Installed = strings.Replace(r.fake.Installed, `"plugins":{`, `"plugins":{"hand@skills":[{"scope":"user"}],`, 1)
	plan := &hostwire.PluginPlan{Entries: pinned("v2.0.0", "one@skills", "two@skills"), Installed: r.reg.loginPlugins}
	r.fake.PluginCheck = func([]byte) hoststest.Answer {
		return hoststest.Answer{Out: `{"Warnings":["codex account work kept plugins"],"Problems":["claude requires two@skills"]}`}
	}
	steps, ok := r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
		return r.setup.UpdateSteps(target, id, nil, plan)
	})
	failed := failedStep(steps)
	if ok || failed.Key != "runner-check" || step(steps, "enable").State == gen.HostStepStateSucceeded {
		t.Fatalf("failure: %+v", failed)
	}
	for _, part := range []string{"warning: codex account work", "claude requires two@skills", "Send login", ops.RunnerStaysDisabled} {
		if !strings.Contains(failed.Message, part) {
			t.Errorf("missing %s from %s", part, failed.Message)
		}
	}
	r.fake.PluginCheck = func([]byte) hoststest.Answer {
		return hoststest.Answer{Out: `{"Warnings":["codex account work kept plugins"]}`}
	}
	steps, ok = r.runOp(t.Context(), func(ops.Target, uuid.UUID) ([]ops.Step, error) { return []ops.Step{r.setup.PluginCheckStep(plan)}, nil })
	if !ok || !strings.Contains(steps[0].Message, "warning: codex account work") {
		t.Fatal(steps)
	}
}

func TestUpdateClearsOnlyTrackedPlugins(t *testing.T) {
	t.Parallel()
	r := listRig(t, listOf("one@skills"))
	r.fake.Installed = strings.Replace(r.fake.Installed, `"plugins":{`, `"plugins":{"hand@skills":[{"scope":"user"}],`, 1)
	version, has := *r.reg.loginVersion, *r.reg.hasLogin
	for range 2 {
		steps, ok := r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
			return r.setup.UpdateSteps(target, id, nil, &hostwire.PluginPlan{Installed: r.reg.loginPlugins})
		})
		if !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
		r.wantPlugins([]string{"hand@skills"})
		if *r.reg.loginVersion != version || *r.reg.hasLogin != has {
			t.Fatal("plugin sync changed login state")
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// storeSync is what an operation takes from the stored login.
type storeSync struct {
	// Keep ownership conservative when any program already had the plugin.
	personal    []string
	pluginsOnly bool
	// on is set when the operation brings the host to the store.
	on    bool
	login ops.HostLogin
	// gitOnly limits the step logins to the git login: no environment file, no file of Claude Code.
	gitOnly bool
	// remove lists the files of the fields that were cleared since the host was last brought up.
	remove []string
	// fromList is set when the plugins of the store are installed, not the ones of a form.
	fromList bool
	// installed are the plugins of the host that came from the list of the store.
	installed []string
	removed   bool
	// moved says which installed plugins the operation took to another repository or ref.
	moved []string
}

// useStore fills the fields of the form that it does not send from the store, and names the files
// of the fields that were cleared.
func (st *state) useStore(login ops.HostLogin) {
	st.sync = storeSync{on: true, login: login, gitOnly: st.sync.gitOnly, installed: slices.Clone(login.Installed), fromList: st.body.Plugins == nil}
	l := login.Login
	for _, f := range []struct {
		form   **string
		stored string
		clear  bool
		files  []string
	}{
		{&st.body.GitName, l.GitName.Value, clearedOn(login, l.GitName.ClearedSince), []string{gitUserName}},
		{&st.body.GitEmail, l.GitEmail.Value, clearedOn(login, l.GitEmail.ClearedSince), []string{gitUserEmail}},
		// All three go together: commit.gpgsign without a key breaks every commit.
		{&st.body.SigningKey, l.SigningKey.Value, clearedOn(login, l.SigningKey.ClearedSince), []string{gitSigning, signingKeyPath, allowedSigners}},
		{&st.body.GhToken, l.GhToken.Value, clearedOn(login, l.GhToken.ClearedSince), []string{ghHosts, gitCredential}},
	} {
		switch {
		case str(*f.form) != "":
		case f.stored != "":
			v := f.stored
			*f.form = &v
		case f.clear:
			st.sync.remove = append(st.sync.remove, f.files...)
		}
	}
	st.h.secrets = secretsOf(st.body)
}

// clearedOn reports whether a field was cleared after what the host has. A host windkraft wrote
// no login to has nothing of the store to lose.
func clearedOn(login ops.HostLogin, clearedSince func(int64) bool) bool {
	return login.Version != nil && clearedSince(*login.Version)
}

// toRemove lists the files of cleared fields that are still on the host.
func (st *state) toRemove(ctx context.Context) ([]string, error) {
	if len(st.sync.remove) == 0 {
		return nil, nil
	}
	states, err := st.h.fileStates(ctx, st.sync.remove...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range st.sync.remove {
		if _, in := states[p]; in {
			out = append(out, p)
		}
	}
	return out, nil
}

// removeCleared removes the files of cleared fields, as the runner user: they are in its home.
func (st *state) removeCleared(ctx context.Context) error {
	paths, err := st.toRemove(ctx)
	if err != nil || len(paths) == 0 {
		return err
	}
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = ops.Quote(p)
	}
	if _, err := st.h.run(ctx, "remove the cleared login", asUser("rm -f -- "+strings.Join(quoted, " "))); err != nil {
		return err
	}
	st.sync.removed = true
	return nil
}

// --- plugins of the list ---

// listPlugins are the plugins of the store this operation brings to the host.
func (st *state) listPlugins() []gen.HostSetupPlugin {
	if !st.sync.on || !st.sync.fromList || (!claudeChosen(st.body.Agents) && len(st.chosenAgents()) == 0) {
		return nil
	}
	return st.sync.login.Login.Plugins
}

// listWork is what the list still needs on the host.
type listWork struct {
	// repin are plugins whose marketplace has another repository or ref and can be removed.
	install, repin []gen.HostSetupPlugin
	// uninstall are plugins the list brought, no longer has and the host still has.
	uninstall []string
	// before are plugins of the list that were on the host without it. The list moves them, but
	// does not own them: they stay when they leave the list.
	before []string
	// moved says for each installed plugin in repin where it comes from and where it goes.
	moved []string
	// kept says which plugins cannot be brought to what the list names, and why.
	kept []string
	// versions names the versions of the listed plugins on the host.
	versions string
}

func userInstalled(f installedFile, id string) bool {
	for _, raw := range f.Plugins[id] {
		var in install
		if json.Unmarshal(raw, &in) == nil && in.Scope == "user" {
			return true
		}
	}
	return false
}

// listPending compares the list with the host. The list decides about the source of every plugin it
// names, however the plugin got there. A plugin it does not name and did not bring is never changed.
func (st *state) listPending(ctx context.Context) (listWork, error) {
	var out listWork
	wanted := st.listPlugins()
	if len(wanted) == 0 && len(st.sync.installed) == 0 {
		return out, nil
	}
	f, err := st.readInstalled(ctx)
	if err != nil {
		return out, err
	}
	markets, err := st.readMarketplaces(ctx)
	if err != nil {
		return out, err
	}
	out.versions = f.versions(wanted)
	names := map[string]bool{}
	// A marketplace has one repository and ref: the first plugin of the list that names it decides.
	first := map[string]marketSource{}
	// back are the plugins that apply installs again after it removed their marketplace.
	back := map[string]bool{}
	for _, p := range wanted {
		names[p.Plugin] = true
		market, want := marketplaceName(p.Plugin), sourceOf(p)
		if _, seen := first[market]; !seen {
			first[market] = want
		}
		back[p.Plugin] = first[market].is(want)
	}
	for _, p := range wanted {
		market, want := marketplaceName(p.Plugin), sourceOf(p)
		m, known := markets[market]
		have := m.Source
		installed := userInstalled(f, p.Plugin)
		if installed && !slices.Contains(st.sync.installed, p.Plugin) {
			out.before = append(out.before, p.Plugin)
		}
		moves := known && !have.is(want)
		var reason string
		switch {
		case !first[market].is(want):
			reason = "the list names its marketplace from another repository or ref first"
		case moves && st.foreignUser(f, market, back):
			reason = "another plugin uses its marketplace"
		case moves:
			out.repin = append(out.repin, p)
			if installed {
				out.moved = append(out.moved, fmt.Sprintf("%s from %s to %s", p.Plugin, have, want))
			}
		case !installed:
			out.install = append(out.install, p)
		}
		switch {
		case reason == "":
		case !installed:
			out.kept = append(out.kept, fmt.Sprintf("%s is not installed: %s", p.Plugin, reason))
		case moves:
			out.kept = append(out.kept, fmt.Sprintf("%s stays %s: %s", p.Plugin, have.where(want), reason))
		}
	}
	// What the host no longer has needs no uninstall: sent forgets it.
	for _, id := range st.sync.installed {
		if !names[id] && userInstalled(f, id) {
			out.uninstall = append(out.uninstall, id)
		}
	}
	return out, nil
}

// foreignUser reports whether the marketplace has a plugin that would be lost by a removal of the
// marketplace: it would not come back, and the list still names it or did not bring it. A plugin
// that left the list is uninstalled anyway.
func (st *state) foreignUser(f installedFile, market string, back map[string]bool) bool {
	for id, installs := range f.Plugins {
		if len(installs) == 0 || !strings.Contains(id, "@") || marketplaceName(id) != market {
			continue
		}
		if comesBack, listed := back[id]; !comesBack && (listed || !slices.Contains(st.sync.installed, id)) {
			return true
		}
	}
	return false
}

// skipsPlugins reports whether the host has no Claude Code, so the list is not for it. An
// operation without a form reads that from the host.
func (st *state) skipsPlugins(ctx context.Context) (bool, error) {
	if st.body.Agents.Claude == nil && st.sync.gitOnly {
		claude, err := st.hasClaude(ctx)
		if err != nil {
			return false, err
		}
		st.body.Agents.Claude = &claude
	}
	return !claudeChosen(st.body.Agents), nil
}

func (st *state) listCheck(ctx context.Context) (bool, string, error) {
	if len(st.sync.login.Login.Plugins) == 0 && len(st.sync.installed) == 0 {
		return true, "No plugins were named and none are stored, so none are installed.", nil
	}
	skip, err := st.skipsPlugins(ctx)
	if err != nil {
		return false, "", err
	}
	if skip {
		return true, "Claude Code is not on this host, so no plugins are installed.", nil
	}
	work, err := st.listPending(ctx)
	if err != nil {
		return false, "", err
	}
	var problems []string
	for _, p := range work.install {
		problems = append(problems, p.Plugin+" is not installed")
	}
	for _, p := range work.repin {
		problems = append(problems, p.Plugin+" is not from "+p.Marketplace+" at "+refName(str(p.Ref)))
	}
	for _, id := range work.uninstall {
		problems = append(problems, id+" is no longer on the list")
	}
	var moved string
	if len(st.sync.moved) > 0 {
		moved = " Moved: " + strings.Join(st.sync.moved, "; ") + "."
	}
	if len(problems) > 0 {
		return false, strings.Join(problems, "; ") + "." + moved, nil
	}
	if len(work.kept) > 0 {
		return true, "The plugins of the list are on the host, except: " + strings.Join(work.kept, "; ") + "." + moved + work.versions, nil
	}
	return true, "The plugins of the list are on the host (already done)." + moved + work.versions, nil
}

// claude runs a plugin command as the runner user. An answer that holds done, when done is set,
// says the thing is there already and is a success.
func (st *state) claude(ctx context.Context, what, cmd, done string) error {
	res, err := st.h.user(ctx, "claude plugin "+cmd)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 && (done == "" || !strings.Contains(strings.ToLower(st.h.output(res)), done)) {
		return fmt.Errorf("%s failed (exit %d)", what, res.ExitCode)
	}
	return nil
}

func (st *state) listApply(ctx context.Context) error {
	work, err := st.listPending(ctx)
	if err != nil {
		return err
	}
	add := slices.Concat(work.repin, work.install)
	// Noted before the install: an install that stops halfway is still one of the list.
	for _, p := range add {
		if !slices.Contains(st.sync.installed, p.Plugin) && !slices.Contains(work.before, p.Plugin) && !slices.Contains(st.sync.personal, p.Plugin) {
			st.sync.installed = append(st.sync.installed, p.Plugin)
		}
	}
	reg := st.s.opt.Registrar
	if err := reg.SetLoginPlugins(ctx, st.hostID, st.sync.installed); err != nil {
		return err
	}
	for _, id := range work.uninstall {
		if err := st.claude(ctx, "uninstall "+id, "uninstall "+ops.Quote(id)+" --scope user", ""); err != nil {
			return err
		}
		st.sync.installed = slices.DeleteFunc(st.sync.installed, func(v string) bool { return v == id })
		if err := reg.SetLoginPlugins(ctx, st.hostID, st.sync.installed); err != nil {
			return err
		}
	}
	// A new source: take the marketplace away, which uninstalls its plugins, then add them again.
	removed := map[string]bool{}
	for _, p := range work.repin {
		market := marketplaceName(p.Plugin)
		if removed[market] {
			continue
		}
		removed[market] = true
		// A failure here is not final: the add below says what is wrong.
		_, _ = st.h.user(ctx, "claude plugin marketplace remove "+ops.Quote(market))
	}
	if err := st.addPlugins(ctx, add); err != nil {
		if len(work.moved) > 0 {
			// Their marketplace may be gone already, so the failure names them.
			return fmt.Errorf("move %s: %w", strings.Join(work.moved, "; "), err)
		}
		return err
	}
	st.sync.moved = work.moved
	return nil
}

// addPlugins adds the marketplace of each plugin and installs it.
func (st *state) addPlugins(ctx context.Context, plugins []gen.HostSetupPlugin) error {
	for _, p := range plugins {
		source := p.Marketplace
		if ref := str(p.Ref); ref != "" {
			source += "#" + ref
		}
		if err := st.claude(ctx, "add the marketplace "+p.Marketplace+" for "+p.Plugin, "marketplace add "+ops.Quote(source)+" --scope user", "already"); err != nil {
			return err
		}
		if err := st.refuseUnpinnable(ctx, p); err != nil {
			return err
		}
		if err := st.claude(ctx, "install "+p.Plugin, "install "+ops.Quote(p.Plugin)+" --scope user", "already"); err != nil {
			return err
		}
	}
	return nil
}

// --- bookkeeping ---

// sent notes that the host has what the operation read of the store.
func (st *state) sent(ctx context.Context) error {
	reg := st.s.opt.Registrar
	// A plugin the form names is required by the runner from now on: the list no longer owns it.
	if !st.sync.fromList && len(st.sync.installed) > 0 {
		left := slices.DeleteFunc(slices.Clone(st.sync.installed), func(id string) bool { return slices.Contains(st.pluginIDs(), id) })
		if err := reg.SetLoginPlugins(ctx, st.hostID, left); err != nil {
			return err
		}
	}
	if st.sync.fromList && (claudeChosen(st.body.Agents) || len(st.chosenAgents()) > 0) {
		// What the list no longer names and the host no longer has is forgotten.
		names := map[string]bool{}
		for _, p := range st.listPlugins() {
			names[p.Plugin] = true
		}
		left := slices.DeleteFunc(slices.Clone(st.sync.installed), func(id string) bool { return !names[id] })
		if len(left) != len(st.sync.installed) {
			if err := reg.SetLoginPlugins(ctx, st.hostID, left); err != nil {
				return err
			}
		}
	}
	if st.sync.pluginsOnly {
		return nil
	}
	if err := reg.LoginSent(ctx, st.hostID, st.sync.login.Login.Version); err != nil {
		return err
	}
	if !st.sync.gitOnly {
		// A setup sets has_login when it has passed as a whole.
		return nil
	}
	l := st.sync.login.Login
	switch {
	case l.GitName.Value != "" && l.GitEmail.Value != "" && l.GhToken.Value != "" && l.SigningKey.Value != "":
		return reg.SetHasLogin(ctx, st.hostID, true)
	case st.sync.removed:
		return reg.SetHasLogin(ctx, st.hostID, false)
	}
	return nil
}

// noteSent runs sent once the step holds.
func (st *state) noteSent(s ops.Step) ops.Step {
	check := s.Check
	s.Check = func(ctx context.Context, sess *ops.Session) (bool, string, error) {
		ok, msg, err := check(ctx, sess)
		if ok && err == nil && st.sync.on {
			if err := st.sent(ctx); err != nil {
				return false, "", err
			}
		}
		return ok, msg, err
	}
	return s
}

// --- the operation logins ---

// loginSteps are the steps that bring the login and the plugins of the store to a host.
func (st *state) loginSteps() []ops.Step {
	return []ops.Step{
		st.step("logins", st.loginsCheck, st.loginsApply),
		st.noteSent(st.step("plugins", st.pluginsCheck, st.pluginsApply)),
	}
}

// LoginSteps returns the steps that write the stored login to a host: root, a guard, then
// the git login and the plugins of the list. They restart nothing and leave config.yaml as it is.
func (s *Setup) LoginSteps(_ ops.Target, hostID uuid.UUID, login ops.HostLogin) ([]ops.Step, error) {
	st := &state{body: gen.HostSetup{Agents: &gen.HostSetupAgents{}}, s: s, hostID: hostID}
	st.sync.gitOnly = true
	st.useStore(login)
	// The system check is for a setup: a login needs only root.
	steps := ops.CheckSteps()[:1]
	// The token of the runner is not checked: a host whose runner was deleted in the app still
	// holds a copy of the login.
	steps = append(steps, st.step("guard", st.loginGuard, nil))
	return append(steps, st.loginSteps()...), nil
}

func (st *state) loginGuard(ctx context.Context) (bool, string, error) {
	refuse := func(format string, a ...any) (bool, string, error) {
		return false, "This host does not look like one that this Windkraft set up, so nothing was changed: " + fmt.Sprintf(format, a...), nil
	}
	exists, fact, _, err := st.userFact(ctx)
	switch {
	case err != nil:
		return false, "", err
	case fact != "":
		return refuse("%s", fact)
	case !exists:
		return refuse("the user %s does not exist.", runnerUser)
	}
	states, err := st.h.fileStates(ctx, configPath)
	if err != nil {
		return false, "", err
	}
	if state, in := states[configPath]; in {
		if strings.HasPrefix(state, "link ") {
			return refuse("%s is a link.", configPath)
		}
		res, err := st.h.sudo(ctx, "cat "+ops.Quote(configPath), nil)
		if err != nil {
			return false, "", err
		}
		if res.ExitCode != 0 || serverLine(res.Stdout) != st.s.opt.ServerURL {
			return refuse("%s points to another server.", configPath)
		}
	}
	return true, "The host has the user of the runner and no configuration for another server.", nil
}

// --- the check ---

// loginProbe names what the runner user lacks of a login. It reads no secret.
const loginProbe = `for k in user.name user.email user.signingkey; do git config --global --includes --get "$k" >/dev/null 2>&1 || echo "$k"; done; test -s ` + ghHosts + ` || echo "GitHub token"`

// LoginCheckStep returns the step of a check that looks whether the runner user has a git name, an
// email, a signing key and a GitHub login. It never fails: a host without them can still be set up.
func (s *Setup) LoginCheckStep(hostID uuid.UUID) ops.Step {
	st := &state{body: gen.HostSetup{Agents: &gen.HostSetupAgents{}}, s: s, hostID: hostID}
	return st.step("login", func(ctx context.Context) (bool, string, error) {
		res, err := st.h.user(ctx, loginProbe)
		if err != nil {
			return false, "", err
		}
		has := res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == ""
		if err := s.opt.Registrar.SetHasLogin(ctx, st.hostID, has); err != nil {
			return false, "", err
		}
		switch {
		case has:
			return true, "The user of the runner has a git name, an email, a signing key and a GitHub login.", nil
		case res.ExitCode != 0:
			return true, "The host has no login for a runner: there is no user windkraft yet.", nil
		}
		return true, "The host has no complete login for a runner. Missing: " + strings.Join(strings.Split(strings.TrimSpace(res.Stdout), "\n"), ", ") + ".", nil
	}, nil)
}

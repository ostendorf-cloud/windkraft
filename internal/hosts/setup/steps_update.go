// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// drainConfig is how long an update waits for the runs of the runner to end. The wait leaves
// the rest of the time of the operation to the steps after it.
type drainConfig struct {
	// poll is the time between two looks at the live runs.
	poll time.Duration
	// max is the longest wait.
	max time.Duration
	// reserve is what the steps after the wait need of the time limit of the operation.
	reserve time.Duration
}

var defaultDrain = drainConfig{poll: 15 * time.Second, max: 20 * time.Minute, reserve: 28 * time.Minute}

// budget is how long the wait may last: the longest wait, but never so long that less than
// reserve is left of the time limit of ctx.
func (d drainConfig) budget(ctx context.Context) time.Duration {
	b := d.max
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - d.reserve; left < b {
			b = left
		}
	}
	return max(b, 0)
}

// msgRunStillActive is what a person does when an update could not wait long enough.
const msgRunStillActive = "A run is still active on the runner. Pause the runner on the Runners page, wait until its runs have ended, run Update, then resume it."

// msgRunStillActiveAdd is the same for a setup that adds one program: Update skips a program that
// was never installed.
const msgRunStillActiveAdd = "A run is still active on the runner. Pause the runner on the Runners page, wait until its runs have ended, start the installation again, then resume it."

// UpdateSteps returns the steps that bring a host that was set up from here to the versions of this
// server: the system check, the guard, the box of the agents, the wait for the runs, then the
// packages, uv, mise, gh, the agents, the plugins, the runner binary, the git access to GitHub and the unit of the runner,
// the restart, the check of the runner, the enable, the removal of the old build cache, the wait
// for the connection of the runner and the smoke run of the agent programs. It changes neither the configuration nor the other units,
// and no drop-in. Of the logins it rewrites only the git credential file, when the setup had
// written one.
// The plugin snapshot is independent of delivery of an outdated Git login.
func (s *Setup) UpdateSteps(t ops.Target, hostID uuid.UUID, login *ops.HostLogin, plan *hostwire.PluginPlan) ([]ops.Step, error) {
	st := &state{body: gen.HostSetup{Agents: &gen.HostSetupAgents{}}, s: s, hostID: hostID, target: t, version: strings.TrimPrefix(s.opt.Version, "v")}
	if login != nil || plan != nil {
		var store ops.HostLogin
		if login != nil {
			store = *login
		}
		if plan != nil {
			store.Login.Plugins, store.Installed = plan.Entries, plan.Installed
			st.plan = plan
		}
		st.sync.gitOnly = true
		st.useStore(store)
		st.sync.pluginsOnly = login == nil
	}
	steps := ops.CheckSteps()
	steps = append(steps,
		st.guardStep(true),
		st.step("installed", st.installedCheck, nil),
		// Before the drain: on a host that can build no box, the old runner keeps working.
		st.step("box", st.boxCheck, st.boxApply),
		st.step("drain", st.drainCheck, st.drainApply),
	)
	// From here on the runner is disabled: a step that fails says so.
	after := []ops.Step{
		st.step("packages", st.packagesCheck, st.packagesApply),
		st.programStep(st.uv()),
		st.programStep(st.mise()),
		st.programStep(st.gh()),
		st.step("agents", st.agentsCheck, st.agentsApply),
		st.step("runner-binary", st.binaryCheck, st.binaryApply),
		st.step("git-access", st.gitAccessCheck, st.gitAccessApply),
		st.step("runner-unit", st.runnerUnitCheck, st.runnerUnitApply),
		st.step("restart", st.restartCheck, st.restartApply),
		st.runnerCheckStep(),
		st.step("enable", st.enableCheck, st.enableApply),
	}
	if st.sync.on {
		syncSteps := st.loginSteps()
		if st.sync.pluginsOnly {
			syncSteps = syncSteps[1:]
		}
		syncSteps[len(syncSteps)-1] = pluginRecovery(syncSteps[len(syncSteps)-1])
		after = slices.Insert(after, 5, syncSteps...)
	}
	for _, a := range after {
		steps = append(steps, runnerStaysDisabled(a))
	}
	// After enable and without the note: the runner is resumed, so it takes work while a large
	// cache is removed. The smoke run comes last, so that no work waits for it.
	return append(steps, st.oldCachesStep(), st.connectedStep(true), st.smokeRunStep()), nil
}

// runnerStaysDisabled adds the note to every way a step can fail.
func runnerStaysDisabled(s ops.Step) ops.Step {
	note := " " + ops.RunnerStaysDisabled
	check, apply := s.Check, s.Apply
	s.Check = func(ctx context.Context, sess *ops.Session) (bool, string, error) {
		ok, msg, err := check(ctx, sess)
		switch {
		case err != nil:
			// A check that fails stays a failure, so the apply does not run on a state nobody read.
			return false, "", fmt.Errorf("%w.%s", err, note)
		case !ok:
			return false, msg + note, nil
		}
		return ok, msg, nil
	}
	if apply != nil {
		s.Apply = func(ctx context.Context, sess *ops.Session) error {
			if err := apply(ctx, sess); err != nil {
				return errors.New(err.Error() + note)
			}
			return nil
		}
	}
	return s
}

// --- installed ---

// installedCheck reads what the setup installed, so the update needs no form: the agents, from the
// links in /usr/local/bin that point into the folder of the runner, and the release of the runner.
func (st *state) installedCheck(ctx context.Context) (bool, string, error) {
	v, err := st.releaseVersion()
	if err != nil {
		// Better to stop here than after the runner was disabled.
		return false, err.Error(), nil
	}
	links, err := st.linksIntoOpt(ctx)
	if err != nil {
		return false, "", err
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(st.s.v.Agents)) {
		a := st.s.v.Agents[name]
		if !slicesContains(links, binDir+"/"+a.Binary) {
			continue
		}
		names = append(names, name)
		switch name {
		case "codex":
			st.body.Agents.Codex = new(true)
		case "antigravity":
			st.body.Agents.Antigravity = new(true)
		}
	}
	// Claude Code comes as a package: an update must not install it on a host without it.
	claude, err := st.hasClaude(ctx)
	if err != nil {
		return false, "", err
	}
	st.body.Agents.Claude = &claude
	if claude {
		names = append([]string{"claude"}, names...)
	}
	res, err := st.h.sudo(ctx, "readlink "+ops.Quote(currentLink), nil)
	if err != nil {
		return false, "", err
	}
	installed := strings.TrimPrefix(strings.TrimSpace(res.Stdout), optDir+"/")
	agents := "No agent program is installed."
	if len(names) > 0 {
		agents = "Agent programs: " + strings.Join(names, ", ") + "."
	}
	return true, fmt.Sprintf("The runner %s is installed and this server has %s. %s", installed, v, agents), nil
}

// hasClaude reports whether the package of Claude Code is installed.
func (st *state) hasClaude(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "dpkg-query -W -f='${db:Status-Abbrev}' "+claudePackage+" 2>/dev/null; true", nil)
	if err != nil {
		return false, err
	}
	return installedState(res.Stdout), nil
}

// --- drain ---

func (st *state) drainCheck(context.Context) (bool, string, error) {
	if st.drained {
		return true, "The runner is paused and no run is active.", nil
	}
	return false, "The runner is not paused yet or a run is active.", nil
}

// drainApply disables the runner and waits until its runs have ended. It enables the runner again
// when it disabled it and has to give up.
func (st *state) drainApply(ctx context.Context) error {
	operation, stillActive := "update", msgRunStillActive
	if st.body.AddAgent != nil {
		operation, stillActive = "installation", msgRunStillActiveAdd
	}
	reg := st.s.opt.Registrar
	was, err := reg.SetEnabled(ctx, st.hostID, false)
	if err != nil {
		return fmt.Errorf("pause the runner: %w", err)
	}
	// Only a runner that this step disabled is enabled again by it.
	st.disabledByDrain = was
	deadline := time.Now().Add(st.s.drain.budget(ctx))
	for {
		live, err := reg.LiveRuns(ctx, st.hostID)
		if err != nil {
			return st.giveUp(ctx, fmt.Errorf("read the runs of the runner: %w", err))
		}
		if live == 0 {
			st.drained = true
			return nil
		}
		if !time.Now().Before(deadline) {
			return st.giveUp(ctx, errors.New(stillActive))
		}
		select {
		case <-ctx.Done():
			return st.giveUp(ctx, fmt.Errorf("the %s stopped while it waited for the runs to end: %w", operation, ctx.Err()))
		case <-time.After(st.s.drain.poll):
		}
	}
}

// giveUp enables the runner again, when the drain disabled it, and returns the error. The write
// survives the end of ctx. When it fails, the error says the runner stays disabled.
func (st *state) giveUp(parent context.Context, cause error) error {
	if !st.disabledByDrain {
		return cause
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	if _, err := st.s.opt.Registrar.SetEnabled(ctx, st.hostID, true); err != nil {
		return fmt.Errorf("%w. The runner could not be resumed (%w). %s", cause, err, ops.RunnerStaysDisabled)
	}
	st.disabledByDrain = false
	return cause
}

// --- git access ---

// pendingGitAccess lists what the credential file needs. A host without the file has no GitHub
// login of the setup, so there is nothing to do.
func (st *state) pendingGitAccess(ctx context.Context) ([]loginAction, error) {
	f := credentialFile()
	f.refreshOnly = true
	return st.pendingOf(ctx, []loginFile{f})
}

func (st *state) gitAccessCheck(ctx context.Context) (bool, string, error) {
	pending, err := st.pendingGitAccess(ctx)
	if err != nil {
		return false, "", err
	}
	if len(pending) > 0 {
		return false, "To write: " + gitCredential + ".", nil
	}
	states, err := st.h.fileStates(ctx, gitCredential)
	if err != nil {
		return false, "", err
	}
	if _, ok := states[gitCredential]; !ok {
		return true, "The setup wrote no GitHub login, so there is nothing to update.", nil
	}
	return true, "The Git access to GitHub is up to date (already done).", nil
}

func (st *state) gitAccessApply(ctx context.Context) error {
	pending, err := st.pendingGitAccess(ctx)
	if err != nil {
		return err
	}
	return st.writeLogins(ctx, pending)
}

// --- unit of the runner ---

// runnerUnit is the unit of the runner as this release writes it.
func (st *state) runnerUnit() unitFile { return st.units()[0] }

// runnerUnitStale tells what of the unit of the runner is not up to date: the file, or what systemd
// has read of it, after an update that stopped between the write and the reload.
func (st *state) runnerUnitStale(ctx context.Context) (file, loaded bool, err error) {
	u := st.runnerUnit()
	sums, err := st.h.fileSums(ctx, u.path)
	if err != nil {
		return false, false, err
	}
	res, err := st.h.sudo(ctx, "systemctl show --property NeedDaemonReload --value windkraft-runner.service", nil)
	if err != nil {
		return false, false, err
	}
	return sums[u.path] != sum(u.content), strings.TrimSpace(res.Stdout) == "yes", nil
}

func (st *state) runnerUnitCheck(ctx context.Context) (bool, string, error) {
	file, loaded, err := st.runnerUnitStale(ctx)
	switch {
	case err != nil:
		return false, "", err
	case file:
		return false, st.runnerUnit().path + " is missing or differs.", nil
	case loaded:
		return false, "systemd has not read the unit of the runner yet.", nil
	}
	return true, "The unit of the runner is up to date (already done).", nil
}

func (st *state) runnerUnitApply(ctx context.Context) error {
	file, _, err := st.runnerUnitStale(ctx)
	if err != nil {
		return err
	}
	if file {
		u := st.runnerUnit()
		if err := st.h.writeFile(ctx, u.path, "0644", "root", "root", u.content); err != nil {
			return err
		}
	}
	// The restart step follows: not every line of a unit takes effect with a reload.
	st.unitChanged = true
	_, err = st.h.run(ctx, "reload systemd", "systemctl daemon-reload")
	return err
}

// --- packages, restart, enable ---

// restartCheck compares the binary of the running service with the release of this server.
func (st *state) restartCheck(ctx context.Context) (bool, string, error) {
	if st.unitChanged {
		return false, "The service does not run with the new unit yet.", nil
	}
	v, err := st.releaseVersion()
	if err != nil {
		return false, err.Error(), nil
	}
	p, err := st.mainProcess(ctx)
	if err != nil {
		return false, "", err
	}
	if p.exe == runnerProgram(v) {
		return true, "The service runs the runner " + v + " (already done).", nil
	}
	return false, "The service does not run the runner " + v + " yet.", nil
}

func (st *state) restartApply(ctx context.Context) error {
	v, err := st.releaseVersion()
	if err != nil {
		return err
	}
	if _, err := st.h.run(ctx, "restart the runner", "systemctl restart windkraft-runner.service"); err != nil {
		return err
	}
	st.unitChanged = false
	return st.awaitRunner(ctx, v)
}

// restartConfig is how long an update waits until the restarted service runs the new runner.
type restartConfig struct {
	// poll is the time between two looks at the service.
	poll time.Duration
	// settle is how long the same process has to run the new runner, so that a service that keeps
	// failing does not pass.
	settle time.Duration
	// limit is the longest wait.
	limit time.Duration
}

var defaultRestart = restartConfig{poll: time.Second, settle: 5 * time.Second, limit: 30 * time.Second}

// runnerProgram is the path of the runner of a release.
func runnerProgram(version string) string { return optDir + "/" + version + "/windkraft-runner" }

// mainProcess is the main process of the service of the runner.
type mainProcess struct {
	// pid is "0" when there is none, exe is empty when it cannot be read.
	pid, exe string
	// state is what systemd says about the unit.
	state string
}

func (st *state) mainProcess(ctx context.Context) (mainProcess, error) {
	res, err := st.h.run(ctx, "read the state of the runner", "systemctl show --property MainPID,ActiveState,SubState,Result,ExecMainStatus,NRestarts windkraft-runner.service")
	if err != nil {
		return mainProcess{}, err
	}
	var p mainProcess
	var unit []string
	for line := range strings.Lines(res.Stdout) {
		line = strings.TrimSpace(line)
		if pid, ok := strings.CutPrefix(line, "MainPID="); ok {
			p.pid = pid
		} else if line != "" {
			unit = append(unit, line)
		}
	}
	p.state = strings.Join(unit, ", ")
	if p.pid == "" || p.pid == "0" {
		return p, nil
	}
	// The process can end between the two commands: then readlink fails and exe stays empty.
	res, err = st.h.sudo(ctx, "readlink "+ops.Quote("/proc/"+p.pid+"/exe"), nil)
	if err != nil {
		return mainProcess{}, err
	}
	if res.ExitCode == 0 {
		p.exe = strings.TrimSpace(res.Stdout)
	}
	return p, nil
}

// awaitRunner waits until the same process of the service has run the runner of the release for a
// while. systemd reports the unit as started before it executes the program, so the first look can
// still show a program of systemd.
func (st *state) awaitRunner(ctx context.Context, version string) error {
	cfg := st.s.restart
	deadline := time.Now().Add(cfg.limit)
	var pid string
	var since time.Time
	for {
		p, err := st.mainProcess(ctx)
		if err != nil {
			return err
		}
		switch {
		case p.exe != runnerProgram(version):
			pid = ""
		case p.pid != pid:
			pid, since = p.pid, time.Now()
		case time.Since(since) >= cfg.settle:
			return nil
		}
		if !time.Now().Before(deadline) {
			msg := fmt.Sprintf("the service did not keep the runner %s running within %s. State of the unit: %s.", version, cfg.limit, p.state)
			return errors.New(msg)
		}
		select {
		case <-ctx.Done():
			msg := fmt.Sprintf("the update stopped while it waited for the runner to start: %v.", ctx.Err())
			return errors.New(msg)
		case <-time.After(cfg.poll):
		}
	}
}

func (st *state) enableCheck(context.Context) (bool, string, error) {
	switch {
	case st.reenabled:
		return true, "The runner is resumed.", nil
	case !st.disabledByDrain:
		return true, "The update did not pause the runner (already done).", nil
	}
	return false, "The runner is still paused.", nil
}

func (st *state) enableApply(ctx context.Context) error {
	if _, err := st.s.opt.Registrar.SetEnabled(ctx, st.hostID, true); err != nil {
		return fmt.Errorf("resume the runner: %w", err)
	}
	st.disabledByDrain, st.reenabled = false, true
	return nil
}

// --- connected ---

// connectConfig is how long an operation waits until the runner is connected.
type connectConfig struct {
	// poll is the time between two looks at the connection.
	poll time.Duration
	// limit is the longest wait. The first message of a runner alone may take half a minute.
	limit time.Duration
}

var defaultConnect = connectConfig{poll: time.Second, limit: 90 * time.Second}

// connectedStep ends an operation only with a runner that is connected, or says why it is not.
// With restart, a runner that is not connected is restarted once: the server turned it away while
// it was paused, and it would come back by itself only minutes later.
func (st *state) connectedStep(restart bool) ops.Step {
	return st.step("connected", st.connectedCheck, func(ctx context.Context) error {
		return st.connectedApply(ctx, restart)
	})
}

// connectedCheck holds for a paused runner too: what a person paused stays as it is.
func (st *state) connectedCheck(ctx context.Context) (bool, string, error) {
	reg := st.s.opt.Registrar
	enabled, err := reg.Enabled(ctx, st.hostID)
	if err != nil {
		return false, "", fmt.Errorf("read whether the runner is paused: %w", err)
	}
	if !enabled {
		return true, "The runner is paused, so it takes no work. Resume it on the Runners page. It connects within 5 minutes after that.", nil
	}
	c, err := reg.Connection(ctx, st.hostID)
	switch {
	case err != nil:
		return false, "", fmt.Errorf("read the connection of the runner: %w", err)
	case !c.Connected:
		return false, "The runner is not paused and not connected.", nil
	case c.NotReady != "":
		msg := "The runner is connected, but it is not ready: " + c.NotReady
		if c.OutsideHours {
			msg += ". It is also outside its hours."
		}
		return true, msg, nil
	case c.OutsideHours:
		return true, "The runner is connected, but it is outside its hours, so it takes no work until they begin.", nil
	}
	return true, "The runner is connected and may take work.", nil
}

func (st *state) connectedApply(ctx context.Context, restart bool) error {
	cfg := st.s.connect
	if restart {
		// Looked at again right before the restart: a runner that has connected by now may have a
		// run, which the restart would end.
		c, err := st.s.opt.Registrar.Connection(ctx, st.hostID)
		if err != nil {
			return fmt.Errorf("read the connection of the runner: %w", err)
		}
		if c.Connected {
			return nil
		}
		if _, err := st.h.run(ctx, "restart the runner", "systemctl restart windkraft-runner.service"); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(cfg.limit)
	for {
		c, err := st.s.opt.Registrar.Connection(ctx, st.hostID)
		if err != nil {
			return fmt.Errorf("read the connection of the runner: %w", err)
		}
		if c.Connected {
			return nil
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the operation stopped while it waited for the runner to connect: %w", ctx.Err())
		case <-time.After(cfg.poll):
		}
	}
	// A person may have paused the runner during the wait. It stays paused, and the check says so.
	enabled, err := st.s.opt.Registrar.Enabled(ctx, st.hostID)
	if err != nil {
		return fmt.Errorf("read whether the runner is paused: %w", err)
	}
	if !enabled {
		return nil
	}
	p, err := st.mainProcess(ctx)
	if err != nil {
		return err
	}
	return fmt.Errorf("the runner is not paused, but it did not connect to this server within %s. State of the unit: %s. See journalctl -u windkraft-runner on the host", cfg.limit, p.state)
}

func pluginRecovery(step ops.Step) ops.Step {
	check, apply := step.Check, step.Apply
	step.Check = func(ctx context.Context, s *ops.Session) (bool, string, error) {
		ok, msg, err := check(ctx, s)
		if err != nil {
			return false, "", fmt.Errorf("%w.%s", err, pluginRetry)
		}
		if !ok {
			msg += pluginRetry
		}
		return ok, msg, nil
	}
	step.Apply = func(ctx context.Context, s *ops.Session) error {
		if err := apply(ctx, s); err != nil {
			return fmt.Errorf("%w.%s", err, pluginRetry)
		}
		return nil
	}
	return step
}

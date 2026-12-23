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

var defaultDrain = drainConfig{poll: 15 * time.Second, max: 20 * time.Minute, reserve: 26 * time.Minute}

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
const msgRunStillActive = "A run is still active on the runner. Disable the runner on the Runners page, wait until its runs have ended, run Update, then enable it again."

// UpdateSteps returns the steps that bring a host that was set up from here to the versions of this
// server: the system check, the guard, the box of the agents, the wait for the runs, then the
// packages, uv, the agents, the runner binary, the git access to GitHub and the unit of the runner,
// the restart, the check of the runner, the enable and the smoke run of the agent programs. It
// changes neither the configuration nor the other units, and no drop-in. Of the logins it rewrites
// only the git credential file, when the setup had written one.
// When the host is out of date, login holds the store and the update brings the host to it.
func (s *Setup) UpdateSteps(t ops.Target, hostID uuid.UUID, login *ops.HostLogin) ([]ops.Step, error) {
	st := &state{s: s, hostID: hostID, target: t, version: strings.TrimPrefix(s.opt.Version, "v")}
	if login != nil {
		st.sync.gitOnly = true
		st.useStore(*login)
	}
	steps := ops.CheckSteps(t)
	steps = append(steps,
		st.guardStep(true),
		st.step("installed", st.installedCheck, nil),
		// Before the drain: on a host that can build no box, the old runner keeps working.
		st.step("box", st.boxCheck, st.boxApply),
		st.step("drain", st.drainCheck, st.drainApply),
	)
	// From here on the runner is disabled: a step that fails says so.
	after := []ops.Step{
		st.step("packages", st.packagesCheck, st.updatePackagesApply),
		st.step("uv", st.uvCheck, st.uvApply),
		st.step("agents", st.agentsCheck, st.agentsApply),
		st.step("runner-binary", st.binaryCheck, st.binaryApply),
		st.step("git-access", st.gitAccessCheck, st.gitAccessApply),
		st.step("runner-unit", st.runnerUnitCheck, st.runnerUnitApply),
		st.step("restart", st.restartCheck, st.restartApply),
		st.runnerCheckStep(),
		st.step("enable", st.enableCheck, st.enableApply),
	}
	if login != nil {
		// After runner-binary.
		after = slices.Insert(after, 3, st.loginSteps()...)
	}
	for _, a := range after {
		steps = append(steps, runnerStaysDisabled(a))
	}
	// After enable, so that no work waits for it, and without the note: the runner is enabled.
	return append(steps, st.smokeRunStep()), nil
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
		return true, "The runner is disabled and no run is active.", nil
	}
	return false, "The runner is still enabled or a run is active.", nil
}

// drainApply disables the runner and waits until its runs have ended. It enables the runner again
// when it disabled it and has to give up.
func (st *state) drainApply(ctx context.Context) error {
	reg := st.s.opt.Registrar
	was, err := reg.SetEnabled(ctx, st.hostID, false)
	if err != nil {
		return fmt.Errorf("disable the runner: %w", err)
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
			return st.giveUp(ctx, fmt.Errorf("%s", msgRunStillActive))
		}
		select {
		case <-ctx.Done():
			return st.giveUp(ctx, fmt.Errorf("the update stopped while it waited for the runs to end: %w", ctx.Err()))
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
		return fmt.Errorf("%w. The runner could not be enabled again (%w). %s", cause, err, ops.RunnerStaysDisabled)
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

// updatePackagesApply reads the new versions from the apt repositories first: the setup did it
// only when it wrote a repository.
func (st *state) updatePackagesApply(ctx context.Context) error {
	if _, err := st.h.run(ctx, "apt-get update", aptGet+"update -qq"); err != nil {
		return err
	}
	return st.packagesApply(ctx)
}

// restartCheck compares the binary of the running service with the release of this server.
func (st *state) restartCheck(ctx context.Context) (bool, string, error) {
	if st.unitChanged {
		return false, "The service does not run with the new unit yet.", nil
	}
	v, err := st.releaseVersion()
	if err != nil {
		return false, err.Error(), nil
	}
	want := optDir + "/" + v + "/windkraft-runner"
	res, err := st.h.sudo(ctx, "readlink /proc/$(systemctl show --property MainPID --value windkraft-runner.service)/exe", nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == want {
		return true, "The service runs the runner " + v + " (already done).", nil
	}
	return false, "The service does not run the runner " + v + " yet.", nil
}

func (st *state) restartApply(ctx context.Context) error {
	if _, err := st.h.run(ctx, "restart the runner", "systemctl restart windkraft-runner.service"); err != nil {
		return err
	}
	st.unitChanged = false
	return nil
}

func (st *state) enableCheck(context.Context) (bool, string, error) {
	switch {
	case st.reenabled:
		return true, "The runner is enabled again.", nil
	case !st.disabledByDrain:
		return true, "The update did not disable the runner (already done).", nil
	}
	return false, "The runner is still disabled.", nil
}

func (st *state) enableApply(ctx context.Context) error {
	if _, err := st.s.opt.Registrar.SetEnabled(ctx, st.hostID, true); err != nil {
		return fmt.Errorf("enable the runner: %w", err)
	}
	st.disabledByDrain, st.reenabled = false, true
	return nil
}

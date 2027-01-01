// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// currentLink is the link to the release the service runs.
const currentLink = optDir + "/current"

// binDir holds the links to the runner, the agents, uv, mise and gh.
const binDir = "/usr/local/bin"

// RemoveSteps returns the steps that take the runner from a host that was set up from here: the
// system check, the guard, and then the removal. Every step holds when its part is already gone,
// so a remove that stopped halfway runs again and continues. Every path is a constant of this
// package: no path is read from the host.
// With requireSaved the step about unpushed work refuses instead of reporting, and nothing is
// deleted before it.
func (s *Setup) RemoveSteps(t ops.Target, hostID uuid.UUID, requireSaved bool) ([]ops.Step, error) {
	st := &state{s: s, hostID: hostID, target: t}
	work := st.step("unpushed-work", st.unpushedCheck, nil)
	if requireSaved {
		work = st.step("unpushed-work", st.savedCheck, st.savedApply)
	}
	steps := ops.CheckSteps()
	steps = append(steps,
		st.guardStep(false),
		st.step("idle", st.idleCheck, st.idleApply),
		work,
		st.step("units", st.unitsCheck, st.unitsApply),
		st.step("user", st.removeUserCheck, st.removeUserApply),
		st.step("config", st.removeConfigCheck, st.removeConfigApply),
		st.step("files", st.removeFilesCheck, st.removeFilesApply),
		st.step("registration", st.registrationCheck, st.registrationApply),
		st.step("packages-stay", func(ctx context.Context) (bool, string, error) {
			// Every step before this one held, so the logins went with the user.
			if err := s.opt.Registrar.LoginRemoved(ctx, hostID); err != nil {
				return false, "", err
			}
			return st.packagesStayCheck(ctx)
		}, nil),
	)
	return steps, nil
}

// --- guard ---

// guardStep is the step that makes sure the host is one this server set up. Every remnant that is
// there must belong to this server's setup. It has no Apply: a mismatch fails it and nothing changes.
// An update needs all four remnants, a remove accepts the ones that an earlier remove already took.
func (st *state) guardStep(requireAll bool) ops.Step {
	return st.step("guard", func(ctx context.Context) (bool, string, error) { return st.guard(ctx, requireAll) }, nil)
}

func (st *state) guard(ctx context.Context, requireAll bool) (bool, string, error) {
	refuse := func(format string, a ...any) (bool, string, error) {
		return false, "This host does not look like one that this Windkraft set up, so nothing was changed: " + fmt.Sprintf(format, a...), nil
	}
	exists, fact, _, err := st.userFact(ctx)
	if err != nil {
		return false, "", err
	}
	if fact != "" {
		return refuse("%s", fact)
	}
	if requireAll && !exists {
		return refuse("the user %s does not exist.", runnerUser)
	}
	states, err := st.h.fileStates(ctx, configPath, tokenPath, currentLink)
	if err != nil {
		return false, "", err
	}
	if _, in := states[configPath]; in {
		if strings.HasPrefix(states[configPath], "link ") {
			return refuse("%s is a link.", configPath)
		}
		res, err := st.h.sudo(ctx, "cat "+ops.Quote(configPath), nil)
		if err != nil {
			return false, "", err
		}
		if server := serverLine(res.Stdout); res.ExitCode != 0 || strings.TrimRight(server, "/") != strings.TrimRight(st.s.opt.ServerURL, "/") {
			return refuse("%s points to another server.", configPath)
		}
	} else if requireAll {
		return refuse("%s is missing.", configPath)
	}
	if _, in := states[tokenPath]; in {
		ok, err := st.tokenIsOurs(ctx)
		if err != nil {
			return false, "", err
		}
		if !ok {
			return refuse("the token in %s does not belong to the runner of this host.", tokenPath)
		}
	} else if requireAll {
		return refuse("%s is missing.", tokenPath)
	}
	if _, in := states[currentLink]; in {
		res, err := st.h.sudo(ctx, "readlink "+ops.Quote(currentLink), nil)
		if err != nil {
			return false, "", err
		}
		if target := strings.TrimSpace(res.Stdout); res.ExitCode != 0 || !intoOpt(target) {
			return refuse("%s is not a link into %s/.", currentLink, optDir)
		}
	} else if requireAll {
		return refuse("%s is missing.", currentLink)
	}
	return true, "The host is one that this Windkraft set up: the user, the server in the configuration, the token and the release link match.", nil
}

// intoOpt reports whether a link target lies inside the folder of the runner.
func intoOpt(target string) bool {
	return strings.HasPrefix(target, optDir+"/") && !strings.Contains(target, "..")
}

// serverLine is the value of the first server: line of a config.yaml.
func serverLine(config string) string {
	for line := range strings.SplitSeq(config, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "server:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// tokenIsOurs hashes the token file on the host, so the token itself never travels, and asks
// whether that hash belongs to the runner of the host. The file ends with a line break that the
// token does not have, and internal/token hashes the token alone.
func (st *state) tokenIsOurs(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "tr -d '\\n' < "+ops.Quote(tokenPath)+" | sha256sum", nil)
	if err != nil {
		return false, err
	}
	f := strings.Fields(res.Stdout)
	if res.ExitCode != 0 || len(f) == 0 {
		return false, nil
	}
	sum, err := hex.DecodeString(f[0])
	if err != nil || len(sum) != 32 {
		return false, nil
	}
	return st.s.opt.Registrar.RunnerOwnsToken(ctx, st.hostID, sum)
}

// --- idle ---

func (st *state) idleCheck(ctx context.Context) (bool, string, error) {
	has, err := st.s.opt.Registrar.HasRunner(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if !has {
		return true, "The host has no runner any more (already done).", nil
	}
	live, err := st.s.opt.Registrar.LiveRuns(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if live > 0 {
		return false, ops.MsgRunActive, nil
	}
	on, err := st.s.opt.Registrar.Enabled(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if on {
		return false, "The runner is not paused yet.", nil
	}
	return true, "No run is active and the runner is paused, so the scheduler places no new run (already done).", nil
}

// idleApply disables the runner of a host that has no live run. A busy runner stays as it is: the
// check after this apply reports the refusal, so the message is the one of the handler.
func (st *state) idleApply(ctx context.Context) error {
	live, err := st.s.opt.Registrar.LiveRuns(ctx, st.hostID)
	if err != nil || live > 0 {
		return err
	}
	_, err = st.s.opt.Registrar.SetEnabled(ctx, st.hostID, false)
	return err
}

// --- unpushed work ---

var unpushedLine = regexp.MustCompile(`^(\d+) ` + regexp.QuoteMeta(workDir) + `/tasks/([0-9a-f-]{36})/worktree$`)

// unpushedScript counts, in the worktree of every task, the commits on a branch that no remote has.
// It runs as the runner user: the repository belongs to that user. A hook or a monitor of the
// repository does not run.
const unpushedScript = `for d in ` + workDir + `/tasks/*/worktree; do [ -d "$d" ] || continue; ` +
	`n=$(git -C "$d" -c core.hooksPath=/dev/null -c core.fsmonitor= rev-list --count --branches --not --remotes 2>/dev/null) || continue; ` +
	`echo "$n $d"; done; true`

// unpushedCheck reports and never fails: the work is deleted in a later step, and the message
// stays in the history of the operation.
func (st *state) unpushedCheck(ctx context.Context) (bool, string, error) {
	if gone, err := st.userGone(ctx); err == nil && gone {
		return true, "The user " + runnerUser + " and its work directory are already gone, so there is no unpushed work to report.", nil
	}
	res, err := st.h.user(ctx, unpushedScript)
	if err != nil {
		return true, "The work directories could not be read, so unpushed work is unknown: " + err.Error(), nil
	}
	// The script ends in true: a failing exit code comes from runuser, not from a repository.
	if res.ExitCode != 0 {
		return true, fmt.Sprintf("The work directories could not be read (exit %d), so unpushed work is unknown: %s", res.ExitCode, st.h.output(res)), nil
	}
	var ids []uuid.UUID
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		m := unpushedLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		if n, _ := strconv.Atoi(m[1]); n == 0 {
			continue
		}
		if id, err := uuid.Parse(m[2]); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return true, "No task has commits on this host that were never pushed.", nil
	}
	numbers, err := st.s.opt.Registrar.TaskNumbers(ctx, ids)
	if err != nil {
		return true, fmt.Sprintf("%d tasks have commits on this host that were never pushed, and they are deleted. Their numbers could not be read: %v", len(ids), err), nil
	}
	var list []string
	unknown := 0
	sort.Slice(ids, func(i, j int) bool { return numbers[ids[i]] < numbers[ids[j]] })
	for _, id := range ids {
		if n, ok := numbers[id]; ok {
			list = append(list, "#"+strconv.FormatInt(n, 10))
		} else {
			unknown++
		}
	}
	msg := "These tasks have commits on this host that were never pushed. They are deleted with the work directory: " + strings.Join(list, ", ") + "."
	if unknown > 0 {
		msg += fmt.Sprintf(" %d more directories belong to tasks that this server does not know.", unknown)
	}
	return true, msg, nil
}

// --- units ---

// removedUnits are the units a removal stops.
var removedUnits = []string{"windkraft-runner.service", "windkraft-plugins-update.timer", "windkraft-mise-prune.timer"}

// unitPaths are the unit files the setup wrote.
func (st *state) unitPaths() []string {
	units := st.units()
	out := make([]string, len(units))
	for i, u := range units {
		out[i] = u.path
	}
	return out
}

func (st *state) unitsCheck(ctx context.Context) (bool, string, error) {
	states, err := st.h.fileStates(ctx, st.unitPaths()...)
	if err != nil {
		return false, "", err
	}
	if len(states) > 0 {
		return false, "Unit files of Windkraft are still on the host.", nil
	}
	res, err := st.h.sudo(ctx, "systemctl is-active "+strings.Join(removedUnits, " ")+" 2>&1; true", nil)
	if err != nil {
		return false, "", err
	}
	if slicesContains(strings.Fields(res.Stdout), "active") {
		return false, "A unit of Windkraft is still active.", nil
	}
	return true, "The units windkraft-runner, windkraft-plugins-update and windkraft-mise-prune are stopped and their files are gone (already done).", nil
}

func slicesContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (st *state) unitsApply(ctx context.Context) error {
	// Each unit on its own: systemd does nothing at all when one of several units is missing, and a
	// host without Claude Code has no plugin timer. stop also ends a unit whose file is already
	// gone. The check after this apply decides.
	if _, err := st.h.sudo(ctx, "for u in "+strings.Join(removedUnits, " ")+`; do systemctl disable --now "$u" || systemctl stop "$u"; done; true`, nil); err != nil {
		return err
	}
	quoted := make([]string, 0, 5)
	for _, p := range st.unitPaths() {
		quoted = append(quoted, ops.Quote(p))
	}
	if _, err := st.h.run(ctx, "remove the unit files", "rm -f -- "+strings.Join(quoted, " ")); err != nil {
		return err
	}
	_, err := st.h.run(ctx, "reload systemd", "systemctl daemon-reload")
	return err
}

// --- user ---

func (st *state) userGone(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "getent passwd "+runnerUser, nil)
	if err != nil {
		return false, err
	}
	return res.ExitCode != 0, nil
}

func (st *state) removeUserCheck(ctx context.Context) (bool, string, error) {
	gone, err := st.userGone(ctx)
	if err != nil {
		return false, "", err
	}
	states, err := st.h.fileStates(ctx, homeDir)
	if err != nil {
		return false, "", err
	}
	if !gone {
		return false, "The user " + runnerUser + " still exists.", nil
	}
	if len(states) > 0 {
		return false, homeDir + " still exists.", nil
	}
	return true, "The user " + runnerUser + " and " + homeDir + " are gone (already done).", nil
}

// stopUserProcesses ends every process of the runner user and waits for them.
const stopUserProcesses = `pkill -u ` + runnerUser + `; i=0; while pgrep -u ` + runnerUser + ` >/dev/null && [ "$i" -lt 20 ]; do sleep 0.5; i=$((i+1)); done; pkill -KILL -u ` + runnerUser + `; true`

func (st *state) removeUserApply(ctx context.Context) error {
	gone, err := st.userGone(ctx)
	if err != nil {
		return err
	}
	if !gone {
		if _, err := st.h.sudo(ctx, stopUserProcesses, nil); err != nil {
			return err
		}
		// userdel -r removes the home that passwd names, and the group of the user. It can exit
		// with a code for a mail spool that does not exist, so the check below decides.
		if _, err := st.h.sudo(ctx, "userdel -r "+runnerUser, nil); err != nil {
			return err
		}
		if gone, err = st.userGone(ctx); err != nil {
			return err
		} else if !gone {
			return fmt.Errorf("userdel could not remove the user %s. A process of the user may still run: end it on the host and run the removal again", runnerUser)
		}
	}
	// rm never follows a link, and --one-file-system stops at a mount.
	_, err = st.h.run(ctx, "remove "+homeDir, "rm -rf --one-file-system -- "+ops.Quote(homeDir))
	return err
}

// --- config and files ---

func (st *state) removeConfigCheck(ctx context.Context) (bool, string, error) {
	states, err := st.h.fileStates(ctx, configDir)
	if err != nil {
		return false, "", err
	}
	if len(states) > 0 {
		return false, configDir + " still exists.", nil
	}
	return true, configDir + " is gone (already done).", nil
}

func (st *state) removeConfigApply(ctx context.Context) error {
	_, err := st.h.run(ctx, "remove "+configDir, "rm -rf --one-file-system -- "+ops.Quote(configDir))
	return err
}

// agentBinaries are the names of the agent links of versions.yaml, in a fixed order.
func (st *state) agentBinaries() []string {
	var out []string
	for _, a := range st.s.v.Agents {
		out = append(out, a.Binary)
	}
	sort.Strings(out)
	return out
}

// linksIntoOpt lists the links of the runner, of the agents, of uv, mise and gh in /usr/local/bin that point into the folder of
// the runner. A link of another target, or a file that is no link, is not ours.
func (st *state) linksIntoOpt(ctx context.Context) ([]string, error) {
	var out []string
	for _, b := range append(st.agentBinaries(), st.s.v.UV.Binary, st.s.v.Mise.Binary, st.s.v.Gh.Binary, path.Base(runnerLink)) {
		link := binDir + "/" + b
		res, err := st.h.sudo(ctx, "readlink "+ops.Quote(link), nil)
		if err != nil {
			return nil, err
		}
		if res.ExitCode == 0 && intoOpt(strings.TrimSpace(res.Stdout)) {
			out = append(out, link)
		}
	}
	return out, nil
}

func (st *state) removeFilesCheck(ctx context.Context) (bool, string, error) {
	states, err := st.h.fileStates(ctx, optDir)
	if err != nil {
		return false, "", err
	}
	if len(states) > 0 {
		return false, optDir + " still exists.", nil
	}
	links, err := st.linksIntoOpt(ctx)
	if err != nil {
		return false, "", err
	}
	if len(links) > 0 {
		return false, "Links into " + optDir + " are still in " + binDir + ": " + strings.Join(links, ", ") + ".", nil
	}
	return true, optDir + " and the links of the runner, the agents, uv, mise and gh are gone (already done).", nil
}

func (st *state) removeFilesApply(ctx context.Context) error {
	if _, err := st.h.run(ctx, "remove "+optDir, "rm -rf --one-file-system -- "+ops.Quote(optDir)); err != nil {
		return err
	}
	links, err := st.linksIntoOpt(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if _, err := st.h.run(ctx, "remove "+l, "rm -f -- "+ops.Quote(l)); err != nil {
			return err
		}
	}
	return nil
}

// --- registration ---

func (st *state) registrationCheck(ctx context.Context) (bool, string, error) {
	has, err := st.s.opt.Registrar.HasRunner(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if has {
		return false, "The runner of this host is still registered.", nil
	}
	if st.cutOff {
		return true, "The runner is deleted and its token no longer works. Sessions and usage keep its name.", nil
	}
	return true, "The host has no runner registered any more (already done).", nil
}

func (st *state) registrationApply(ctx context.Context) error {
	if err := st.s.opt.Registrar.CutOff(ctx, st.hostID); err != nil {
		return err
	}
	st.cutOff = true
	return nil
}

// --- what stays ---

func (st *state) packagesStayCheck(context.Context) (bool, string, error) {
	var b strings.Builder
	b.WriteString("These stay on the host. Remove them by hand if you want them gone.\n")
	b.WriteString("Apt repositories and keys:\n")
	for _, r := range st.s.v.Repositories {
		fmt.Fprintf(&b, "- %s: %s and %s\n", r.Name, r.sourcesPath(), r.KeyPath)
	}
	b.WriteString("Packages from versions.yaml:")
	for _, p := range st.s.v.Packages {
		fmt.Fprintf(&b, " %s", p.Name)
	}
	b.WriteString(", the packages of the distribution and the libraries of Chromium that the setup installed.\n")
	fmt.Fprintf(&b, "An earlier release may have left the packages gh and mise, the files %s, and the keys /etc/apt/keyrings/github-cli.gpg and /etc/apt/keyrings/mise.asc.\n", strings.Join(oldSources, " and "))
	fmt.Fprintf(&b, "The setup holds %[1]s: run apt-mark unhold %[1]s before you remove it.\n", claudePackage)
	b.WriteString("Remove the packages with apt-get remove, then the files above.\n")
	// The hardening stays: a removal must not open a machine again without being asked.
	b.WriteString("The hardening stays too. To undo it:\n")
	fmt.Fprintf(&b, "- security updates: rm %s\n", aptSecurityPath)
	fmt.Fprintf(&b, "- firewall: systemctl disable --now windkraft-firewall.service, then rm %s %s\n", firewallPath, firewallUnitPath)
	fmt.Fprintf(&b, "- SSH: rm %s, then systemctl reload ssh\n", sshdPath)
	if st.target.WSL {
		fmt.Fprintf(&b, "- clock, if systemd-timesyncd is masked: %s\n", clockUndo)
	}
	b.WriteString("The service of Windkraft and the host record stay: set the host up again, or delete it in the list of hosts and run `sudo /opt/windkraft-host/current/windkraft-runner host-service uninstall` on the machine.")
	return true, b.String(), nil
}

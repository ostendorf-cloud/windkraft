// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// The box every agent runs in is built by bubblewrap.
const (
	bwrapPackage = "bubblewrap"
	bwrapBinary  = "/usr/bin/bwrap"

	apparmorDir = "/etc/apparmor.d"
	// apparmorProfile lets bwrap make user namespaces. apparmorStock is the profile of the
	// apparmor package for bwrap: two profiles of one program conflict, and with the stock one
	// alone no program in the box can make a user namespace of its own, as Chromium does.
	apparmorProfile      = apparmorDir + "/windkraft-bwrap"
	apparmorStock        = apparmorDir + "/bwrap-userns-restrict"
	apparmorStockOff     = apparmorDir + "/disable/bwrap-userns-restrict"
	apparmorLoadedList   = "/sys/kernel/security/apparmor/profiles"
	apparmorParserBinary = "/usr/sbin/apparmor_parser"
)

const apparmorProfileText = `# Written by the setup of windkraft.
# bubblewrap builds the box of the agents: it, and no other program, may make user namespaces.
abi <abi/4.0>,
include <tunables/global>

profile windkraft-bwrap ` + bwrapBinary + ` flags=(unconfined) {
  userns,
}
`

// The states of apparmorStateScript.
const (
	apparmorNotNeeded = "not-needed"
	apparmorLoaded    = "loaded"
)

// apparmorStateScript says whether AppArmor keeps programs from making user namespaces, and if it
// does, whether the profile of windkraft is the one in force for bwrap.
const apparmorStateScript = `if [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)" != 1 ] || [ ! -x ` + apparmorParserBinary + ` ]; then echo ` + apparmorNotNeeded + `; exit 0; fi
if [ -e ` + apparmorStock + ` ]; then
  if [ ! -L ` + apparmorStockOff + ` ] || grep -qE '^(unpriv_)?bwrap ' ` + apparmorLoadedList + `; then echo stock-active; exit 0; fi
fi
if grep -q '^windkraft-bwrap ' ` + apparmorLoadedList + `; then echo ` + apparmorLoaded + `; else echo not-loaded; fi`

// apparmorLoadScript turns the stock profile off and loads the one of windkraft. When that does
// not load, the host gets the stock profile back.
const apparmorLoadScript = `set -e
if [ -e ` + apparmorStock + ` ]; then
  mkdir -p ` + apparmorDir + `/disable
  ln -sfn ` + apparmorStock + ` ` + apparmorStockOff + `
  if grep -qE '^(unpriv_)?bwrap ' ` + apparmorLoadedList + `; then ` + apparmorParserBinary + ` -R ` + apparmorStock + ` || true; fi
fi
if ! ` + apparmorParserBinary + ` -r ` + apparmorProfile + `; then
  rm -f ` + apparmorProfile + `
  if [ -e ` + apparmorStock + ` ]; then rm -f ` + apparmorStockOff + `; ` + apparmorParserBinary + ` -r ` + apparmorStock + `; fi
  exit 1
fi`

// testBoxCommand builds a box as the runner does, as the runner user and under the hardening of
// its unit.
func testBoxCommand() string {
	cmd := []string{"systemd-run", "--quiet", "--collect", "--wait", "--pipe"}
	for _, p := range append([]string{"User=" + runnerUser, "RuntimeMaxSec=20"}, serviceRestrictions()...) {
		cmd = append(cmd, "--property="+ops.Quote(p))
	}
	cmd = append(cmd, bwrapBinary, "--unshare-user", "--unshare-pid", "--unshare-ipc",
		"--unshare-net", "--new-session",
		"--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--", "/usr/bin/true")
	return strings.Join(cmd, " ")
}

func (st *state) bwrapInstalled(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "dpkg-query -W -f='${db:Status-Abbrev}' "+bwrapPackage+" 2>/dev/null; true", nil)
	if err != nil {
		return false, err
	}
	return installedState(res.Stdout), nil
}

// apparmorState is what apparmorStateScript prints.
func (st *state) apparmorState(ctx context.Context) (string, error) {
	res, err := st.h.run(ctx, "read the state of AppArmor", apparmorStateScript)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// apparmorInPlace reports whether there is nothing to do for AppArmor on this host.
func (st *state) apparmorInPlace(ctx context.Context) (bool, error) {
	got, err := st.apparmorState(ctx)
	if err != nil || got == apparmorNotNeeded {
		return err == nil, err
	}
	sums, err := st.h.fileSums(ctx, apparmorProfile)
	if err != nil {
		return false, err
	}
	return got == apparmorLoaded && sums[apparmorProfile] == sum([]byte(apparmorProfileText)), nil
}

// boxCheck passes when a test box starts. A host that cannot build one passes only when its
// configuration allows work without a box.
func (st *state) boxCheck(ctx context.Context) (bool, string, error) {
	installed, err := st.bwrapInstalled(ctx)
	if err != nil {
		return false, "", err
	}
	allowed, err := st.allowsWithoutBox(ctx)
	if err != nil {
		return false, "", err
	}
	var problem string
	switch {
	case !installed:
		problem = "The package " + bwrapPackage + " is not installed."
	default:
		inPlace, err := st.apparmorInPlace(ctx)
		if err != nil {
			return false, "", err
		}
		if !inPlace {
			problem = "The AppArmor profile " + apparmorProfile + " is not in force, so AppArmor blocks the box of the agents. Run \"sudo apparmor_parser -r " + apparmorProfile + "\" on the host to see why, and check that " + apparmorStock + " is not loaded."
			break
		}
		res, err := st.h.sudo(ctx, testBoxCommand(), nil)
		if err != nil {
			return false, "", err
		}
		if res.ExitCode == 0 {
			return true, "A test box for the agents started (already done).", nil
		}
		problem = boxProblem(st.h.output(res))
	}
	// The apply runs first in any case: it may repair what is missing.
	if allowed && st.boxApplied {
		return true, "No box can be built, and " + configPath + " allows work without one (allow_without_boundary): agents can read the logins of the runner. " + problem, nil
	}
	return false, problem, nil
}

// boxProblem names the cause of a test box that did not start, and the fix.
func boxProblem(output string) string {
	var cause string
	switch {
	case strings.Contains(output, "Function not implemented"), strings.Contains(output, "Can't mount proc"):
		cause = "The host does not let a service build the box. This is usual in a container: run the runner on a virtual or physical machine, or let the container make user namespaces and mount /proc."
	case strings.Contains(output, "uid map"), strings.Contains(output, "namespace"), strings.Contains(output, "loopback: Failed"):
		cause = "The host blocks user namespaces. Allow them: check the sysctls user.max_user_namespaces and kernel.unprivileged_userns_clone, and with AppArmor that the package apparmor is installed and no other profile takes " + bwrapBinary + "."
	default:
		cause = "bubblewrap cannot build a box: fix what it reports."
	}
	return fmt.Sprintf("The test box for the agents did not start. %s To run agents without a box, which lets them read the logins of the runner, add \"allow_without_boundary: true\" to %s. Then run the operation again. It reports: %s", cause, configPath, output)
}

func (st *state) boxApply(ctx context.Context) error {
	installed, err := st.bwrapInstalled(ctx)
	if err != nil {
		return err
	}
	if !installed {
		if _, err := st.h.run(ctx, "apt-get update", aptGet+"update -qq"); err != nil {
			return err
		}
		if _, err := st.h.run(ctx, "install "+bwrapPackage, aptGet+"install -y --no-install-recommends "+bwrapPackage); err != nil {
			return err
		}
	}
	inPlace, err := st.apparmorInPlace(ctx)
	if err != nil {
		return err
	}
	if !inPlace {
		if err := st.loadApparmorProfile(ctx); err != nil {
			allowed, readErr := st.allowsWithoutBox(ctx)
			if readErr != nil || !allowed {
				return err
			}
		}
	}
	st.boxApplied = true
	return nil
}

func (st *state) loadApparmorProfile(ctx context.Context) error {
	if err := st.h.writeFile(ctx, apparmorProfile, "0644", "root", "root", []byte(apparmorProfileText)); err != nil {
		return err
	}
	if _, err := st.h.run(ctx, "load the AppArmor profile of bubblewrap", apparmorLoadScript); err != nil {
		return fmt.Errorf("%w. Without it AppArmor blocks the box of the agents: fix what apparmor_parser reports, or add \"allow_without_boundary: true\" to %s, then run the operation again", err, configPath)
	}
	return nil
}

// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"errors"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// WSLConfig is the file of a distribution that says what it shares with Windows.
const WSLConfig = "/etc/wsl.conf"

// wslDrives lists the mounted Windows drives: WSL mounts them as drvfs, over 9p or virtiofs.
const wslDrives = `awk '$3 == "drvfs" || $4 ~ /(^|,)aname=drvfs/ || $1 ~ /^[A-Za-z]:/ || $1 ~ /^drvfs/ { print $2 }' /proc/mounts`

// wslStaleScript fails when the settings of WSL changed after the distribution started, so they do
// not count yet. The start of PID 1 is its start in ticks after the boot (field 22 of its stat
// file, the 20th after the name, which may hold spaces) plus the time of the boot. The time of the
// folder /proc/1 is not the start: the kernel sets it when it first makes the entry.
func wslStaleScript(config, proc string) string {
	return `test "$(stat -c %Y ` + config + `)" -le "$(($(awk '$1 == "btime" { print $2 }' ` + proc + `/stat) + $(sed 's/.*) //' ` + proc + `/1/stat | awk '{ print $20 }') / $(getconf CLK_TCK)))"`
}

// WSLSteps returns the steps of a WSL 2 distribution that a check and a setup share. The step wsl
// fails while agents could reach Windows: while a Windows drive is mounted, or Windows programs can
// start. Both are turned off in /etc/wsl.conf, which counts from the next start of the
// distribution. The step wsl-loopback only reports and changes nothing.
func WSLSteps() []ops.Step {
	return []ops.Step{{Key: "wsl", Check: wslCheck}, {Key: "wsl-loopback", Check: wslLoopbackCheck}}
}

const loopbackGuide = "https://docs.windkraft.dev/guides/run-a-runner-on-windows#a-closed-local-port-hangs"

// wslLoopbackCheck says whether connections to closed ports on 127.0.0.1 can hang. In the mirrored
// networking mode WSL sends them through loopback0 to Windows, and the refusal does not come back:
// https://github.com/microsoft/WSL/issues/10855. It reads the route and not the interfaces:
// loopback0 also exists when a routing rule keeps 127.0.0.0/8 inside Linux.
func wslLoopbackCheck(ctx context.Context, s *ops.Session) (bool, string, error) {
	res, err := s.Remote.Run(ctx, "ip route get 127.0.0.1", nil)
	if err != nil {
		return false, "", err
	}
	switch {
	case res.ExitCode != 0:
		return true, "Not checked, because the route to 127.0.0.1 could not be read.", nil
	case strings.Contains(res.Stdout+" ", " dev loopback0 "):
		return true, "WSL runs in mirrored mode, so a connection to a closed port on 127.0.0.1 can hang for about two minutes. Nothing was changed. See " + loopbackGuide, nil
	}
	return true, "Connections to 127.0.0.1 stay inside Linux.", nil
}

// clockUndo gives systemd-timesyncd back the clock that the step wsl-clock took from it.
const clockUndo = "sudo systemctl unmask systemd-timesyncd.service && sudo systemctl start systemd-timesyncd.service"

// wslClockCheck and wslClockApply leave the clock of a WSL 2 distribution to WSL. All
// distributions share one kernel clock. WSL runs chronyd, which sets it from the clock of Windows,
// and systemd-timesyncd in the distribution sets it too, so the clock jumps back and forth:
// https://github.com/microsoft/WSL/issues/42426. WSL masks the unit itself from 3.1.0 on, so the
// step can go once that is the oldest version of WSL that windkraft supports.
//
// The check reads LoadState: it is "masked" for every kind of mask, also one that lasts only until
// the next start.
func (st *state) wslClockCheck(ctx context.Context) (bool, string, error) {
	res, err := st.h.run(ctx, "read the state of systemd-timesyncd", "systemctl show --property LoadState --property ActiveState systemd-timesyncd.service")
	if err != nil {
		return false, "", err
	}
	unit := map[string]string{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			unit[k] = v
		}
	}
	load, active := unit["LoadState"], unit["ActiveState"]
	switch {
	case load == "":
		return false, "", errors.New("systemd did not say whether it has systemd-timesyncd")
	case load == "not-found":
		return true, "systemd-timesyncd is not installed, so nothing was changed.", nil
	case load == "masked" && (active == "inactive" || active == "failed"):
		return true, "systemd-timesyncd is masked, so only WSL sets the clock, from the clock of Windows (already done). To undo it: " + clockUndo, nil
	}
	// Without this device the chronyd of WSL does not start, so a mask would leave no time sync.
	res, err = st.h.sudo(ctx, "test -e /dev/ptp0", nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return true, "Not changed: /dev/ptp0 is missing, so WSL cannot set the clock itself and systemd-timesyncd stays as it is.", nil
	}
	return false, "systemd-timesyncd is not masked and stopped.", nil
}

func (st *state) wslClockApply(ctx context.Context) error {
	_, err := st.h.run(ctx, "mask systemd-timesyncd", "systemctl mask --now systemd-timesyncd.service")
	return err
}

const msgWSLRestart = " Restart the distribution in Windows with `wsl --terminate <name>`, start it again and run this once more."

func wslCheck(ctx context.Context, s *ops.Session) (bool, string, error) {
	res, err := s.Remote.Sudo(ctx, "cat "+WSLConfig+" 2>/dev/null; true", nil)
	if err != nil {
		return false, "", err
	}
	if missing := wslOpen(res.Stdout); len(missing) > 0 {
		return false, "Agents could reach Windows: " + WSLConfig + " does not set " + strings.Join(missing, ", ") + ". Run the command of the host on the machine again." + msgWSLRestart, nil
	}
	res, err = s.Remote.Sudo(ctx, wslDrives, nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return false, "The mounted drives cannot be read.", nil
	}
	if drives := strings.Fields(res.Stdout); len(drives) > 0 {
		return false, "Windows drives are mounted: " + strings.Join(drives, ", ") + "." + msgWSLRestart, nil
	}
	res, err = s.Remote.Sudo(ctx, wslStaleScript(WSLConfig, "/proc"), nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return false, WSLConfig + " changed after the distribution started, so Windows programs may still start." + msgWSLRestart, nil
	}
	return true, "No Windows drive is mounted and the start of Windows programs is off (already done).", nil
}

// wslOpen names the settings of /etc/wsl.conf that leave Windows open. A missing setting is open:
// WSL mounts the drives and starts Windows programs unless it is told not to.
func wslOpen(config string) []string {
	got := map[string]string{}
	section := ""
	for line := range strings.SplitSeq(config, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(line, "[] \t"))
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		v, _, _ = strings.Cut(v, "#")
		got[section+"."+strings.ToLower(strings.TrimSpace(k))] = strings.ToLower(strings.Trim(strings.TrimSpace(v), `"`))
	}
	var open []string
	for _, k := range []string{"automount.enabled", "automount.mountfstab", "interop.enabled", "interop.appendwindowspath"} {
		if got[k] != "false" {
			section, key, _ := strings.Cut(k, ".")
			open = append(open, "["+section+"] "+key+"=false")
		}
	}
	return open
}

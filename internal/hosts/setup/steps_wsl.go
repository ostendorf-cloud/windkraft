// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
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

// WSLStep fails while agents could reach Windows: while a Windows drive is mounted, or Windows
// programs can start. Both are turned off in /etc/wsl.conf, which counts from the next start of
// the distribution.
func WSLStep() ops.Step {
	return ops.Step{Key: "wsl", Check: wslCheck}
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

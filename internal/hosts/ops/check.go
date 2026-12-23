// SPDX-License-Identifier: Elastic-2.0

package ops

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The commands of the system check. Tests answer them by name.
const (
	cmdSudoProbe = "sudo -n true"
	cmdOSRelease = "cat /etc/os-release"
	cmdArch      = "uname -m"
	cmdInit      = "cat /proc/1/comm"
	cmdDisk      = "df -Pk /var/lib"
)

// MinFreeKiB is the free space the setup needs on /var/lib: 10 GiB.
const MinFreeKiB = 10 * 1024 * 1024

// Target is what the steps of an operation need to know about the way to the machine.
type Target struct {
	// Connect are the steps that come first: they set the remote of the session. It is empty
	// where the steps run on the machine itself.
	Connect []Step
	// Prove opens a new connection to the machine, or from it, after a change of who can reach
	// it. The change is undone when it fails.
	Prove func(ctx context.Context, timeout time.Duration) error
	// OwnKey is the public key of windkraft on the machine in SSH wire form, nil when it has none.
	OwnKey []byte
	// WSL says that the machine is a distribution of the Windows Subsystem for Linux.
	WSL bool
}

// CheckSteps are the steps of the system check.
func CheckSteps(t Target) []Step {
	return append(slices.Clone(t.Connect),
		Step{Key: "privileges", Check: privileges},
		Step{Key: "os", Check: osStep},
		Step{Key: "arch", Check: arch},
		Step{Key: "systemd", Check: systemd},
		Step{Key: "disk", Check: disk},
	)
}

func privileges(ctx context.Context, s *Session) (bool, string, error) {
	if s.Remote.Root() {
		return true, "The login user is root.", nil
	}
	res, err := s.Remote.Run(ctx, cmdSudoProbe, nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return false, "The login user cannot use sudo without a password. Allow it with a line like `NOPASSWD: ALL` in a file below /etc/sudoers.d, or log in as root.", nil
	}
	return true, "The login user can use sudo without a password.", nil
}

func osStep(ctx context.Context, s *Session) (bool, string, error) {
	res, err := s.Remote.Run(ctx, cmdOSRelease, nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return false, "/etc/os-release cannot be read. Only Debian 12 and 13 and Ubuntu 22.04, 24.04 and 26.04 are supported.", nil
	}
	rel := parseOSRelease(res.Stdout)
	name := strings.TrimSpace(rel["PRETTY_NAME"])
	if name == "" {
		name = rel["ID"] + " " + rel["VERSION_ID"]
	}
	switch rel["ID"] {
	case "debian":
		if rel["VERSION_ID"] == "12" || rel["VERSION_ID"] == "13" {
			return true, name + " is supported.", nil
		}
	case "ubuntu":
		if v := rel["VERSION_ID"]; v == "22.04" || v == "24.04" || v == "26.04" {
			return true, name + " is supported.", nil
		}
	}
	return false, name + " is not supported. Use Debian 12 or 13, or Ubuntu 22.04, 24.04 or 26.04.", nil
}

func parseOSRelease(s string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		out[k] = strings.Trim(v, `"'`)
	}
	return out
}

func arch(ctx context.Context, s *Session) (bool, string, error) {
	res, err := s.Remote.Run(ctx, cmdArch, nil)
	if err != nil {
		return false, "", err
	}
	m := strings.TrimSpace(res.Stdout)
	if res.ExitCode == 0 && (m == "x86_64" || m == "aarch64") {
		return true, "The architecture is " + m + ".", nil
	}
	if m == "" {
		m = "unknown"
	}
	return false, "The architecture " + m + " is not supported. Use x86_64 or aarch64.", nil
}

func systemd(ctx context.Context, s *Session) (bool, string, error) {
	res, err := s.Remote.Run(ctx, cmdInit, nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "systemd" {
		return true, "systemd is the init system.", nil
	}
	return false, "systemd is not the init system (PID 1). The runner runs as a systemd service. Use a host with systemd, not a container.", nil
}

func disk(ctx context.Context, s *Session) (bool, string, error) {
	res, err := s.Remote.Run(ctx, cmdDisk, nil)
	if err != nil {
		return false, "", err
	}
	free, ok := parseFreeKiB(res.Stdout)
	if res.ExitCode != 0 || !ok {
		return false, "The free space of /var/lib cannot be read.", nil
	}
	gib := float64(free) / (1024 * 1024)
	if free < MinFreeKiB {
		return false, fmt.Sprintf("Only %.1f GiB are free on /var/lib. At least 10 GiB are needed: free space or add a disk.", gib), nil
	}
	return true, fmt.Sprintf("%.1f GiB are free on /var/lib.", gib), nil
}

// parseFreeKiB reads the available column of the last line of df -P.
func parseFreeKiB(out string) (int64, bool) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0, false
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 4 {
		return 0, false
	}
	n, err := strconv.ParseInt(f[3], 10, 64)
	return n, err == nil && n >= 0
}

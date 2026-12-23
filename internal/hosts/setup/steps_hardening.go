// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// The files of the hardening. They are not below configDir: a removal of the runner keeps them.
const (
	aptSecurityPath  = "/etc/apt/apt.conf.d/52windkraft-unattended-upgrades"
	firewallPath     = "/etc/windkraft-firewall.nft"
	firewallUnitPath = "/etc/systemd/system/windkraft-firewall.service"
	sshdPath         = "/etc/ssh/sshd_config.d/00-windkraft.conf"
	// undoDir holds what a guarded change replaces. A reboot clears it.
	undoDir = "/run/windkraft-undo"
)

const (
	// undoAfterSeconds is when the host undoes a change that was not confirmed.
	undoAfterSeconds = 120
	// undoTimeout is how long the undo may take after the operation itself has ended.
	undoTimeout = 30 * time.Second

	sshdBinary = "/usr/sbin/sshd"
	// sshdRun makes the directory sshd wants, which is missing while its service never ran.
	sshdRun = "mkdir -p /run/sshd && " + sshdBinary
)

// --- the lockout guard ---

// guarded changes a file that decides who can reach the host, so that a mistake cannot lock anyone
// out. It first starts a timer on the host that undoes the change, then applies, then opens a second
// connection. Only when that works, the timer is stopped and the change stays. The timer covers a
// lost connection and a server that stops.
//
// after is the shell command that makes the host use the file as it is again, and absent the one
// that does so when there was no file before.
func (st *state) guarded(ctx context.Context, name, file, after, absent string, apply func(context.Context) error) error {
	backup := undoDir + "/" + name
	if _, err := st.h.run(ctx, "save "+file, fmt.Sprintf("install -d -m 0700 %[1]s && rm -f %[2]s && if [ -e %[3]s ]; then cp -p %[3]s %[2]s; fi", undoDir, backup, file)); err != nil {
		return err
	}
	undo := fmt.Sprintf("if [ -e %[1]s ]; then cp -p %[1]s %[2]s; %[3]s; else rm -f %[2]s; %[4]s; fi", backup, file, after, absent)
	unit := "windkraft-undo-" + name
	if _, err := st.h.run(ctx, "start the timer that undoes the change", fmt.Sprintf(
		"systemctl stop %[1]s.timer %[1]s.service 2>/dev/null; systemctl reset-failed %[1]s.timer %[1]s.service 2>/dev/null; systemd-run --quiet --collect --unit=%[1]s --on-active=%[2]d --timer-property=AccuracySec=1s /bin/sh -c %[3]s",
		unit, undoAfterSeconds, ops.Quote(undo))); err != nil {
		return err
	}
	err := apply(ctx)
	if err == nil {
		err = st.reconnect(ctx)
	}
	stop := "systemctl stop " + unit + ".timer"
	if err == nil {
		if _, err := st.h.run(ctx, "stop the timer, so the host keeps the change", stop); err != nil {
			return fmt.Errorf("%w. The host undoes the change within two minutes", err)
		}
		return nil
	}
	// Undo at once, also when the operation was stopped. When this fails, the timer still does it.
	undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	if _, undoErr := st.h.run(undoCtx, "undo the change", undo); undoErr != nil {
		return fmt.Errorf("%w. The host undoes the change within two minutes", err)
	}
	// A timer that cannot be stopped only undoes again.
	_, _ = st.h.sudo(undoCtx, stop, nil)
	return fmt.Errorf("%w. The change was undone", err)
}

// reconnectConfig is how long the second connection is tried. All of it stays well below
// undoAfterSeconds.
type reconnectConfig struct {
	// settle is the wait before the first try, pause the one between two tries.
	settle, pause time.Duration
	// limit ends the tries, attempt bounds each of them.
	limit, attempt time.Duration
}

// sshd closes its port for a moment while it reloads, and a connection made at once can still
// reach the sshd from before the reload.
var defaultReconnect = reconnectConfig{settle: time.Second, pause: time.Second, limit: 30 * time.Second, attempt: 10 * time.Second}

// reconnect opens a second connection with the target of the operation. It tries again until the
// limit and returns the last failure.
func (st *state) reconnect(ctx context.Context) error {
	cfg := st.s.reconnect
	ctx, cancel := context.WithTimeout(ctx, cfg.limit)
	defer cancel()
	err := errors.New("a new connection to the host was not tried")
	for wait := cfg.settle; ; wait = cfg.pause {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		if err = st.target.Prove(ctx, cfg.attempt); err == nil {
			return nil
		}
	}
}

// --- security updates ---

// aptSecurity is our apt file. It clears the origins of the distribution, which are wider than
// its security updates.
func (st *state) aptSecurity() []byte {
	origins := []string{
		"origin=Debian,codename=${distro_codename},label=Debian-Security",
		"origin=Debian,codename=${distro_codename}-security,label=Debian-Security",
	}
	if st.osID == "ubuntu" {
		origins = []string{
			"origin=Ubuntu,archive=${distro_codename}-security",
			"origin=UbuntuESMApps,archive=${distro_codename}-apps-security",
			"origin=UbuntuESM,archive=${distro_codename}-infra-security",
		}
	}
	var b strings.Builder
	b.WriteString("// Written by the setup of windkraft: security updates every day, no automatic reboot.\n")
	b.WriteString("APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n")
	b.WriteString("#clear Unattended-Upgrade::Origins-Pattern;\n#clear Unattended-Upgrade::Allowed-Origins;\n")
	b.WriteString("Unattended-Upgrade::Origins-Pattern {\n")
	for _, o := range origins {
		fmt.Fprintf(&b, "  \"%s\";\n", o)
	}
	b.WriteString("};\nUnattended-Upgrade::Automatic-Reboot \"false\";\n")
	return []byte(b.String())
}

const aptTimers = "apt-daily.timer apt-daily-upgrade.timer"

// installed reports whether a package is installed.
func (st *state) installed(ctx context.Context, name string) (bool, error) {
	res, err := st.h.sudo(ctx, "dpkg-query -W -f='${db:Status-Abbrev}' "+name+" 2>/dev/null; true", nil)
	if err != nil {
		return false, err
	}
	return strings.HasPrefix(res.Stdout, "ii"), nil
}

// enabledAll reports whether systemd has every unit enabled.
func (st *state) enabledAll(ctx context.Context, units string) (bool, error) {
	res, err := st.h.sudo(ctx, "systemctl is-enabled "+units+" 2>&1; true", nil)
	if err != nil {
		return false, err
	}
	got := strings.Fields(res.Stdout)
	return len(got) == len(strings.Fields(units)) && !slices.ContainsFunc(got, func(s string) bool { return s != "enabled" }), nil
}

func (st *state) updatesCheck(ctx context.Context) (bool, string, error) {
	if err := st.probe(ctx); err != nil {
		return false, "", err
	}
	in, err := st.installed(ctx, "unattended-upgrades")
	if err != nil {
		return false, "", err
	}
	sums, err := st.h.fileSums(ctx, aptSecurityPath)
	if err != nil {
		return false, "", err
	}
	timers, err := st.enabledAll(ctx, aptTimers)
	if err != nil {
		return false, "", err
	}
	if !in || sums[aptSecurityPath] != sum(st.aptSecurity()) || !timers {
		return false, "Automatic security updates are not set up.", nil
	}
	msg := "Security updates are installed every day, without an automatic reboot (already done)."
	res, err := st.h.sudo(ctx, "test -e /var/run/reboot-required", nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode == 0 {
		msg += " A reboot is pending: restart the host when no run is active."
	}
	return true, msg, nil
}

func (st *state) updatesApply(ctx context.Context) error {
	if err := st.probe(ctx); err != nil {
		return err
	}
	if _, err := st.h.run(ctx, "install unattended-upgrades", aptGet+"install -y -qq --no-install-recommends unattended-upgrades"); err != nil {
		return err
	}
	if err := st.h.writeFile(ctx, aptSecurityPath, "0644", "root", "root", st.aptSecurity()); err != nil {
		return err
	}
	_, err := st.h.run(ctx, "enable the timers of apt", "systemctl enable --now "+aptTimers)
	return err
}

// --- firewall ---

const firewallUnit = `[Unit]
Description=windkraft firewall
DefaultDependencies=no
Wants=network-pre.target
Before=network-pre.target shutdown.target
After=local-fs.target nftables.service
Conflicts=shutdown.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/windkraft-firewall.nft
ExecStop=/usr/sbin/nft delete table inet windkraft

[Install]
WantedBy=sysinit.target
`

const firewallLoaded = "/usr/sbin/nft list table inet windkraft >/dev/null 2>&1"

// local says that the steps run on the machine itself: windkraft has no SSH key on it.
func (st *state) local() bool {
	return st.target.OwnKey == nil && st.target.Connect == nil && st.target.Prove != nil
}

func (st *state) hasSSHD(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "test -x "+sshdBinary, nil)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

// msgNotInWSL is what the firewall and the SSH step say in WSL.
const msgNotInWSL = "Not changed in WSL: Windows decides who reaches this distribution."

// firewallRules is the table of windkraft. Other tables stay as they are, and outgoing traffic is
// free. The first two lines let the file replace the table of an earlier load.
func firewallRules(ports []int) []byte {
	list := make([]string, len(ports))
	for i, p := range ports {
		list[i] = strconv.Itoa(p)
	}
	accept := ""
	if len(list) > 0 {
		accept = "		tcp dport { " + strings.Join(list, ", ") + " } accept\n"
	}
	return fmt.Appendf(nil, `#!/usr/sbin/nft -f
# Written by the setup of windkraft. A new SSH port must be added here before sshd moves to it.
table inet windkraft
delete table inet windkraft
table inet windkraft {
	chain input {
		type filter hook input priority filter; policy drop;
		ct state established,related accept
		ct state invalid drop
		iif "lo" accept
		meta l4proto { icmp, ipv6-icmp } accept
		udp sport 67 udp dport 68 accept
		udp sport 547 udp dport 546 accept
%s	}
}
`, accept)
}

// sshdSettings reads the effective settings of sshd: each keyword with all of its values.
func (st *state) sshdSettings(ctx context.Context) (map[string][]string, error) {
	res, err := st.h.run(ctx, "read the settings of sshd", sshdRun+" -T")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			k = strings.ToLower(k)
			out[k] = append(out[k], v)
		}
	}
	return out, nil
}

// sshPorts are the ports SSH must stay reachable on: the port of the running connection as the
// host sees it, which differs from the port of the host entry behind NAT, and the ports of sshd.
func (st *state) sshPorts(ctx context.Context) ([]int, error) {
	// A machine that was added with its command may have no SSH server at all.
	if st.local() {
		if installed, err := st.hasSSHD(ctx); err != nil || !installed {
			return nil, err
		}
	}
	settings, err := st.sshdSettings(ctx)
	if err != nil {
		return nil, err
	}
	// As the login user: sudo drops the variable.
	res, err := st.h.r.Run(ctx, `echo "$SSH_CONNECTION"`, nil)
	if err != nil {
		return nil, err
	}
	var found []string
	if f := strings.Fields(res.Stdout); len(f) == 4 {
		found = append(found, f[3])
	}
	found = append(found, settings["port"]...)
	if st.local() {
		// No connection of windkraft shows the port: a socket of systemd can listen on another one
		// than sshd names.
		sock, err := st.h.sudo(ctx, "systemctl show --property Listen ssh.socket 2>/dev/null; true", nil)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(sock.Stdout, "\n") {
			addr, _, _ := strings.Cut(strings.TrimPrefix(line, "Listen="), " ")
			if i := strings.LastIndexByte(addr, ':'); i >= 0 {
				found = append(found, addr[i+1:])
			}
		}
	}
	for _, a := range settings["listenaddress"] {
		if i := strings.LastIndexByte(a, ':'); i >= 0 {
			found = append(found, a[i+1:])
		}
	}
	var out []int
	for _, s := range found {
		if p, err := strconv.Atoi(s); err == nil && p > 0 && p < 65536 {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil, errors.New("the port of SSH cannot be determined, so no firewall is set up")
	}
	return out, nil
}

func portList(ports []int) string {
	list := make([]string, len(ports))
	for i, p := range ports {
		list[i] = strconv.Itoa(p)
	}
	return strings.Join(list, ", ")
}

func (st *state) firewallCheck(ctx context.Context) (bool, string, error) {
	if st.target.WSL {
		return true, msgNotInWSL, nil
	}
	ports, err := st.sshPorts(ctx)
	if err != nil {
		return false, "", err
	}
	sums, err := st.h.fileSums(ctx, firewallPath, firewallUnitPath)
	if err != nil {
		return false, "", err
	}
	enabled, err := st.enabledAll(ctx, "windkraft-firewall.service")
	if err != nil {
		return false, "", err
	}
	res, err := st.h.sudo(ctx, firewallLoaded, nil)
	if err != nil {
		return false, "", err
	}
	if sums[firewallPath] != sum(firewallRules(ports)) || sums[firewallUnitPath] != sum([]byte(firewallUnit)) || !enabled || res.ExitCode != 0 {
		return false, "The firewall of windkraft is not set up.", nil
	}
	ssh := "SSH on port " + portList(ports) + ", "
	if len(ports) == 0 {
		ssh = ""
	}
	return true, "Incoming traffic to services of the host is dropped except " + ssh + "ICMP, DHCP and answers to own connections. Forwarded traffic, such as published container ports, is not filtered (already done).", nil
}

func (st *state) firewallApply(ctx context.Context) error {
	if _, err := st.h.run(ctx, "install nftables", aptGet+"install -y -qq --no-install-recommends nftables"); err != nil {
		return err
	}
	ports, err := st.sshPorts(ctx)
	if err != nil {
		return err
	}
	load := "/usr/sbin/nft -f " + firewallPath
	err = st.guarded(ctx, "firewall", firewallPath, load, "/usr/sbin/nft delete table inet windkraft", func(ctx context.Context) error {
		if err := st.h.writeFile(ctx, firewallPath, "0644", "root", "root", firewallRules(ports)); err != nil {
			return err
		}
		if _, err := st.h.run(ctx, "check the rules", "/usr/sbin/nft -c -f "+firewallPath); err != nil {
			return err
		}
		_, err := st.h.run(ctx, "load the rules", load)
		return err
	})
	if err != nil {
		return err
	}
	// Only confirmed rules are loaded at a boot.
	if err := st.h.writeFile(ctx, firewallUnitPath, "0644", "root", "root", []byte(firewallUnit)); err != nil {
		return err
	}
	_, err = st.h.run(ctx, "enable the firewall", "systemctl daemon-reload && systemctl enable windkraft-firewall.service && systemctl restart windkraft-firewall.service")
	return err
}

// --- SSH ---

// sshPlan is what the step turns off. An empty root leaves the root login as it is.
type sshPlan struct {
	passwordsOff bool
	// root is "no" or "prohibit-password".
	root string
	// open says why nothing is turned off, for the message.
	open string
	// matchFile is a file of the settings of sshd that has a Match block.
	matchFile string
	// noWayIn says that no key of a person was found that gives a way in, or that it could not be
	// read. accounts is then what each account gave.
	noWayIn  bool
	accounts []account
}

// accessKeys says who can get in besides windkraft.
type accessKeys struct {
	// root: an account with the user ID 0 has a key. sudoer: another account that can use sudo has one.
	root, sudoer bool
	// unknown says why it cannot be determined.
	unknown string
	// accounts is what each account with a login shell gave.
	accounts []account
}

// account is what the search for keys found for one account.
type account struct {
	name string
	// skipped: root cannot log in with a key, so its files were not read.
	skipped bool
	// read is the number of keys in its files, count how many of them let a person in.
	read, count int
	// sudo is "yes" or "no", and empty when sudo was not asked or did not answer.
	sudo string
	// writable are its key files that others can write, which are not read.
	writable []string
	// keysFailed and sudoFailed say how the read of the keys or the question to sudo failed.
	keysFailed, sudoFailed string
}

func (a account) failed() bool { return a.keysFailed != "" || a.sudoFailed != "" }

func (a account) String() string {
	var parts []string
	switch {
	case a.skipped:
		parts = []string{"not looked at, root login is off"}
	case a.keysFailed != "":
		parts = []string{"keys not read, " + a.keysFailed}
	case a.read == 0:
		parts = []string{"no key"}
	default:
		noun, verb := "keys", "count"
		if a.read == 1 {
			noun = "key"
		}
		if a.count == 1 {
			verb = "counts"
		}
		parts = []string{fmt.Sprintf("%d %s", a.read, noun), fmt.Sprintf("%d %s", a.count, verb)}
	}
	switch {
	case a.sudo != "":
		parts = append(parts, "sudo "+a.sudo)
	case a.sudoFailed != "":
		parts = append(parts, "sudo not known, "+a.sudoFailed)
	}
	if len(a.writable) > 0 {
		parts = append(parts, "others can write "+strings.Join(a.writable, " and "))
	}
	return a.name + " (" + strings.Join(parts, ", ") + ")"
}

// usableKey reports whether a line of authorized_keys lets a person in who holds another key than
// own. A key that is bound to a command, an address or a time, or that gives no terminal, does not
// count: cloud images put such a key on root that only prints a notice. authority is true for a
// line that trusts a certificate authority.
func usableKey(line string, own []byte) (usable, authority bool) {
	key, _, options, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return false, false
	}
	for _, o := range options {
		name, _, _ := strings.Cut(strings.ToLower(o), "=")
		switch name {
		case "cert-authority":
			return false, true
		case "command", "from", "expiry-time", "principals", "restrict", "no-pty":
			return false, false
		}
	}
	return !bytes.Equal(key.Marshal(), own), false
}

// keyFiles are the files sshd reads the keys of an account from.
func keyFiles(patterns []string, name, home string) []string {
	var out []string
	for _, p := range patterns {
		for f := range strings.FieldsSeq(p) {
			if f == "none" {
				continue
			}
			f = strings.NewReplacer("%%", "%", "%h", home, "%u", name).Replace(f)
			if !path.IsAbs(f) {
				f = path.Join(home, f)
			}
			out = append(out, f)
		}
	}
	return out
}

// writableMarker starts the line that the key script prints for a file that others can write.
const writableMarker = "windkraft: others can write "

// keyScript prints the content of each of the key files of one account. sshd ignores keys that
// others can write, so such a file is named instead of read. A file that does not exist is
// skipped. When a file cannot be checked or read, the script ends at once with an error.
func keyScript(files []string, home string) string {
	quoted := make([]string, len(files))
	for i, file := range files {
		quoted[i] = ops.Quote(file)
	}
	return fmt.Sprintf(`for f in %s; do if [ -f "$f" ]; then w=$(find -H %s "$(dirname "$f")" "$f" -maxdepth 0 -perm /022) || exit; if [ -z "$w" ]; then cat "$f" || exit; echo; else printf '%%s%%s\n' %s "$f"; fi; fi; done`,
		strings.Join(quoted, " "), ops.Quote(home), ops.Quote(writableMarker))
}

// maxFailure is how much of the output of a failed command goes into the list of the accounts.
const maxFailure = 200

// failureText is the exit code and the end of the output of a failed command, on one line.
func (h host) failureText(res ops.Result) string {
	out := []rune(strings.Join(strings.Fields(h.output(res)), " "))
	if len(out) > maxFailure {
		out = append([]rune("…"), out[len(out)-maxFailure:]...)
	}
	if len(out) == 0 {
		return fmt.Sprintf("exit %d", res.ExitCode)
	}
	return fmt.Sprintf("exit %d: %s", res.ExitCode, string(out))
}

// readKeys adds to a what the key files of an account hold. authority is true when one of them
// trusts a certificate authority.
func (st *state) readKeys(ctx context.Context, a *account, files []string, home string, own []byte) (authority bool, err error) {
	res, err := st.h.sudo(ctx, keyScript(files, home), nil)
	if err != nil {
		return false, err
	}
	if res.ExitCode != 0 {
		// Without the standard output: it may hold keys.
		a.keysFailed = st.h.failureText(ops.Result{ExitCode: res.ExitCode, Stderr: res.Stderr})
		return false, nil
	}
	for l := range strings.SplitSeq(res.Stdout, "\n") {
		l = strings.TrimSpace(l)
		if file, ok := strings.CutPrefix(l, writableMarker); ok && slices.Contains(files, file) {
			a.writable = append(a.writable, file)
			continue
		}
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(l)); err != nil {
			continue
		}
		a.read++
		usable, ca := usableKey(l, own)
		if ca {
			return true, nil
		}
		if usable {
			a.count++
		}
	}
	return false, nil
}

// askSudo adds to a whether the account can use sudo.
func (st *state) askSudo(ctx context.Context, a *account) error {
	res, err := st.h.sudo(ctx, "LC_ALL=C sudo -n -l -U "+ops.Quote(a.name), nil)
	if err != nil {
		return err
	}
	switch {
	case res.ExitCode == 0 && strings.Contains(res.Stdout, "may run the following"):
		a.sudo = "yes"
	// Releases of sudo may differ in the exit code of this answer.
	case strings.Contains(res.Stdout+res.Stderr, "is not allowed to run sudo"):
		a.sudo = "no"
	default:
		a.sudoFailed = st.h.failureText(res)
	}
	return nil
}

// otherKeys counts the accounts with a login shell, without the runner user, that hold a key
// other than the one of windkraft. rootCounts is false while root cannot log in with a key.
func (st *state) otherKeys(ctx context.Context, settings map[string][]string, rootCounts bool) (accessKeys, error) {
	var out accessKeys
	for _, c := range []struct{ keyword, none string }{
		{"authenticationmethods", "any"},
		{"authorizedkeyscommand", "none"},
		{"trustedusercakeys", "none"},
		{"pubkeyauthentication", "yes"},
		{"allowusers", ""},
		{"denyusers", ""},
		{"allowgroups", ""},
		{"denygroups", ""},
	} {
		for _, v := range settings[c.keyword] {
			if v != c.none {
				out.unknown = "sshd sets " + c.keyword
				return out, nil
			}
		}
	}
	res, err := st.h.run(ctx, "read the accounts", "getent passwd")
	if err != nil {
		return out, err
	}
	own := st.target.OwnKey
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 7 || f[0] == runnerUser {
			continue
		}
		name, uid, home := f[0], f[2], f[5]
		// An empty shell means /bin/sh.
		switch path.Base(f[6]) {
		case "nologin", "false", "sync", "halt", "shutdown", "git-shell":
			continue
		}
		if uid == "0" && !rootCounts {
			out.accounts = append(out.accounts, account{name: name, skipped: true})
			continue
		}
		files := keyFiles(settings["authorizedkeysfile"], name, home)
		if len(files) == 0 {
			continue
		}
		a := account{name: name}
		authority, err := st.readKeys(ctx, &a, files, home, own)
		if err != nil {
			return out, err
		}
		if authority {
			out.unknown = "the account " + name + " trusts a certificate authority"
			return out, nil
		}
		// The root login user needs no sudo: any key is a way in then.
		if uid != "0" && a.read > 0 && (!st.h.r.Root() || st.local()) {
			if err := st.askSudo(ctx, &a); err != nil {
				return out, err
			}
		}
		out.accounts = append(out.accounts, a)
		switch {
		case a.count == 0:
		case uid == "0":
			out.root = true
		case (st.h.r.Root() && !st.local()) || a.sudo == "yes":
			out.sudoer = true
		}
	}
	return out, nil
}

const sshdMainConfig = "/etc/ssh/sshd_config"

// matchScript prints each file of the settings of sshd that holds a Match block: main and the
// files it includes. A relative Include is read from the folder of main, as sshd reads it from
// /etc/ssh. sshd -T shows the values outside of those blocks only, and a block can depend on the
// address a person connects from, so no question to sshd answers for every login.
func matchScript(main string) string {
	return fmt.Sprintf(`s() {
  [ -f "$1" ] && [ "$2" -lt 16 ] || return 0
  if grep -qiE '^[[:space:]]*"?match"?([[:space:]=]|$)' "$1"; then printf '%%s\n' "$1"; fi
  sed -nE 's/^[[:space:]]*"?[Ii][Nn][Cc][Ll][Uu][Dd][Ee]"?[[:space:]=]+//p' "$1" | while IFS= read -r line; do
    set -f
    for p in $line; do
      set +f
      case $p in '#'*) break ;; esac
      p=${p#\"}; p=${p%%\"}
      case $p in /*) ;; *) p=%[1]s/$p ;; esac
      for g in $p; do s "$g" $(($2 + 1)); done
      set -f
    done
    set +f
  done
}
[ -r %[2]s ] || exit 1
s %[2]s 0`, ops.Quote(path.Dir(main)), ops.Quote(main))
}

// planSSH decides what can be turned off without locking anyone out.
func (st *state) planSSH(ctx context.Context) (sshPlan, map[string][]string, error) {
	settings, err := st.sshdSettings(ctx)
	if err != nil {
		return sshPlan{}, nil, err
	}
	res, err := st.h.run(ctx, "look for Match blocks in the settings of sshd", matchScript(sshdMainConfig))
	if err != nil {
		return sshPlan{}, nil, err
	}
	if file, _, _ := strings.Cut(strings.TrimSpace(res.Stdout), "\n"); file != "" {
		return sshPlan{matchFile: file}, settings, nil
	}
	rootLogin := first(settings, "permitrootlogin")
	keys, err := st.otherKeys(ctx, settings, rootLogin != "no" && rootLogin != "forced-commands-only")
	if err != nil {
		return sshPlan{}, nil, err
	}
	switch {
	case keys.unknown != "":
		return sshPlan{open: "windkraft cannot tell who else can log in (" + keys.unknown + ")"}, settings, nil
	case st.h.r.Root() && (keys.root || keys.sudoer):
		return sshPlan{passwordsOff: true, root: "prohibit-password"}, settings, nil
	case !st.h.r.Root() && keys.sudoer:
		return sshPlan{passwordsOff: true, root: "no"}, settings, nil
	case !st.h.r.Root() && keys.root:
		return sshPlan{passwordsOff: true, root: "prohibit-password"}, settings, nil
	}
	// A failure matters only here: a key that was found is a way in whatever else failed.
	open := "windkraft found no SSH key besides its own that gives you a way in"
	if st.local() {
		open = "windkraft found no SSH key that gives you a way in"
	}
	if slices.ContainsFunc(keys.accounts, account.failed) {
		open = "windkraft cannot tell who else can log in, because reading the keys or asking sudo failed"
	}
	// A service on the machine logs in with no key, so none of them is left out.
	return sshPlan{open: open, noWayIn: !st.local(), accounts: keys.accounts}, settings, nil
}

func first(settings map[string][]string, key string) string {
	if v := settings[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (p sshPlan) content() []byte {
	return fmt.Appendf(nil, "# Written by the setup of windkraft.\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin %s\n", p.root)
}

// overridden lists the keywords of the plan that another setting of sshd wins against.
func (p sshPlan) overridden(settings map[string][]string) []string {
	var out []string
	for _, k := range []string{"PasswordAuthentication", "KbdInteractiveAuthentication"} {
		if first(settings, strings.ToLower(k)) != "no" {
			out = append(out, k)
		}
	}
	got := first(settings, "permitrootlogin")
	// Older releases print the old name of prohibit-password.
	if got == "without-password" {
		got = "prohibit-password"
	}
	if got != p.root {
		out = append(out, "PermitRootLogin")
	}
	return out
}

// maxAccounts is how many accounts the message of the step lists.
const maxAccounts = 10

// lookedAt says what each account gave, those with a finding first.
func lookedAt(accounts []account) string {
	if len(accounts) == 0 {
		return ""
	}
	var found, rest []string
	for _, a := range accounts {
		if a.read > 0 || a.failed() || len(a.writable) > 0 {
			found = append(found, a.String())
		} else {
			rest = append(rest, a.String())
		}
	}
	list := slices.Concat(found, rest)
	if more := len(list) - maxAccounts; more > 0 {
		list = append(list[:maxAccounts], fmt.Sprintf("%d more", more))
	}
	last := len(list) - 1
	if last == 0 {
		return " It looked at " + list[0] + "."
	}
	return " It looked at " + strings.Join(list[:last], ", ") + " and " + list[last] + "."
}

// openSSH says what is still open when nothing is turned off.
func openSSH(plan sshPlan, settings map[string][]string) string {
	on := func(key string) string {
		if first(settings, key) == "no" {
			return "off"
		}
		return "on"
	}
	root := first(settings, "permitrootlogin")
	if root == "without-password" {
		root = "prohibit-password"
	}
	if plan.matchFile != "" {
		return fmt.Sprintf("Password login and root login stay as they are: %s has a Match block, which can change the settings of sshd for one user or address, so windkraft cannot tell what applies. Outside of such a block, password login is %s and PermitRootLogin is %s. To let windkraft close them, remove every Match block, then run Set up again.",
			plan.matchFile, on("passwordauthentication"), root)
	}
	own := ""
	if plan.noWayIn {
		own = " The key windkraft logs in with does not count, also when you pasted it."
	}
	return fmt.Sprintf("Password login and root login stay as they are: %s.%s Password login is %s and PermitRootLogin is %s.%s To close them, add your key to ~/.ssh/authorized_keys of root or of an account that can use sudo, then run Set up again.",
		plan.open, lookedAt(plan.accounts), on("passwordauthentication"), root, own)
}

func (st *state) sshCheck(ctx context.Context) (bool, string, error) {
	if st.target.WSL {
		return true, msgNotInWSL, nil
	}
	if st.local() {
		installed, err := st.hasSSHD(ctx)
		if err != nil {
			return false, "", err
		}
		if !installed {
			return true, "No SSH server is installed on this machine (already done).", nil
		}
	}
	plan, settings, err := st.planSSH(ctx)
	if err != nil {
		return false, "", err
	}
	if !plan.passwordsOff {
		return true, openSSH(plan, settings), nil
	}
	written, err := st.h.holds(ctx, sshdPath, plan.content())
	if err != nil {
		return false, "", err
	}
	if !written || len(plan.overridden(settings)) > 0 {
		return false, "Password login is not turned off yet.", nil
	}
	root := "Root login is off"
	if plan.root == "prohibit-password" {
		root = "Root logs in with a key only"
	}
	return true, "Password login is off. " + root + " (already done).", nil
}

func (st *state) sshApply(ctx context.Context) error {
	plan, _, err := st.planSSH(ctx)
	if err != nil || !plan.passwordsOff {
		return err
	}
	// A socket activated sshd that is not running reads its settings when it starts.
	reload := "systemctl reload-or-try-restart ssh"
	if _, err := st.h.run(ctx, "make the directory of the settings of sshd", "mkdir -p "+path.Dir(sshdPath)); err != nil {
		return err
	}
	return st.guarded(ctx, "ssh", sshdPath, reload, reload, func(ctx context.Context) error {
		if err := st.h.writeFile(ctx, sshdPath, "0644", "root", "root", plan.content()); err != nil {
			return err
		}
		if _, err := st.h.run(ctx, "check the settings of sshd", sshdRun+" -t"); err != nil {
			return err
		}
		settings, err := st.sshdSettings(ctx)
		if err != nil {
			return err
		}
		if wins := plan.overridden(settings); len(wins) > 0 {
			return st.otherSettingWins(ctx, wins)
		}
		_, err = st.h.run(ctx, "reload sshd", reload)
		return err
	})
}

// otherSettingWins names the settings that are stronger than the file of windkraft and the lines
// that may set them.
func (st *state) otherSettingWins(ctx context.Context, keywords []string) error {
	res, err := st.h.sudo(ctx, fmt.Sprintf("grep -rniE '^[[:space:]]*(%s)([[:space:]]|=)' /etc/ssh/sshd_config /etc/ssh/sshd_config.d 2>/dev/null | grep -v '^%s:'; true", strings.Join(keywords, "|"), sshdPath), nil)
	if err != nil {
		return err
	}
	where := strings.Join(strings.Split(strings.TrimSpace(res.Stdout), "\n"), "; ")
	if where == "" {
		where = "no line found: check that /etc/ssh/sshd_config includes /etc/ssh/sshd_config.d/*.conf before it sets anything"
	}
	return fmt.Errorf("another setting of sshd wins for %s (%s)", strings.Join(keywords, ", "), where)
}

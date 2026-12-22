// SPDX-License-Identifier: Elastic-2.0

// Package setuptest is a Debian host in memory for the tests of the setup. It
// understands the commands of the setup and keeps their effects.
package setuptest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
)

// Host is a Debian host in memory. It understands the commands of the setup
// and keeps their effects, so a second run finds the state of the first one.
type Host struct {
	mu    sync.Mutex
	Files map[string]File
	dirs  map[string]string
	links map[string]string
	// targets are the programs that exist and can be run.
	targets map[string]bool
	pkgs    map[string]string
	Enabled bool
	Active  bool

	// NeedReload makes systemd say that a unit changed since it read it, until the next reload.
	NeedReload bool

	UserExists bool
	Groups     string
	Sudoers    string

	Arch      string
	OSRelease string

	FailKeySum, FailKeyFpr bool
	FailDownload           string
	CheckFails             string
	// CheckOutput is what a check of the runner prints when it passes.
	CheckOutput string
	// Installed is the content of installed_plugins.json.
	Installed string
	// Marketplaces maps the name of a marketplace to the ref it is at.
	Marketplaces map[string]string
	// Symlinks maps a path to what it points to, as an agent may leave it in the home.
	Symlinks map[string]string
	// ThroughLinks lists the changes that root made on a path that is or lies behind a link.
	ThroughLinks []string
	lastRef      string
	// applied lists the commands that change the host, in order.
	applied []string
	// Hook is called with every command before the host answers it.
	Hook func(command string)
	// FailUserdel is how many calls of userdel fail before one works.
	FailUserdel int
	// Unpushed maps the ID of a task to the number of its commits that no remote has.
	Unpushed map[string]int
	// SourceConflicts are apt sources of the host that name another key file for a repository of
	// windkraft. While there is one, apt reads no source.
	SourceConflicts []string
	// Home overrides the home that passwd names for the user.
	Home string
	// FailRunuser makes the read of the work directories fail as runuser does.
	FailRunuser string
	// running is the directory of the release the service runs.
	running string
}

// File is a file of the host with the checksum of its content.
type File struct {
	sum, owner, mode, group string
	content                 []byte
}

// New returns a host without a user and without packages.
func New() *Host {
	return &Host{
		Files: map[string]File{}, Marketplaces: map[string]string{}, Symlinks: map[string]string{}, dirs: map[string]string{}, links: map[string]string{}, targets: map[string]bool{}, pkgs: map[string]string{},
		Groups: "windkraft", Arch: "x86_64",
		OSRelease: "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\nVERSION_ID=\"13\"\n",
	}
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// unwrap returns the shell command inside "sh -c '...'".
func unwrap(cmd string) string {
	for _, prefix := range []string{"sh -c '", "runuser -u windkraft -- env -C /var/lib/windkraft HOME=/var/lib/windkraft sh -c '"} {
		if rest, ok := strings.CutPrefix(cmd, prefix); ok && strings.HasSuffix(rest, "'") {
			return unwrap(strings.ReplaceAll(strings.TrimSuffix(rest, "'"), `'\''`, `'`))
		}
	}
	return cmd
}

// reWrite is the script that writes a file. Its groups are the size, the owner and the group
// (both empty as the runner user), the mode and the path.
var reWrite = regexp.MustCompile(`^set -e
t=\$\(mktemp '[^']*/\.windkraft\.XXXXXX'\)
trap 'rm -f "\$t"' EXIT
trap 'exit 1' HUP INT TERM
cat > "\$t"
\[ "\$\(wc -c < "\$t"\)" -eq (\d+) \] \|\| \{ echo 'the content did not arrive completely' >&2; exit 1; \}
(?:chown ([^\s:]+):(\S+) "\$t"
)?chmod (\d+) "\$t"
mv -fT "\$t" '(.*)'$`)

var (
	reInstallDir = regexp.MustCompile(`^install -d -m (\d+) -o (\S+) -g (\S+) (.*)$`)
	reStat       = regexp.MustCompile(`^stat -c '%n\|%a\|%U\|%G\|%F' (.*) 2>/dev/null; true$`)
	reSums       = regexp.MustCompile(`^sha256sum (.*) 2>/dev/null; true$`)
	reTest       = regexp.MustCompile(`^test -x '?([^' ]+)'? && \[ "\$\(readlink '?([^' )]+)'?\)" = '?([^' ]+)'? \]$`)
	reLn         = regexp.MustCompile(`ln -sfn '?([^' \n]+)'? '?([^' \n]+)'?\n`)
	reKeyCheck   = regexp.MustCompile(`echo ([0-9a-f]{64})"  `)
	reKeyDest    = regexp.MustCompile(`install -m 0644 -o root -g root "\$tmp" '([^']+)'`)
	reMarketAdd  = regexp.MustCompile(`claude plugin marketplace add '[^#']*#([^']*)'`)
	reAddLine    = regexp.MustCompile(`echo >> '([^']+)'; echo '([^']+)' >> `)
	reChmod      = regexp.MustCompile(`^chmod (\d+) '([^']+)' && chown (\S+):\S+ `)
	reUserDir    = regexp.MustCompile(`^if \[ -L '([^']+)' \]; then rm -f '[^']+'; fi; install -d -m (\d+) '[^']+'$`)
	reUserChmod  = regexp.MustCompile(`^chmod (\d+) '([^']+)'$`)
	rePlugin     = regexp.MustCompile(`claude plugin install '([^']+)' --scope user`)
)

func fields(s string) []string {
	var out []string
	for _, f := range strings.Fields(s) {
		out = append(out, strings.Trim(f, "'"))
	}
	return out
}

// Answer is the handler of the fake SSH host: pass it to hoststest.Host.Handle.
func (f *Host) Answer(command string, stdin []byte) hoststest.Answer {
	if f.Hook != nil {
		f.Hook(command)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := unwrap(command)
	ok := hoststest.Answer{}
	asRoot := !strings.HasPrefix(strings.TrimPrefix(command, "sh -c '"), "runuser ")
	// behindLink reports whether a path is a link or lies below one.
	behindLink := func(p string) bool {
		for l := range f.Symlinks {
			if p == l || strings.HasPrefix(p, l+"/") {
				return true
			}
		}
		return false
	}
	if asRoot {
		for _, m := range [][]string{reWrite.FindStringSubmatch(cmd), reChmod.FindStringSubmatch(cmd)} {
			if len(m) > 0 && behindLink(m[len(m)-1]) {
				f.ThroughLinks = append(f.ThroughLinks, m[len(m)-1])
			}
		}
		if m := reInstallDir.FindStringSubmatch(cmd); m != nil {
			for _, p := range fields(m[4]) {
				if behindLink(p) {
					f.ThroughLinks = append(f.ThroughLinks, p)
				}
			}
		}
	}
	mutate := func() { f.applied = append(f.applied, cmd) }
	switch {
	case strings.Contains(cmd, "apt-get indextargets"):
		if len(f.SourceConflicts) == 0 {
			return ok
		}
		return hoststest.Answer{Code: 12, Out: "E: Conflicting values set for option Signed-By regarding source https://cli.github.com/packages/ stable\n" + strings.Join(f.SourceConflicts, "\n") + "\n"}
	case reWrite.MatchString(cmd):
		m := reWrite.FindStringSubmatch(cmd)
		size, mode, path := m[1], m[4], m[5]
		if size != strconv.Itoa(len(stdin)) {
			return hoststest.Answer{Code: 1, Out: "the content did not arrive completely"}
		}
		mutate()
		owner, group := m[2], m[3]
		if !asRoot {
			owner, group = "windkraft", "windkraft"
			delete(f.Symlinks, path) // mv replaces a link and does not follow it
		}
		f.Files[path] = File{sum: hash(stdin), owner: owner, mode: mode, group: group, content: stdin}
		if strings.HasSuffix(path, "installed_plugins.json") {
			f.Installed = string(stdin)
		}
		return ok
	case cmd == "uname -m":
		return hoststest.Answer{Out: f.Arch + "\n"}
	case cmd == "cat /etc/os-release":
		return hoststest.Answer{Out: f.OSRelease}
	case cmd == "cat /proc/1/comm":
		return hoststest.Answer{Out: "systemd\n"}
	case strings.HasPrefix(cmd, "df -Pk"):
		return hoststest.Answer{Out: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 100000000 1000 20971520 5% /\n"}
	case strings.Contains(cmd, "useradd"):
		mutate()
		f.UserExists = true
		return ok
	case strings.HasPrefix(cmd, "getent passwd"):
		if !f.UserExists {
			return hoststest.Answer{Code: 2}
		}
		home := f.Home
		if home == "" {
			home = "/var/lib/windkraft"
		}
		return hoststest.Answer{Out: "windkraft:x:998:998::" + home + ":/bin/bash\n"}
	case strings.HasPrefix(cmd, "id -nG"):
		return hoststest.Answer{Out: f.Groups + "\n"}
	case strings.HasPrefix(cmd, "grep -rlsE"):
		return hoststest.Answer{Out: f.Sudoers}
	case reUserDir.MatchString(cmd):
		m := reUserDir.FindStringSubmatch(cmd)
		mutate()
		delete(f.Symlinks, m[1])
		f.dirs[m[1]] = strings.TrimPrefix(m[2], "0") + " windkraft:windkraft"
		return ok
	case reUserChmod.MatchString(cmd):
		m := reUserChmod.FindStringSubmatch(cmd)
		mutate()
		fl := f.Files[m[2]]
		fl.mode = m[1]
		f.Files[m[2]] = fl
		return ok
	case reStat.MatchString(cmd):
		var b strings.Builder
		for _, p := range fields(reStat.FindStringSubmatch(cmd)[1]) {
			if _, in := f.Symlinks[p]; in {
				fmt.Fprintf(&b, "%s|777|windkraft|windkraft|symbolic link\n", p)
			} else if _, in := f.links[p]; in {
				fmt.Fprintf(&b, "%s|777|root|root|symbolic link\n", p)
			} else if d, in := f.dirs[p]; in {
				fmt.Fprintf(&b, "%s|%s|directory\n", p, strings.ReplaceAll(strings.Replace(d, " ", "|", 1), ":", "|"))
			} else if fl, in := f.Files[p]; in {
				fmt.Fprintf(&b, "%s|%s|%s|%s|regular file\n", p, strings.TrimPrefix(fl.mode, "0"), fl.owner, fl.groupOf())
			}
		}
		return hoststest.Answer{Out: b.String()}
	case reSums.MatchString(cmd):
		var b strings.Builder
		for _, p := range fields(reSums.FindStringSubmatch(cmd)[1]) {
			if _, link := f.Symlinks[p]; link {
				continue
			}
			if fl, in := f.Files[p]; in {
				fmt.Fprintf(&b, "%s  %s\n", fl.sum, p)
			}
		}
		return hoststest.Answer{Out: b.String()}
	case reInstallDir.MatchString(cmd):
		m := reInstallDir.FindStringSubmatch(cmd)
		mutate()
		for _, p := range fields(m[4]) {
			f.dirs[p] = strings.TrimPrefix(m[1], "0") + " " + m[2] + ":" + m[3]
		}
		return ok
	case strings.Contains(cmd, "gpg --show-keys"):
		mutate()
		if f.FailKeySum {
			return hoststest.Answer{Code: 10}
		}
		if f.FailKeyFpr {
			return hoststest.Answer{Code: 11}
		}
		dest := reKeyDest.FindStringSubmatch(cmd)[1]
		f.Files[dest] = File{sum: reKeyCheck.FindStringSubmatch(cmd)[1], owner: "root", mode: "0644", group: "root"}
		return ok
	case strings.HasPrefix(cmd, "DEBIAN_FRONTEND=noninteractive apt-get install"):
		mutate()
		for _, a := range fields(cmd) {
			if strings.HasPrefix(a, "-") || strings.Contains(a, "=") && strings.HasPrefix(a, "DEBIAN") || a == "apt-get" || a == "install" {
				continue
			}
			name, ver, _ := strings.Cut(a, "=")
			if ver == "" {
				ver = "1"
			}
			f.pkgs[name] = ver
		}
		return ok
	case strings.Contains(cmd, "apt-get update"):
		mutate()
		return ok
	case strings.HasPrefix(cmd, "dpkg-query -W"):
		var b strings.Builder
		for _, n := range fields(cmd[strings.Index(cmd, "\\n' ")+4:]) {
			if n == "2>/dev/null;" || n == "true" {
				break
			}
			if v, in := f.pkgs[n]; in {
				fmt.Fprintf(&b, "%s\t%s\tii \n", n, v)
			}
		}
		return hoststest.Answer{Out: b.String()}
	case strings.Contains(cmd, "tar -xzf"):
		mutate()
		if f.FailDownload != "" && strings.Contains(cmd, f.FailDownload) {
			return hoststest.Answer{Code: 10}
		}
		for _, m := range reLn.FindAllStringSubmatch(cmd, -1) {
			f.links[m[2]] = m[1]
		}
		for _, m := range regexp.MustCompile(`install -m 0755 -o root -g root \S+ '?([^' \n]+)'?\n`).FindAllStringSubmatch(cmd, -1) {
			f.targets[m[1]] = true
		}
		return ok
	case reTest.MatchString(cmd):
		m := reTest.FindStringSubmatch(cmd)
		if f.targets[m[1]] && f.links[m[2]] == m[3] {
			return ok
		}
		return hoststest.Answer{Code: 1}
	case strings.Contains(cmd, "cat /var/lib/windkraft/.claude/plugins/installed_plugins.json"):
		return hoststest.Answer{Out: f.Installed}
	case strings.Contains(cmd, "cat /var/lib/windkraft/.claude/plugins/known_marketplaces.json"):
		var b strings.Builder
		b.WriteString("{")
		first := true
		for name, ref := range f.Marketplaces {
			if !first {
				b.WriteString(",")
			}
			first = false
			fmt.Fprintf(&b, `%q:{"source":{"source":"github","ref":%q}}`, name, ref)
		}
		b.WriteString("}")
		return hoststest.Answer{Out: b.String()}
	case strings.Contains(cmd, "claude plugin marketplace add"):
		mutate()
		if m := reMarketAdd.FindStringSubmatch(cmd); m != nil {
			f.lastRef = m[1]
		}
		return ok
	case strings.Contains(cmd, "claude plugin marketplace remove"):
		mutate()
		delete(f.Marketplaces, strings.Trim(fields(cmd[strings.Index(cmd, "remove")+6:])[0], "'"))
		return ok
	case strings.Contains(cmd, "claude plugin uninstall"):
		mutate()
		f.Installed = ""
		return ok
	case rePlugin.MatchString(cmd):
		mutate()
		id := rePlugin.FindStringSubmatch(cmd)[1]
		f.Marketplaces[id[strings.IndexByte(id, '@')+1:]] = f.lastRef
		if f.Installed == "" {
			f.Installed = fmt.Sprintf(`{"version":2,"plugins":{%q:[{"scope":"user","gitCommitSha":"abc"}]}}`, id)
		}
		return ok
	case strings.HasPrefix(cmd, "grep -q "):
		a := fields(cmd[len("grep -q "):])
		fl, in := f.Files[a[1]]
		if in && strings.Contains(string(fl.content), strings.TrimPrefix(a[0], "^")) {
			return ok
		}
		return hoststest.Answer{Code: 1}
	case strings.HasPrefix(cmd, "[ -z "):
		m := reAddLine.FindStringSubmatch(cmd)
		mutate()
		fl := f.Files[m[1]]
		fl.content = append(append([]byte(nil), fl.content...), []byte(m[2]+"\n")...)
		fl.sum = hash(fl.content)
		f.Files[m[1]] = fl
		return ok
	case strings.HasPrefix(cmd, "chmod "):
		m := reChmod.FindStringSubmatch(cmd)
		mutate()
		fl := f.Files[m[2]]
		fl.mode, fl.owner, fl.group = m[1], m[3], m[3]
		f.Files[m[2]] = fl
		return ok
	case strings.HasPrefix(cmd, "for d in /var/lib/windkraft/work/tasks/*/worktree;") && f.FailRunuser != "":
		return hoststest.Answer{Code: 1, Out: f.FailRunuser}
	case strings.HasPrefix(cmd, "for d in /var/lib/windkraft/work/tasks/*/worktree;"):
		var b strings.Builder
		for id, n := range f.Unpushed {
			fmt.Fprintf(&b, "%d /var/lib/windkraft/work/tasks/%s/worktree\n", n, id)
		}
		return hoststest.Answer{Out: b.String()}
	case strings.HasPrefix(cmd, "tr -d '\\n' < "):
		fl, in := f.Files[fields(cmd[len("tr -d '\\n' < "):])[0]]
		if !in {
			return hoststest.Answer{Code: 1}
		}
		return hoststest.Answer{Out: hash(bytes.TrimRight(fl.content, "\n")) + "  -\n"}
	case strings.HasPrefix(cmd, "cat '/etc/windkraft-runner/config.yaml'"):
		fl, in := f.Files["/etc/windkraft-runner/config.yaml"]
		if !in {
			return hoststest.Answer{Code: 1}
		}
		return hoststest.Answer{Out: string(fl.content)}
	case strings.HasPrefix(cmd, "readlink '/proc/"), strings.HasPrefix(cmd, "readlink /proc/"):
		if f.Active && f.running != "" {
			return hoststest.Answer{Out: f.running + "/windkraft-runner\n"}
		}
		return hoststest.Answer{Code: 1}
	case strings.HasPrefix(cmd, "readlink "):
		if target, in := f.links[fields(cmd[len("readlink "):])[0]]; in {
			return hoststest.Answer{Out: target + "\n"}
		}
		return hoststest.Answer{Code: 1}
	case strings.HasPrefix(cmd, "systemctl disable --now"):
		mutate()
		f.Enabled, f.Active = false, false
		return ok
	case strings.HasPrefix(cmd, "systemctl is-active windkraft-runner.service"):
		if f.Active {
			return hoststest.Answer{Out: "active\ninactive\ninactive\n"}
		}
		return hoststest.Answer{Out: "inactive\ninactive\ninactive\n"}
	case cmd == "systemctl restart windkraft-runner.service":
		mutate()
		f.Active, f.running = true, f.links["/opt/windkraft-runner/current"]
		return ok
	case strings.HasPrefix(cmd, "pkill -u windkraft;"):
		mutate()
		return ok
	case cmd == "userdel -r windkraft":
		mutate()
		if f.FailUserdel > 0 {
			f.FailUserdel--
			return hoststest.Answer{Code: 1, Out: "userdel: user windkraft is currently used by process 1"}
		}
		f.UserExists = false
		f.remove("/var/lib/windkraft")
		return ok
	case strings.HasPrefix(cmd, "rm -rf --one-file-system -- "):
		mutate()
		f.remove(fields(cmd[len("rm -rf --one-file-system -- "):])[0])
		return ok
	case strings.HasPrefix(cmd, "rm -f -- "):
		mutate()
		for _, p := range fields(cmd[len("rm -f -- "):]) {
			f.remove(p)
		}
		return ok
	case strings.Contains(cmd, "windkraft-runner check"):
		if f.CheckFails != "" {
			return hoststest.Answer{Code: 1, Out: f.CheckFails}
		}
		return hoststest.Answer{Out: f.CheckOutput}
	case cmd == "systemctl is-active windkraft-runner":
		if f.Active {
			return hoststest.Answer{Out: "active\n"}
		}
		return hoststest.Answer{Out: "inactive\n", Code: 3}
	case strings.HasPrefix(cmd, "systemctl is-enabled"):
		if f.Enabled {
			return hoststest.Answer{Out: "enabled\nenabled\nenabled\n"}
		}
		return hoststest.Answer{Out: "disabled\ndisabled\ndisabled\n", Code: 1}
	case strings.HasPrefix(cmd, "systemctl show --property NeedDaemonReload"):
		if f.NeedReload {
			return hoststest.Answer{Out: "yes\n"}
		}
		return hoststest.Answer{Out: "no\n"}
	case cmd == "systemctl daemon-reload", strings.HasPrefix(cmd, "systemctl try-restart"):
		mutate()
		if cmd == "systemctl daemon-reload" {
			f.NeedReload = false
		}
		return ok
	case strings.HasPrefix(cmd, "systemctl enable --now windkraft-runner"):
		mutate()
		f.Active, f.running = true, f.links["/opt/windkraft-runner/current"]
		return ok
	case strings.HasPrefix(cmd, "systemctl enable windkraft-runner.service"):
		mutate()
		f.Enabled = true
		return ok
	}
	return hoststest.Answer{Code: 127, Out: "unknown command: " + cmd}
}

// remove deletes a path and everything below it, as rm -rf does. A link in it is deleted, never followed.
func (f *Host) remove(path string) {
	under := func(p string) bool { return p == path || strings.HasPrefix(p, path+"/") }
	for p := range f.Files {
		if under(p) {
			delete(f.Files, p)
		}
	}
	for p := range f.dirs {
		if under(p) {
			delete(f.dirs, p)
		}
	}
	for p := range f.links {
		if under(p) {
			delete(f.links, p)
		}
	}
	for p := range f.targets {
		if under(p) {
			delete(f.targets, p)
		}
	}
	for p := range f.Symlinks {
		if under(p) {
			delete(f.Symlinks, p)
		}
	}
}

func (fl File) groupOf() string {
	if fl.group != "" {
		return fl.group
	}
	return fl.owner
}

// Applied lists the commands that changed the host, sorted.
func (f *Host) Applied() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string(nil), f.applied...)
	sort.Strings(out)
	return out
}

// Sum is the SHA-256 of the content of the file.
func (fl File) Sum() string { return fl.sum }

// SetContent puts a file on the host as a person would, owned by windkraft with mode 0600.
func (f *Host) SetContent(path, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Files[path] = File{sum: hash([]byte(content)), owner: "windkraft", mode: "0600", group: "windkraft", content: []byte(content)}
}

// Content is the content of a file on the host.
func (f *Host) Content(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.Files[path].content)
}

// Exists reports whether a file, a folder or a link is at the path.
func (f *Host) Exists(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, file := f.Files[path]
	_, dir := f.dirs[path]
	_, link := f.links[path]
	_, sym := f.Symlinks[path]
	return file || dir || link || sym
}

// Link makes a link, as a person or an installer would.
func (f *Host) Link(path, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.links[path] = target
}

// Remove deletes a path and what is below it, without a command.
func (f *Host) Remove(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remove(path)
}

// HasPackage reports whether a package is installed.
func (f *Host) HasPackage(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, in := f.pkgs[name]
	return in
}

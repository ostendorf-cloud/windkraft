// SPDX-License-Identifier: Elastic-2.0

// Package setuptest is a Debian host in memory for the tests of the setup. It
// understands the commands of the setup and keeps their effects.
package setuptest

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	PluginCheck func([]byte) hoststest.Answer
	mu          sync.Mutex
	Files       map[string]File
	dirs        map[string]string
	links       map[string]string
	// targets are the programs that exist and can be run.
	targets map[string]bool
	pkgs    map[string]string
	// held are the packages with an apt hold.
	held    map[string]bool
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
	// SmokeExit, SmokeOutput and SmokeError are how the smoke run of the agent programs ends.
	SmokeExit               int
	SmokeOutput, SmokeError string
	// FailPlugin makes the install of a plugin fail with this output.
	FailPlugin                                 string
	CodexPlugin, AgyPlugin                     bool
	NativeDisabled                             bool
	checkout, marketRevision                   string
	CodexRevision, SecondRevision, AgyRevision string
	// Installed is the content of installed_plugins.json.
	Installed string
	// Marketplaces maps the name of a marketplace to the ref it is at.
	Marketplaces map[string]string
	// MarketRepos maps the name of a marketplace to the repository it comes from.
	MarketRepos map[string]string
	// Catalogs maps the repository of a marketplace, as owner/name, to what an add of it brings.
	Catalogs map[string]Catalog
	// InstallSha is the commit an install records, "abc" when empty.
	InstallSha string
	// files of the added marketplaces, by name.
	catalogFiles map[string]string
	// Symlinks maps a path to what it points to, as an agent may leave it in the home.
	Symlinks map[string]string
	// ThroughLinks lists the changes that root made on a path that is or lies behind a link.
	ThroughLinks []string
	lastRef      string
	lastSource   string
	// marketSources maps the source of a marketplace to its name, which an install tells.
	marketSources map[string]string
	// applied lists the commands that change the host, in order.
	applied []string
	// Hook is called with every command before the host answers it.
	Hook func(command string)
	// FailUserdel is how many calls of userdel fail before one works.
	FailUserdel int
	// Unpushed maps the ID of a task to the number of its commits that no remote has.
	Unpushed map[string]int
	// WorkSaved answers windkraft-runner work-saved. Without it every task is saved.
	WorkSaved hoststest.Answer
	// SourceConflicts are apt sources of the host that name another key file for a repository of
	// windkraft. While there is one, apt reads no source.
	SourceConflicts []string
	// Home overrides the home that passwd names for the user.
	Home string
	// FailRunuser makes the read of the work directories fail as runuser does.
	FailRunuser string
	// running is the directory of the release the service runs.
	running string
	// Restarted replaces the main process of the service after a restart of it. It gets the number
	// of the read, from 0.
	Restarted func(read int) MainProcess
	// main is the process that the last read of the unit named, reads counts them since the restart.
	main      MainProcess
	reads     int
	restarted bool

	// NoSSHD says that no SSH server is installed. SSHSocket is what systemd says about the
	// socket of sshd.
	NoSSHD    bool
	SSHSocket string
	// WSLConf is the content of /etc/wsl.conf, WindowsDrives the mounted ones, one per line, and
	// WSLStale says that the file changed after the start of the distribution.
	WSLConf, WindowsDrives string
	WSLStale               bool
	// LoopbackRoute answers ip route get 127.0.0.1.
	LoopbackRoute hoststest.Answer
	// TimesyncLoad and TimesyncActive are what systemd says about systemd-timesyncd, and PTP says
	// that /dev/ptp0 exists.
	TimesyncLoad, TimesyncActive string
	PTP                          bool
	// stdin is the one of the command that is answered.
	stdin []byte

	// Sshd are the effective settings of sshd before the file of windkraft: one line per value.
	Sshd map[string][]string
	// SshdWins are keywords that another setting keeps against the file of windkraft.
	SshdWins map[string]bool
	// MatchFile is a file of the settings of sshd that has a Match block.
	MatchFile string
	// SshdTestFails makes sshd -t fail.
	SshdTestFails bool
	// Passwd is what getent passwd prints. Keys maps an authorized_keys file to its content.
	Passwd string
	Keys   map[string]string
	// SudoUsers are the accounts that can use sudo.
	SudoUsers map[string]bool
	// KeyReads replaces the answer of the key script that reads the named authorized_keys file, and
	// SudoLists that of sudo -l for the named account.
	KeyReads, SudoLists map[string]hoststest.Answer
	// OldGoCache says that the runner user has a Go build cache in its home.
	OldGoCache bool
	// RebootRequired says that an update waits for a reboot.
	RebootRequired bool
	// TableLoaded says that the table of windkraft is loaded.
	TableLoaded bool
	// UsernsRestricted is the sysctl of Ubuntu that keeps programs without an AppArmor profile
	// from making user namespaces.
	UsernsRestricted bool
	// Profiles are the AppArmor profiles the kernel has loaded.
	Profiles map[string]bool
	// StockOff says that the link which turns the stock profile of bwrap off is there.
	StockOff bool
	// ProfileLoadFails makes apparmor_parser refuse the profile of windkraft.
	ProfileLoadFails bool
	// BoxFails is what bwrap reports when a test box cannot start for a reason of the host.
	BoxFails string
	// Undo maps a timer that is running to the command it runs.
	Undo    map[string]string
	backups map[string]File
	units   map[string]bool
}

// MainProcess is the main process of the service. PID 0 is a service that waits for its next start.
type MainProcess struct {
	PID int
	Exe string
}

// Catalog is a marketplace of plugins as its repository holds it.
type Catalog struct {
	Name string
	// JSON is the content of marketplace.json. Empty means the file is missing.
	JSON string
}

// File is a file of the host with the checksum of its content.
type File struct {
	sum, owner, mode, group string
	content                 []byte
}

// New returns a host without a user and without packages.
//
//nolint:gosec // The keys are sshd settings and file names, not credentials.
func New() *Host {
	return &Host{
		Files: map[string]File{}, Marketplaces: map[string]string{}, MarketRepos: map[string]string{}, catalogFiles: map[string]string{}, marketSources: map[string]string{}, Symlinks: map[string]string{}, dirs: map[string]string{}, links: map[string]string{}, targets: map[string]bool{}, pkgs: map[string]string{}, held: map[string]bool{},
		Groups: "windkraft", Arch: "x86_64",
		TimesyncLoad: "loaded", TimesyncActive: "active", PTP: true,
		Sshd: map[string][]string{
			"port": {"22"}, "listenaddress": {"0.0.0.0:22", "[::]:22"}, "passwordauthentication": {"yes"}, "kbdinteractiveauthentication": {"no"},
			"permitrootlogin": {"without-password"}, "authorizedkeysfile": {".ssh/authorized_keys .ssh/authorized_keys2"},
			"authenticationmethods": {"any"}, "authorizedkeyscommand": {"none"}, "trustedusercakeys": {"none"}, "pubkeyauthentication": {"yes"},
		},
		SshdWins: map[string]bool{}, Passwd: "root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\n",
		Keys: map[string]string{}, KeyReads: map[string]hoststest.Answer{}, SudoLists: map[string]hoststest.Answer{}, SudoUsers: map[string]bool{}, Undo: map[string]string{}, backups: map[string]File{}, units: map[string]bool{},
		Profiles:      map[string]bool{},
		LoopbackRoute: hoststest.Answer{Out: "local 127.0.0.1 dev lo table local src 127.0.0.1 uid 0\n"},
		OSRelease:     "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\nVERSION_ID=\"13\"\n",
	}
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

var reAsUser = regexp.MustCompile(`^runuser -u '?[a-z0-9_-]+'? -- env -C \S+ HOME=\S+ sh -c '((?s).*)$`)

// unwrap returns the shell command inside "sh -c '...'".
func unwrap(cmd string) string {
	if m := reAsUser.FindStringSubmatch(cmd); m != nil {
		cmd = "sh -c '" + m[1]
	}
	for _, prefix := range []string{"sudo -n sh -c '", "sh -c '", "runuser -u windkraft -- env -C /var/lib/windkraft HOME=/var/lib/windkraft sh -c '"} {
		if rest, ok := strings.CutPrefix(cmd, prefix); ok && strings.HasSuffix(rest, "'") {
			return unwrap(strings.ReplaceAll(strings.TrimSuffix(rest, "'"), `'\''`, `'`))
		}
	}
	return cmd
}

var reSelfInstall = regexp.MustCompile(`^set -eu
install -d -m 0755 -o root -g root (\S+)
install -m 0755 -o root -g root '[^']+' (\S+)
ln -sfn \S+ (\S+)
ln -sfn \S+ /usr/local/bin/windkraft-runner$`)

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
	reTest       = regexp.MustCompile(`^((?:test -x '?[^' ]+'? && )+)\[ "\$\(readlink '?([^' )]+)'?\)" = '?([^' ]+)'? \]$`)
	reTestX      = regexp.MustCompile(`test -x '?([^' ]+)'? && `)
	reLn         = regexp.MustCompile(`ln -sfn '?([^' \n]+)'? '?([^' \n]+)'?\n`)
	reKeyCheck   = regexp.MustCompile(`echo ([0-9a-f]{64})"  `)
	reKeyDest    = regexp.MustCompile(`install -m 0644 -o root -g root "\$tmp" '([^']+)'`)
	reMarketAdd  = regexp.MustCompile(`claude plugin marketplace add '([^#']*)(?:#([^']*))?'`)
	reCatalog    = regexp.MustCompile(`^cat '/var/lib/windkraft/\.claude/plugins/marketplaces/([^/']+)/\.claude-plugin/marketplace\.json' 2>/dev/null$`)
	reAddLine    = regexp.MustCompile(`echo >> '([^']+)'; echo '([^']+)' >> `)
	reChmod      = regexp.MustCompile(`^chmod (\d+) '([^']+)' && chown (\S+):\S+ `)
	reUserDir    = regexp.MustCompile(`^if \[ -L '([^']+)' \]; then rm -f '[^']+'; fi; install -d -m (\d+) '[^']+'$`)
	reUserChmod  = regexp.MustCompile(`^chmod (\d+) '([^']+)'$`)
	rePlugin     = regexp.MustCompile(`claude plugin install '([^']+)' --scope user`)
	reBackup     = regexp.MustCompile(`^install -d -m 0700 \S+ && rm -f (\S+) && if \[ -e (\S+) \]; then cp -p `)
	reTimer      = regexp.MustCompile(`systemd-run .*--unit=(\S+) .* /bin/sh -c '(.*)'$`)
	reRestore    = regexp.MustCompile(`^if \[ -e (\S+) \]; then cp -p \S+ (\S+);`)
)

func fields(s string) []string {
	var out []string
	for _, f := range strings.Fields(s) {
		out = append(out, strings.Trim(f, "'"))
	}
	return out
}

// Answer is the handler of the fake machine: pass it to hoststest.Host.Handle.
func (f *Host) Answer(command string, stdin []byte) hoststest.Answer {
	if f.Hook != nil {
		f.Hook(command)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := unwrap(command)
	ok := hoststest.Answer{}
	asRoot := !strings.HasPrefix(strings.TrimPrefix(strings.TrimPrefix(command, "sudo -n "), "sh -c '"), "runuser ")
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
	f.stdin = stdin
	if answer, known := f.box(cmd, mutate); known {
		return answer
	}
	if answer, known := f.hardening(cmd, mutate); known {
		return answer
	}
	switch {
	case cmd == "codex plugin list --json --disable remote_plugin":
		var entries []string
		if f.CodexPlugin {
			entries = append(entries, fmt.Sprintf(`{"pluginId":"one@skills","enabled":%t,"installed":true,"version":"local"}`, !f.NativeDisabled))
		}
		if f.SecondRevision != "" {
			entries = append(entries, `{"pluginId":"two@skills","enabled":true,"installed":true,"version":"local"}`)
		}
		return hoststest.Answer{Out: `{"installed":[` + strings.Join(entries, ",") + `]}`}
	case cmd == "agy plugin list --json":
		if f.AgyPlugin {
			return hoststest.Answer{Out: fmt.Sprintf(`[{"name":"one","enabled":%t}]`, !f.NativeDisabled)}
		}
		return hoststest.Answer{Out: "[]"}
	case cmd == "codex plugin marketplace list --json":
		if f.marketRevision == "" {
			return hoststest.Answer{Out: `{"marketplaces":[]}`}
		}
		return hoststest.Answer{Out: `{"marketplaces":[{"name":"skills","root":"/var/lib/windkraft/.codex/.tmp/marketplaces/skills","marketplaceSource":{"sourceType":"git","source":"https://github.com/acme/skills.git"}}]}`}
	case cmd == "git -C '/var/lib/windkraft/.codex/.tmp/marketplaces/skills' rev-parse HEAD":
		return hoststest.Answer{Out: f.marketRevision}
	case strings.Contains(cmd, "diff -qr --no-dereference --exclude=.git "):
		// The checkout holds a link, which Codex leaves out of its cache.
		if !strings.HasPrefix(cmd, "find '/tmp/windkraft-plugin.fixture") || !strings.Contains(cmd, " -type l -delete && diff ") {
			return hoststest.Answer{Code: 1, Out: "Only in /tmp/windkraft-plugin.fixture: CLAUDE.md"}
		}
		if strings.HasSuffix(cmd, "/cache/skills/one/local'") && f.checkout == f.CodexRevision || strings.HasSuffix(cmd, "/cache/skills/two/local'") && f.checkout == f.SecondRevision {
			return ok
		}
		return hoststest.Answer{Code: 1}
	case strings.HasPrefix(cmd, "diff -qr --exclude=.git --exclude=plugin.json '/tmp/windkraft-plugin.fixture'"):
		if f.checkout != f.AgyRevision {
			return hoststest.Answer{Code: 1}
		}
		return ok
	case cmd == "mktemp -d /tmp/windkraft-plugin.XXXXXXXXXX":
		return hoststest.Answer{Out: "/tmp/windkraft-plugin.fixture"}
	case strings.HasPrefix(cmd, "git -C '/tmp/windkraft-plugin.fixture' init -q") && strings.Contains(cmd, "acme/skills.git"):
		f.checkout = strings.Repeat("a", 40)
		if strings.Contains(cmd, "'v2'") {
			f.checkout = strings.Repeat("c", 40)
		}
		return hoststest.Answer{Out: f.checkout}
	case cmd == "cat '/tmp/windkraft-plugin.fixture/.claude-plugin/marketplace.json'":
		return hoststest.Answer{Out: `{"name":"skills","plugins":[{"name":"one","source":"./"},{"name":"two","source":"./two"}]}`}
	case strings.HasPrefix(cmd, "test \"$(realpath '/tmp/windkraft-plugin.fixture')"):
		return hoststest.Answer{Out: `{"name":"one"}`}
	case strings.HasPrefix(cmd, "test \"$(realpath '/tmp/windkraft-plugin.fixture/two')"):
		return hoststest.Answer{Out: `{"name":"two"}`}
	case cmd == "rm -rf -- '/tmp/windkraft-plugin.fixture'":
		return ok
	case strings.HasPrefix(cmd, "codex plugin marketplace add 'https://github.com/acme/skills.git' --ref '"):
		if f.marketRevision != "" && f.marketRevision != f.checkout {
			return hoststest.Answer{Code: 1, Out: "marketplace 'skills' is already added from a different source"}
		}
		f.marketRevision = f.checkout
		mutate()
		return ok
	case cmd == "codex plugin marketplace remove 'skills'":
		mutate()
		f.marketRevision = ""
		return ok
	case cmd == "codex plugin add 'two@skills'":
		if f.FailPlugin != "" {
			return hoststest.Answer{Code: 1, Out: f.FailPlugin}
		}
		mutate()
		f.SecondRevision = f.marketRevision
		return ok
	case cmd == "codex plugin add 'one@skills'", cmd == "codex plugin remove 'one@skills'":
		mutate()
		f.CodexRevision = f.marketRevision
		f.CodexPlugin = strings.Contains(cmd, " add ")
		return ok
	case cmd == "agy plugin install '/tmp/windkraft-plugin.fixture'", cmd == "agy plugin uninstall 'one'":
		mutate()
		if f.FailPlugin != "" && strings.Contains(cmd, " install ") {
			return hoststest.Answer{Code: 1, Out: f.FailPlugin}
		}
		f.AgyRevision = f.checkout
		f.AgyPlugin = strings.Contains(cmd, " install ")
		return ok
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
	case strings.HasPrefix(cmd, "cmp -s - "):
		file, in := f.Files[strings.Trim(strings.TrimPrefix(cmd, "cmp -s - "), "'")]
		if !in || !bytes.Equal(file.content, stdin) {
			return hoststest.Answer{Code: 1}
		}
		return ok
	// Only as the runner user: the agents may change what is in its home.
	case !asRoot && cmd == "test -d /var/lib/windkraft/.cache/go-build":
		if !f.OldGoCache {
			return hoststest.Answer{Code: 1}
		}
		return ok
	case !asRoot && cmd == "rm -rf -- /var/lib/windkraft/.cache/go-build":
		mutate()
		f.OldGoCache = false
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
	case strings.HasPrefix(cmd, "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install"):
		mutate()
		for _, a := range fields(cmd) {
			if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "DPkg::") || strings.HasPrefix(a, "DEBIAN") || a == "apt-get" || a == "install" {
				continue
			}
			name, ver, _ := strings.Cut(a, "=")
			if ver == "" {
				ver = "1"
			}
			if f.held[name] && f.pkgs[name] != ver {
				if !strings.Contains(cmd, " --allow-change-held-packages ") {
					return hoststest.Answer{Code: 100}
				}
				// A changed package loses its hold here, so that a test sees the setup set it again.
				delete(f.held, name)
			}
			f.pkgs[name] = ver
		}
		return ok
	case strings.HasPrefix(cmd, "apt-mark hold "):
		mutate()
		name := strings.TrimPrefix(cmd, "apt-mark hold ")
		if _, in := f.pkgs[name]; !in {
			return hoststest.Answer{Code: 100}
		}
		f.held[name] = true
		return ok
	case strings.Contains(cmd, "Timeout=300 update"):
		mutate()
		return ok
	case strings.HasPrefix(cmd, "dpkg-query -W"):
		var b strings.Builder
		for _, n := range fields(cmd[strings.Index(cmd, "\\n' ")+4:]) {
			if n == "2>/dev/null;" || n == "true" {
				break
			}
			if v, in := f.pkgs[n]; in {
				fmt.Fprintf(&b, "%s\t%s\t%s \n", n, v, f.state(n))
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
		for _, x := range reTestX.FindAllStringSubmatch(m[1], -1) {
			if !f.targets[x[1]] {
				return hoststest.Answer{Code: 1}
			}
		}
		if f.links[m[2]] != m[3] {
			return hoststest.Answer{Code: 1}
		}
		return ok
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
			fmt.Fprintf(&b, `%q:{"source":{"source":"github","repo":%q,"ref":%q},"installLocation":%q}`, name, f.MarketRepos[name], ref, "/var/lib/windkraft/.claude/plugins/marketplaces/"+name)
		}
		b.WriteString("}")
		return hoststest.Answer{Out: b.String()}
	case reCatalog.MatchString(cmd):
		content := f.catalogFiles[reCatalog.FindStringSubmatch(cmd)[1]]
		if content == "" {
			return hoststest.Answer{Code: 1}
		}
		return hoststest.Answer{Out: content}
	case strings.Contains(cmd, "claude plugin marketplace add"):
		source, ref := "", ""
		if m := reMarketAdd.FindStringSubmatch(cmd); m != nil {
			source, ref = m[1], m[2]
		}
		name := cmp.Or(f.marketSources[source], f.Catalogs[source].Name)
		if name == "" {
			// The real program reads the name from the repository. The tests name both alike.
			name = strings.ToLower(source[strings.LastIndexByte(source, '/')+1:])
		}
		if have, known := f.Marketplaces[name]; known && (have != ref || !strings.EqualFold(f.MarketRepos[name], source)) {
			return hoststest.Answer{Code: 1, Out: fmt.Sprintf("Failed to add marketplace: Cannot add marketplace %q: its source doesn't match its extraKnownMarketplaces entry", name)}
		}
		mutate()
		f.lastSource, f.lastRef = source, ref
		if c, known := f.Catalogs[source]; known {
			f.Marketplaces[c.Name], f.MarketRepos[c.Name], f.catalogFiles[c.Name] = ref, source, c.JSON
		}
		return ok
	case strings.Contains(cmd, "claude plugin marketplace remove"):
		name := fields(cmd[strings.Index(cmd, "remove")+6:])[0]
		if _, known := f.Marketplaces[name]; !known {
			return hoststest.Answer{Code: 1, Out: fmt.Sprintf("Failed to remove marketplace: Marketplace '%s' not found", name)}
		}
		mutate()
		delete(f.Marketplaces, name)
		// Claude Code uninstalls every plugin of a marketplace with it.
		f.editInstalled(func(p map[string]json.RawMessage) {
			for id := range p {
				if strings.HasSuffix(id, "@"+name) {
					delete(p, id)
				}
			}
		})
		return ok
	case strings.Contains(cmd, "claude plugin uninstall"):
		id := fields(cmd[strings.Index(cmd, "uninstall")+9:])[0]
		found := false
		f.editInstalled(func(p map[string]json.RawMessage) {
			_, found = p[id]
			delete(p, id)
		})
		if !found {
			return hoststest.Answer{Code: 1, Out: fmt.Sprintf("Failed to uninstall plugin %q: Plugin %q not found in installed plugins", id, id)}
		}
		mutate()
		return ok
	case rePlugin.MatchString(cmd):
		id := rePlugin.FindStringSubmatch(cmd)[1]
		// The add before it worked, also when the install fails.
		name := id[strings.IndexByte(id, '@')+1:]
		f.Marketplaces[name], f.marketSources[f.lastSource] = f.lastRef, name
		f.MarketRepos[name] = f.lastSource
		if f.FailPlugin != "" {
			return hoststest.Answer{Code: 1, Out: f.FailPlugin}
		}
		mutate()
		f.editInstalled(func(p map[string]json.RawMessage) {
			if _, in := p[id]; !in {
				p[id] = json.RawMessage(fmt.Sprintf(`[{"scope":"user","version":"1.2.3","lastUpdated":"2026-01-02T03:04:05.678Z","gitCommitSha":%q}]`, cmp.Or(f.InstallSha, "abc")))
			}
		})
		return ok
	case strings.HasPrefix(cmd, "for k in user.name user.email user.signingkey;"):
		if !f.UserExists {
			return hoststest.Answer{Code: 1}
		}
		var b strings.Builder
		for _, k := range [][2]string{{"user.name", "user-name"}, {"user.email", "user-email"}, {"user.signingkey", "signing"}} {
			if _, in := f.Files["/var/lib/windkraft/.config/git/windkraft/"+k[1]]; !in {
				b.WriteString(k[0] + "\n")
			}
		}
		if _, in := f.Files["/var/lib/windkraft/.config/gh/hosts.yml"]; !in {
			b.WriteString("GitHub token\n")
		}
		return hoststest.Answer{Out: b.String()}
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
	case strings.HasPrefix(cmd, "cat /etc/windkraft-runner/claude.env "):
		var b strings.Builder
		for _, p := range fields(strings.TrimSuffix(cmd[len("cat "):], " 2>/dev/null; true")) {
			b.Write(f.Files[p].content)
		}
		return hoststest.Answer{Out: b.String()}
	case strings.HasPrefix(cmd, "cat '/etc/windkraft-runner/config.yaml'"):
		fl, in := f.Files["/etc/windkraft-runner/config.yaml"]
		if !in {
			return hoststest.Answer{Code: 1}
		}
		return hoststest.Answer{Out: string(fl.content[:min(len(fl.content), 1<<20)])}
	case strings.HasPrefix(cmd, "systemctl show --property MainPID,"):
		f.main = MainProcess{}
		if f.Active && f.running != "" {
			f.main = MainProcess{PID: 100, Exe: f.running + "/windkraft-runner"}
		}
		if f.restarted && f.Restarted != nil {
			f.main = f.Restarted(f.reads)
			f.reads++
		}
		unit := "ActiveState=active\nSubState=running\nResult=success\nExecMainStatus=0\nNRestarts=0\n"
		if f.main.PID == 0 {
			unit = "ActiveState=activating\nSubState=auto-restart\nResult=exit-code\nExecMainStatus=1\nNRestarts=3\n"
		}
		return hoststest.Answer{Out: fmt.Sprintf("MainPID=%d\n%s", f.main.PID, unit)}
	case strings.HasPrefix(cmd, "readlink '/proc/"):
		if f.main.PID == 0 || cmd != fmt.Sprintf("readlink '/proc/%d/exe'", f.main.PID) {
			return hoststest.Answer{Code: 1}
		}
		return hoststest.Answer{Out: f.main.Exe + "\n"}
	case strings.HasPrefix(cmd, "readlink "):
		if target, in := f.links[fields(cmd[len("readlink "):])[0]]; in {
			return hoststest.Answer{Out: target + "\n"}
		}
		return hoststest.Answer{Code: 1}
	case strings.HasPrefix(cmd, "for u in "):
		// Each unit on its own: disable needs the unit file, stop does not.
		mutate()
		list, _, _ := strings.Cut(strings.TrimPrefix(cmd, "for u in "), ";")
		for _, u := range strings.Fields(list) {
			if _, in := f.Files["/etc/systemd/system/"+u]; in {
				f.disable(u)
			}
			f.stop(u)
		}
		return ok
	case strings.HasPrefix(cmd, "systemctl disable --now "):
		// Like systemd: with one missing unit nothing is disabled or stopped.
		units := strings.Fields(strings.TrimPrefix(cmd, "systemctl disable --now "))
		for _, u := range units {
			if _, in := f.Files["/etc/systemd/system/"+u]; !in {
				return hoststest.Answer{Code: 1, Out: "Failed to disable unit: Unit file " + u + " does not exist."}
			}
		}
		mutate()
		for _, u := range units {
			f.disable(u)
			f.stop(u)
		}
		return ok
	case strings.HasPrefix(cmd, "systemctl is-active windkraft-runner.service"):
		if f.Active {
			return hoststest.Answer{Out: "active\ninactive\ninactive\n"}
		}
		return hoststest.Answer{Out: "inactive\ninactive\ninactive\n"}
	case cmd == "systemctl restart windkraft-runner.service":
		mutate()
		f.restarted, f.reads = true, 0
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
	case strings.Contains(cmd, " host-service plugin-check"):
		if f.PluginCheck != nil {
			return f.PluginCheck(stdin)
		}
		return hoststest.Answer{Out: "{}"}
	case strings.Contains(cmd, "windkraft-runner work-saved --config "):
		if f.Active {
			return hoststest.Answer{Code: 1, Err: "the runner still runs"}
		}
		return f.WorkSaved
	case cmd == "systemctl show --property LoadState --property ActiveState windkraft-runner.service":
		load, active := "loaded", "inactive"
		if !f.hasRunnerUnit() {
			load = "not-found"
		}
		if f.Active {
			active = "active"
		}
		return hoststest.Answer{Out: "LoadState=" + load + "\nActiveState=" + active + "\n"}
	case cmd == "systemctl stop windkraft-runner.service":
		if !f.hasRunnerUnit() && !f.Active {
			return hoststest.Answer{Code: 5, Err: "Failed to stop windkraft-runner.service: Unit windkraft-runner.service not loaded."}
		}
		mutate()
		f.Active = false
		return ok
	case cmd == "systemctl start windkraft-runner.service":
		if !f.hasRunnerUnit() {
			return hoststest.Answer{Code: 5, Err: "Failed to start windkraft-runner.service: Unit windkraft-runner.service not found."}
		}
		mutate()
		f.Active = true
		return ok
	case strings.Contains(cmd, "windkraft-runner check --run"):
		return hoststest.Answer{Code: f.SmokeExit, Out: f.SmokeOutput, Err: f.SmokeError}
	case strings.Contains(cmd, "windkraft-runner check --config "):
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
		var out strings.Builder
		code := 0
		for _, u := range strings.Fields(strings.TrimSuffix(strings.TrimPrefix(cmd, "systemctl is-enabled "), " 2>&1; true")) {
			on := f.units[u] || (f.Enabled && u == "windkraft-runner.service")
			if on {
				out.WriteString("enabled\n")
			} else {
				out.WriteString("disabled\n")
				code = 1
			}
		}
		return hoststest.Answer{Out: out.String(), Code: code}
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
		_, timers, _ := strings.Cut(cmd, "systemctl enable --now ")
		for _, u := range strings.Fields(timers) {
			f.units[u] = true
		}
		return ok
	}
	return hoststest.Answer{Code: 127, Out: "unknown command: " + cmd}
}

// editInstalled changes the plugins of installed_plugins.json.
func (f *Host) editInstalled(edit func(map[string]json.RawMessage)) {
	file := struct {
		Version int                        `json:"version"`
		Plugins map[string]json.RawMessage `json:"plugins"`
	}{Version: 2}
	if f.Installed != "" {
		_ = json.Unmarshal([]byte(f.Installed), &file)
	}
	if file.Plugins == nil {
		file.Plugins = map[string]json.RawMessage{}
	}
	edit(file.Plugins)
	out, _ := json.Marshal(file)
	f.Installed = string(out)
}

const (
	// StockProfile is the profile of the apparmor package for bwrap.
	StockProfile = "/etc/apparmor.d/bwrap-userns-restrict"
	ownProfile   = "/etc/apparmor.d/windkraft-bwrap"
)

// box answers the commands of the box of the agents. A test box starts only when the host would
// let it: bwrap is there, no line of the hardening is in the way and AppArmor allows it.
func (f *Host) box(cmd string, mutate func()) (hoststest.Answer, bool) {
	ok := hoststest.Answer{}
	_, stock := f.Files[StockProfile]
	switch {
	case strings.Contains(cmd, "apparmor_restrict_unprivileged_userns"):
		state := "not-loaded"
		switch {
		case !f.UsernsRestricted:
			state = "not-needed"
		case stock && (!f.StockOff || f.Profiles["bwrap"]):
			state = "stock-active"
		case f.Profiles["windkraft-bwrap"]:
			state = "loaded"
		}
		return hoststest.Answer{Out: state + "\n"}, true
	case strings.HasPrefix(cmd, "set -e\nif [ -e "+StockProfile):
		mutate()
		if stock {
			f.StockOff = true
			delete(f.Profiles, "bwrap")
		}
		if f.ProfileLoadFails {
			delete(f.Files, ownProfile)
			if stock {
				f.StockOff, f.Profiles["bwrap"] = false, true
			}
			return hoststest.Answer{Code: 1, Out: "AppArmor parser error"}, true
		}
		f.Profiles["windkraft-bwrap"] = true
		return ok, true
	case strings.HasPrefix(cmd, "systemd-run ") && strings.Contains(cmd, "/usr/bin/bwrap "):
		fail := func(msg string) (hoststest.Answer, bool) { return hoststest.Answer{Code: 1, Out: msg}, true }
		switch {
		case f.pkgs["bubblewrap"] == "":
			return fail("Failed to find executable /usr/bin/bwrap: No such file or directory")
		case strings.Contains(cmd, "RestrictSUIDSGID=true"):
			return fail("bwrap: Creating new namespace failed: Function not implemented")
		case strings.Contains(cmd, "ProtectKernelTunables=true"):
			return fail("bwrap: Can't mount proc on /newroot/proc: Operation not permitted")
		case f.UsernsRestricted && !f.Profiles["windkraft-bwrap"]:
			return fail("bwrap: setting up uid map: Permission denied")
		case f.BoxFails != "":
			return fail(f.BoxFails)
		}
		return ok, true
	}
	return ok, false
}

// sshd are the effective settings: the file of windkraft wins, unless another setting does.
func (f *Host) sshd() string {
	got := map[string][]string{}
	for k, v := range f.Sshd {
		got[k] = v
	}
	if ours, in := f.Files[sshdFile]; in {
		for line := range strings.SplitSeq(string(ours.content), "\n") {
			k, v, ok := strings.Cut(line, " ")
			k = strings.ToLower(k)
			if !ok || strings.HasPrefix(k, "#") || f.SshdWins[k] {
				continue
			}
			if v == "prohibit-password" {
				v = "without-password"
			}
			got[k] = []string{v}
		}
	}
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		for _, v := range got[k] {
			fmt.Fprintf(&b, "%s %s\n", k, v)
		}
	}
	return b.String()
}

const sshdFile = "/etc/ssh/sshd_config.d/00-windkraft.conf"

// hardening answers the commands of the hardening steps.
func (f *Host) hardening(cmd string, mutate func()) (hoststest.Answer, bool) {
	ok := hoststest.Answer{}
	switch {
	case cmd == "mkdir -p /etc/ssh/sshd_config.d", strings.HasPrefix(cmd, "/usr/sbin/nft -c -f "):
		return ok, true
	case cmd == "mkdir -p /run/sshd && /usr/sbin/sshd -T":
		return hoststest.Answer{Out: f.sshd()}, true
	case cmd == "mkdir -p /run/sshd && /usr/sbin/sshd -t":
		if f.SshdTestFails {
			return hoststest.Answer{Code: 255, Out: "bad configuration"}, true
		}
		return ok, true
	case strings.HasPrefix(cmd, "s() {"):
		return hoststest.Answer{Out: f.MatchFile + "\n"}, true
	case strings.HasPrefix(cmd, "if systemctl is-enabled --quiet "):
		mutate()
		delete(f.units, "windkraft-plugins-update.timer")
		return ok, true
	case cmd == "getent passwd":
		return hoststest.Answer{Out: f.Passwd}, true
	case reSelfInstall.MatchString(cmd):
		// The service installs the runner from its own program.
		m := reSelfInstall.FindStringSubmatch(cmd)
		mutate()
		if f.FailDownload != "" && strings.Contains(cmd, f.FailDownload) {
			return hoststest.Answer{Code: 1}, true
		}
		f.targets[m[2]] = true
		f.links[m[3]] = m[1]
		f.links["/usr/local/bin/windkraft-runner"] = m[3] + "/windkraft-runner"
		return ok, true
	case cmd == "test -x /usr/sbin/sshd":
		if f.NoSSHD {
			return hoststest.Answer{Code: 1}, true
		}
		return ok, true
	case strings.HasPrefix(cmd, "systemctl show --property Listen ssh.socket"):
		return hoststest.Answer{Out: f.SSHSocket}, true
	case cmd == "systemctl show --property LoadState --property ActiveState systemd-timesyncd.service":
		// systemd prints the properties in its own order, not in the one that was asked for.
		return hoststest.Answer{Out: "ActiveState=" + f.TimesyncActive + "\nLoadState=" + f.TimesyncLoad + "\n"}, true
	case cmd == "test -e /dev/ptp0":
		if !f.PTP {
			return hoststest.Answer{Code: 1}, true
		}
		return ok, true
	case cmd == "systemctl mask --now systemd-timesyncd.service":
		mutate()
		f.TimesyncLoad, f.TimesyncActive = "masked", "inactive"
		return ok, true
	case cmd == "ip route get 127.0.0.1":
		return f.LoopbackRoute, true
	case cmd == "cat /etc/wsl.conf 2>/dev/null; true":
		return hoststest.Answer{Out: f.WSLConf}, true
	case strings.HasPrefix(cmd, "awk '$3 == \"drvfs\""):
		return hoststest.Answer{Out: f.WindowsDrives}, true
	case strings.HasPrefix(cmd, `test "$(stat -c %Y /etc/wsl.conf)"`):
		if f.WSLStale {
			return hoststest.Answer{Code: 1}, true
		}
		return ok, true
	case strings.HasPrefix(cmd, "for f in "):
		var b strings.Builder
		for _, p := range fields(cmd[len("for f in "):strings.Index(cmd, "; do ")]) {
			if a, in := f.KeyReads[p]; in {
				return a, true
			}
			if c, in := f.Keys[p]; in {
				b.WriteString(c + "\n")
			}
		}
		return hoststest.Answer{Out: b.String()}, true
	case strings.HasPrefix(cmd, "LC_ALL=C sudo -n -l -U "):
		name := strings.Trim(cmd[len("LC_ALL=C sudo -n -l -U "):], "'")
		if a, in := f.SudoLists[name]; in {
			return a, true
		}
		if f.SudoUsers[name] {
			return hoststest.Answer{Out: "User " + name + " may run the following commands on host:\n    (ALL : ALL) ALL\n"}, true
		}
		return hoststest.Answer{Out: "User " + name + " is not allowed to run sudo on host.\n"}, true
	case strings.HasPrefix(cmd, "grep -rniE "):
		return hoststest.Answer{Out: "/etc/ssh/sshd_config:12:PasswordAuthentication yes\n"}, true
	case reBackup.MatchString(cmd):
		m := reBackup.FindStringSubmatch(cmd)
		delete(f.backups, m[1])
		if fl, in := f.Files[m[2]]; in {
			f.backups[m[1]] = fl
		}
		return ok, true
	case reTimer.MatchString(cmd):
		m := reTimer.FindStringSubmatch(cmd)
		mutate()
		f.Undo[m[1]] = strings.ReplaceAll(m[2], `'\''`, `'`)
		return ok, true
	case strings.HasPrefix(cmd, "systemctl stop windkraft-undo-"):
		mutate()
		delete(f.Undo, strings.TrimSuffix(strings.TrimPrefix(cmd, "systemctl stop "), ".timer"))
		return ok, true
	case reRestore.MatchString(cmd):
		m := reRestore.FindStringSubmatch(cmd)
		mutate()
		if fl, in := f.backups[m[1]]; in {
			f.Files[m[2]] = fl
		} else {
			delete(f.Files, m[2])
			if strings.HasSuffix(m[2], ".nft") {
				f.TableLoaded = false
			}
		}
		return ok, true
	case cmd == "/usr/sbin/nft list table inet windkraft >/dev/null 2>&1":
		if f.TableLoaded {
			return ok, true
		}
		return hoststest.Answer{Code: 1}, true
	case strings.HasPrefix(cmd, "/usr/sbin/nft -f "):
		mutate()
		f.TableLoaded = true
		return ok, true
	case cmd == "systemctl reload-or-try-restart ssh":
		mutate()
		return ok, true
	case strings.HasPrefix(cmd, "systemctl daemon-reload && systemctl enable windkraft-firewall.service"):
		mutate()
		f.units["windkraft-firewall.service"] = true
		f.TableLoaded = true
		return ok, true
	case strings.HasPrefix(cmd, "systemctl enable --now apt-daily"):
		mutate()
		f.units["apt-daily.timer"], f.units["apt-daily-upgrade.timer"] = true, true
		return ok, true
	case cmd == "test -e /var/run/reboot-required":
		if f.RebootRequired {
			return ok, true
		}
		return hoststest.Answer{Code: 1}, true
	case strings.HasPrefix(cmd, "dpkg-query -W -f='${db:Status-Abbrev}' "):
		name := strings.Fields(cmd[len("dpkg-query -W -f='${db:Status-Abbrev}' "):])[0]
		if _, in := f.pkgs[name]; in {
			return hoststest.Answer{Out: f.state(name) + " "}, true
		}
		return ok, true
	}
	return ok, false
}

func (f *Host) hasRunnerUnit() bool {
	_, in := f.Files["/etc/systemd/system/windkraft-runner.service"]
	return in
}

func (f *Host) disable(unit string) {
	delete(f.units, unit)
	if unit == "windkraft-runner.service" {
		f.Enabled = false
	}
}

func (f *Host) stop(unit string) {
	if unit == "windkraft-runner.service" {
		f.Active = false
	}
}

// History lists the commands that changed the host, in the order they ran.
func (f *Host) History() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.applied...)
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

// Exists reports whether a file, a program, a folder or a link is at the path.
func (f *Host) Exists(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, file := f.Files[path]
	_, dir := f.dirs[path]
	_, link := f.links[path]
	_, sym := f.Symlinks[path]
	return file || dir || link || sym || f.targets[path]
}

// Install puts a package on the host, as an earlier release or a person would.
func (f *Host) Install(name, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pkgs[name] = version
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

// state is the dpkg state of an installed package. The caller holds the lock.
func (f *Host) state(name string) string {
	if f.held[name] {
		return "hi"
	}
	return "ii"
}

// Held reports whether a package has an apt hold.
func (f *Host) Held(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held[name]
}

// Unhold takes the apt hold of a package away, as on a host set up before windkraft held it.
func (f *Host) Unhold(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.held, name)
}

// Hold puts an apt hold on a package, as an operator does.
func (f *Host) Hold(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held[name] = true
}

// PackageVersion is the installed version of a package, empty when it is not installed.
func (f *Host) PackageVersion(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pkgs[name]
}

// RemovePackage takes a package off the host, without a command.
func (f *Host) RemovePackage(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pkgs, name)
}

// HasPackage reports whether a package is installed.
func (f *Host) HasPackage(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, in := f.pkgs[name]
	return in
}

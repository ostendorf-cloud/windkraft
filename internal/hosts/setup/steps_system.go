// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// Exit codes of the scripts that verify a download.
const (
	exitBadChecksum    = 10
	exitBadFingerprint = 11
	// exitSourceConflict says that apt would read no source, see sourcesProblem.
	exitSourceConflict = 12
)

// aptGet waits for the lock: unattended upgrades hold it at times.
const aptGet = "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 "

// claudePackage is the package and claudeRepository the apt repository of Claude Code.
const (
	claudePackage    = "claude-code"
	claudeRepository = "claude-code"
)

// installedState reports whether a dpkg state (db:Status-Abbrev) is one of an installed
// package: "ii", or "hi" for one that is held.
func installedState(abbrev string) bool {
	return strings.HasPrefix(abbrev, "ii") || strings.HasPrefix(abbrev, "hi")
}

// --- user ---

type wantDir struct{ path, mode, owner, group string }

func (st *state) wantDirs() []wantDir {
	dirs := []wantDir{
		{homeDir, "700", runnerUser, runnerUser},
		{workDir, "700", runnerUser, runnerUser},
		{configDir, "750", "root", runnerUser},
		{optDir, "755", "root", "root"},
	}
	if v, err := st.releaseVersion(); err == nil {
		dirs = append(dirs, wantDir{optDir + "/" + v, "755", "root", "root"})
	}
	return dirs
}

// userProblem says what is wrong with an existing user that the setup must not repair.
// It returns "" when the user is missing or fine.
func (st *state) userProblem(ctx context.Context) (exists bool, problem string, err error) {
	exists, fact, advice, err := st.userFact(ctx)
	if fact == "" || err != nil {
		return exists, "", err
	}
	return exists, fact + " " + advice, nil
}

// userFact is userProblem in two parts: what is wrong, and what a person does about it before a setup.
func (st *state) userFact(ctx context.Context) (exists bool, fact, advice string, err error) {
	res, err := st.h.sudo(ctx, "getent passwd "+runnerUser, nil)
	if err != nil {
		return false, "", "", err
	}
	if res.ExitCode != 0 {
		return false, "", "", nil
	}
	f := strings.Split(strings.TrimSpace(res.Stdout), ":")
	if len(f) < 7 || f[5] != homeDir || f[6] != "/bin/bash" {
		return true, fmt.Sprintf("The user %s exists with another home or shell.", runnerUser), fmt.Sprintf("Remove the user or give it the home %s and the shell /bin/bash, then run the setup again.", homeDir), nil
	}
	res, err = st.h.sudo(ctx, "id -nG "+runnerUser, nil)
	if err != nil {
		return true, "", "", err
	}
	if groups := strings.Fields(res.Stdout); !slices.Equal(groups, []string{runnerUser}) {
		return true, fmt.Sprintf("The user %s is in the groups %s.", runnerUser, strings.Join(groups, ", ")), "It must be in its own group only: remove the other groups, then run the setup again.", nil
	}
	res, err = st.h.sudo(ctx, `grep -rlsE '^[[:space:]]*(%?)`+runnerUser+`[[:space:]]' /etc/sudoers /etc/sudoers.d; true`, nil)
	if err != nil {
		return true, "", "", err
	}
	if strings.TrimSpace(res.Stdout) != "" {
		return true, fmt.Sprintf("The user %s has sudo rights (%s).", runnerUser, strings.Fields(res.Stdout)[0]), "Remove them: the agents run as this user, so it must have none. Then run the setup again.", nil
	}
	return true, "", "", nil
}

func (st *state) userCheck(ctx context.Context) (bool, string, error) {
	exists, problem, err := st.userProblem(ctx)
	if err != nil {
		return false, "", err
	}
	if problem != "" {
		return false, problem, nil
	}
	if !exists {
		return false, "The user " + runnerUser + " does not exist yet.", nil
	}
	dirs := st.wantDirs()
	paths := make([]string, len(dirs))
	for i, d := range dirs {
		paths[i] = d.path
	}
	got, err := st.h.fileStates(ctx, paths...)
	if err != nil {
		return false, "", err
	}
	for _, d := range dirs {
		if want := d.mode + " " + d.owner + ":" + d.group; got[d.path] != want {
			return false, fmt.Sprintf("%s is not as wanted (%s).", d.path, want), nil
		}
	}
	return true, "The user " + runnerUser + " and its directories are in place (already done).", nil
}

func (st *state) userApply(ctx context.Context) error {
	if _, problem, err := st.userProblem(ctx); err != nil {
		return err
	} else if problem != "" {
		return fmt.Errorf("%s", problem)
	}
	if _, err := st.h.run(ctx, "make the user", fmt.Sprintf("getent passwd %[1]s >/dev/null || useradd --system -m --home-dir %[2]s --shell /bin/bash --user-group %[1]s", runnerUser, homeDir)); err != nil {
		return err
	}
	for _, d := range st.wantDirs() {
		if err := st.h.ensureDir(ctx, d.path, "0"+d.mode, d.owner, d.group); err != nil {
			return err
		}
	}
	return nil
}

// --- apt repositories ---

// repositories are the apt repositories the chosen programs need.
func (st *state) repositories() []Repository {
	var out []Repository
	for _, r := range st.s.v.Repositories {
		if st.body.AddAgent != nil && r.Name != claudeRepository {
			continue
		}
		if r.Name != claudeRepository || claudeChosen(st.body.Agents) {
			out = append(out, r)
		}
	}
	return out
}

func (r Repository) sourcesPath() string {
	return "/etc/apt/sources.list.d/windkraft-" + r.Name + ".sources"
}

func (r Repository) sources() []byte {
	return fmt.Appendf(nil, "Types: deb\nURIs: %s\nSuites: %s\nComponents: %s\nSigned-By: %s\n", r.URI, r.Suite, r.Component, r.KeyPath)
}

// aptConflict is the error of apt for two sources of one repository with different key files.
// apt then reads no source at all.
const aptConflict = "Conflicting values set for option Signed-By"

// sourcesProblem says which apt sources of the host are in the way of the ones of windkraft. It
// returns "" when there is none. apt decides: it reads a copy of the source folder that holds the
// files windkraft wants, so nothing on the host changes. Another failure of apt is left to
// `apt-get update`.
func (st *state) sourcesProblem(ctx context.Context) (string, error) {
	// Without a repository nothing can be in the way, and the grep below would have no pattern.
	if len(st.repositories()) == 0 {
		return "", nil
	}
	var write, uris strings.Builder
	for _, r := range st.repositories() {
		fmt.Fprintf(&write, "printf '%%s' %s >\"$tmp\"/%s\n", ops.Quote(string(r.sources())), ops.Quote(path.Base(r.sourcesPath())))
		uris.WriteString(" -e " + ops.Quote(r.URI))
	}
	script := fmt.Sprintf(`set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for f in /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
  if [ -f "$f" ]; then cp -- "$f" "$tmp"/; fi
done
%sout=$(LC_ALL=C apt-get indextargets -o Dir::Etc::sourceparts="$tmp" 2>&1 >/dev/null) || true
case $out in *%s*) ;; *) exit 0 ;; esac
printf '%%s\n' "$out"
for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
  case $f in */windkraft-*.sources) continue ;; esac
  if [ -f "$f" ] && grep -qF%s -- "$f"; then printf '%%s\n' "$f"; fi
done
exit %d
`, write.String(), ops.Quote(aptConflict), uris.String(), exitSourceConflict)
	res, err := st.h.sudo(ctx, script, nil)
	if err != nil {
		return "", err
	}
	switch res.ExitCode {
	case 0:
		return "", nil
	case exitSourceConflict:
	default:
		return "", fmt.Errorf("look for conflicting apt sources failed (exit %d): %s", res.ExitCode, st.h.output(res))
	}
	// The script prints what apt says and then the files, which are the only lines with a path.
	var files, apt []string
	for line := range strings.SplitSeq(strings.TrimSpace(res.Stdout), "\n") {
		if strings.HasPrefix(line, "/") {
			files = append(files, line)
		} else {
			apt = append(apt, line)
		}
	}
	says := st.h.output(ops.Result{Stdout: strings.Join(apt, "\n")})
	if len(files) == 0 {
		return "Two apt sources of one repository use different key files, so apt reads no source at all. Remove one of the entries, then run the setup again. apt says: " + says, nil
	}
	return fmt.Sprintf("Another apt source for a repository of Windkraft uses a different key file, so apt would read no source at all: %s. Remove the entry (Windkraft writes its own), then run the setup again. apt says: %s", strings.Join(files, ", "), says), nil
}

// oldSources are the source files an earlier release wrote for the packages gh and mise. A key of
// these repositories that changes or expires would break `apt-get update`. The key files stay: a
// source of the person may use them.
var oldSources = []string{
	"/etc/apt/sources.list.d/windkraft-github-cli.sources",
	"/etc/apt/sources.list.d/windkraft-mise.sources",
}

// presentOldSources are the oldSources the host still has.
func (st *state) presentOldSources(ctx context.Context) ([]string, error) {
	if st.body.AddAgent != nil {
		return nil, nil
	}
	states, err := st.h.fileStates(ctx, oldSources...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range oldSources {
		if _, ok := states[p]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func (st *state) reposCheck(ctx context.Context) (bool, string, error) {
	old, err := st.presentOldSources(ctx)
	if err != nil {
		return false, "", err
	}
	if len(old) > 0 {
		return false, "Apt sources of an earlier release are still there: " + strings.Join(old, ", ") + ".", nil
	}
	var paths []string
	for _, r := range st.repositories() {
		paths = append(paths, r.KeyPath, r.sourcesPath())
	}
	if len(paths) == 0 {
		return true, "No apt repository of a third party is needed.", nil
	}
	got, err := st.h.fileSums(ctx, paths...)
	if err != nil {
		return false, "", err
	}
	var names []string
	for _, r := range st.repositories() {
		names = append(names, r.Name)
		if got[r.KeyPath] != r.KeySHA256 {
			return false, "The key of the repository " + r.Name + " is missing or not the pinned one.", nil
		}
		if got[r.sourcesPath()] != sum(r.sources()) {
			return false, "The source file of the repository " + r.Name + " is missing or differs.", nil
		}
	}
	if problem, err := st.sourcesProblem(ctx); err != nil || problem != "" {
		return false, problem, err
	}
	return true, "The apt repositories " + strings.Join(names, ", ") + " are set up with their pinned keys (already done).", nil
}

func (st *state) reposApply(ctx context.Context) error {
	// First, so that an old file is in the way of nothing below. Only a file that is there is named,
	// so a host without one stays as it is when another source stops this step.
	old, err := st.presentOldSources(ctx)
	if err != nil {
		return err
	}
	if len(old) > 0 {
		if _, err := st.h.run(ctx, "remove the apt sources of an earlier release", "rm -f -- "+strings.Join(old, " ")); err != nil {
			return err
		}
	}
	if problem, err := st.sourcesProblem(ctx); err != nil {
		return err
	} else if problem != "" {
		return fmt.Errorf("%s", problem)
	}
	if len(st.repositories()) == 0 {
		return nil
	}
	if _, err := st.h.run(ctx, "install the tools to fetch keys", aptGet+"update -qq && "+aptGet+"install -y -qq --no-install-recommends ca-certificates curl gpg"); err != nil {
		return err
	}
	if err := st.h.ensureDir(ctx, "/etc/apt/keyrings", "0755", "root", "root"); err != nil {
		return err
	}
	for _, r := range st.repositories() {
		script := fmt.Sprintf(`set -eu
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
curl -fsSL --proto '=https' --retry 3 -o "$tmp" %s
echo %s"  $tmp" | sha256sum -c - >/dev/null 2>&1 || exit %d
gpg --show-keys --with-colons "$tmp" 2>/dev/null | grep -q '^fpr:::::::::%s:' || exit %d
install -m 0644 -o root -g root "$tmp" %s
`, ops.Quote(r.KeyURL), r.KeySHA256, exitBadChecksum, r.KeyFingerprint, exitBadFingerprint, ops.Quote(r.KeyPath))
		res, err := st.h.sudo(ctx, script, nil)
		if err != nil {
			return err
		}
		switch res.ExitCode {
		case 0:
		case exitBadChecksum:
			return fmt.Errorf("the key of the repository %s does not match the pinned SHA-256 %s. Nothing was written for it", r.Name, r.KeySHA256)
		case exitBadFingerprint:
			return fmt.Errorf("the key of the repository %s does not have the pinned fingerprint %s. Nothing was written for it", r.Name, r.KeyFingerprint)
		default:
			return fmt.Errorf("download the key of the repository %s failed (exit %d): %s", r.Name, res.ExitCode, st.h.output(res))
		}
		if err := st.h.writeFile(ctx, r.sourcesPath(), "0644", "root", "root", r.sources()); err != nil {
			return err
		}
	}
	return nil
}

// --- packages ---

// wanted is a package the host must have: at an exact version, or any version.
type wanted struct{ name, version string }

func (st *state) wantedPackages() []wanted {
	var out []wanted
	for _, p := range st.s.v.Packages {
		if st.body.AddAgent != nil && p.Name != claudePackage {
			continue
		}
		if p.Name != claudePackage || claudeChosen(st.body.Agents) {
			out = append(out, wanted{p.Name, p.Version})
		}
	}
	if st.body.AddAgent != nil {
		return out
	}
	for _, n := range st.s.v.Distribution {
		out = append(out, wanted{n, ""})
	}
	for _, n := range st.s.v.ChromiumPackages(st.osID, st.osVersion) {
		out = append(out, wanted{n, ""})
	}
	return out
}

func (st *state) packagesCheck(ctx context.Context) (bool, string, error) {
	if err := st.probe(ctx); err != nil {
		return false, "", err
	}
	want := st.wantedPackages()
	names := make([]string, len(want))
	for i, w := range want {
		names[i] = w.name
	}
	res, err := st.h.sudo(ctx, `dpkg-query -W -f='${Package}\t${Version}\t${db:Status-Abbrev}\n' `+strings.Join(names, " ")+" 2>/dev/null; true", nil)
	if err != nil {
		return false, "", err
	}
	have := map[string]string{}
	held := map[string]bool{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 && installedState(f[2]) {
			have[f[0]] = f[1]
			held[f[0]] = strings.HasPrefix(f[2], "h")
		}
	}
	var missing []string
	for _, w := range want {
		if v, ok := have[w.name]; !ok || (w.version != "" && v != w.version) {
			missing = append(missing, strings.TrimSuffix(w.name+"="+w.version, "="))
		}
	}
	if len(missing) > 0 {
		return false, "Missing or at another version: " + strings.Join(missing, ", ") + ".", nil
	}
	if claudeChosen(st.body.Agents) && !held[claudePackage] {
		return false, "The package " + claudePackage + " is not held, so an upgrade by hand would move it.", nil
	}
	return true, fmt.Sprintf("%d packages are installed, the ones of third parties at their pinned version (already done).", len(want)), nil
}

func (st *state) packagesApply(ctx context.Context) error {
	if err := st.probe(ctx); err != nil {
		return err
	}
	args := make([]string, 0, 32)
	claude := false
	for _, w := range st.wantedPackages() {
		claude = claude || w.name == claudePackage
		a := w.name
		if w.version != "" {
			a += "=" + w.version
		}
		args = append(args, ops.Quote(a))
	}
	if _, err := st.h.run(ctx, "apt-get update", aptGet+"update -qq"); err != nil {
		return err
	}
	// apt refuses to change a held package with -y alone, and Claude Code is held below.
	if _, err := st.h.run(ctx, "install the packages", aptGet+"install -y --no-install-recommends --allow-downgrades --allow-change-held-packages "+strings.Join(args, " ")); err != nil {
		return err
	}
	if !claude {
		return nil
	}
	// The adapter of the runner is verified with the pinned version, so only a setup moves it.
	_, err := st.h.run(ctx, "hold Claude Code", "apt-mark hold "+claudePackage)
	return err
}

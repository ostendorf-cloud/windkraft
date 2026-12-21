// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// Exit codes of the scripts that verify a download.
const (
	exitBadChecksum    = 10
	exitBadFingerprint = 11
)

const aptEnv = "DEBIAN_FRONTEND=noninteractive "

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

func (r Repository) sourcesPath() string {
	return "/etc/apt/sources.list.d/windkraft-" + r.Name + ".sources"
}

func (r Repository) sources() []byte {
	return fmt.Appendf(nil, "Types: deb\nURIs: %s\nSuites: %s\nComponents: %s\nSigned-By: %s\n", r.URI, r.Suite, r.Component, r.KeyPath)
}

func (st *state) reposCheck(ctx context.Context) (bool, string, error) {
	var paths []string
	for _, r := range st.s.v.Repositories {
		paths = append(paths, r.KeyPath, r.sourcesPath())
	}
	got, err := st.h.fileSums(ctx, paths...)
	if err != nil {
		return false, "", err
	}
	for _, r := range st.s.v.Repositories {
		if got[r.KeyPath] != r.KeySHA256 {
			return false, "The key of the repository " + r.Name + " is missing or not the pinned one.", nil
		}
		if got[r.sourcesPath()] != sum(r.sources()) {
			return false, "The source file of the repository " + r.Name + " is missing or differs.", nil
		}
	}
	return true, "The apt repositories of Claude Code, the GitHub CLI and mise are set up with their pinned keys (already done).", nil
}

func (st *state) reposApply(ctx context.Context) error {
	if _, err := st.h.run(ctx, "install the tools to fetch keys", aptEnv+"apt-get update -qq && "+aptEnv+"apt-get install -y -qq --no-install-recommends ca-certificates curl gpg"); err != nil {
		return err
	}
	if err := st.h.ensureDir(ctx, "/etc/apt/keyrings", "0755", "root", "root"); err != nil {
		return err
	}
	for _, r := range st.s.v.Repositories {
		script := fmt.Sprintf(`set -eu
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
curl -fsSL --proto '=https' --retry 3 -o "$tmp" %s
echo %s"  $tmp" | sha256sum -c - >/dev/null 2>&1 || exit %d
gpg --show-keys --with-colons "$tmp" 2>/dev/null | grep -q '^fpr:::::::::%s:' || exit %d
install -m 0644 -o root -g root "$tmp" %s
`, hosts.Quote(r.KeyURL), r.KeySHA256, exitBadChecksum, r.KeyFingerprint, exitBadFingerprint, hosts.Quote(r.KeyPath))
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
	_, err := st.h.run(ctx, "apt-get update", aptEnv+"apt-get update -qq")
	return err
}

// --- packages ---

// wanted is a package the host must have: at an exact version, or any version.
type wanted struct{ name, version string }

func (st *state) wantedPackages() []wanted {
	var out []wanted
	for _, p := range st.s.v.Packages {
		out = append(out, wanted{p.Name, p.Version})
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
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 && strings.HasPrefix(f[2], "ii") {
			have[f[0]] = f[1]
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
	return true, fmt.Sprintf("%d packages are installed, the ones of third parties at their pinned version (already done).", len(want)), nil
}

func (st *state) packagesApply(ctx context.Context) error {
	if err := st.probe(ctx); err != nil {
		return err
	}
	args := make([]string, 0, 32)
	for _, w := range st.wantedPackages() {
		a := w.name
		if w.version != "" {
			a += "=" + w.version
		}
		args = append(args, hosts.Quote(a))
	}
	_, err := st.h.run(ctx, "install the packages", aptEnv+"apt-get install -y --no-install-recommends --allow-downgrades "+strings.Join(args, " "))
	return err
}

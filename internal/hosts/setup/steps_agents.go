// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// download is a program from its vendor that the setup unpacks: an agent program, uv, mise or gh.
type download struct {
	name string
	// home holds one folder per version.
	home string
	Agent
}

func (d download) dir() string    { return d.home + "/" + d.Version }
func (d download) target() string { return d.dir() + "/" + d.Binary }
func (d download) link() string   { return binDir + "/" + d.Binary }

// files are the names of the installed files, sorted so that the scripts are stable.
func (d download) files() []string { return slices.Sorted(maps.Keys(d.Files)) }

func (st *state) agent(name string) download {
	return download{name: name, home: agentsDir + "/" + name, Agent: st.s.v.Agents[name]}
}

func (st *state) uv() download {
	return download{name: "uv", home: optDir + "/uv", Agent: st.s.v.UV}
}

func (st *state) mise() download {
	return download{name: "mise", home: optDir + "/mise", Agent: st.s.v.Mise}
}

func (st *state) gh() download {
	return download{name: "gh", home: optDir + "/gh", Agent: st.s.v.Gh}
}

func (st *state) chosenAgents() []download {
	var out []download
	if st.body.Agents.Codex != nil && *st.body.Agents.Codex {
		out = append(out, st.agent("codex"))
	}
	if st.body.Agents.Antigravity != nil && *st.body.Agents.Antigravity {
		out = append(out, st.agent("antigravity"))
	}
	return out
}

// programInstalled reports whether every file of the program is installed at its pinned version and the program is linked.
func (st *state) programInstalled(ctx context.Context, d download) (bool, error) {
	var test strings.Builder
	for _, name := range d.files() {
		fmt.Fprintf(&test, "test -x %s && ", ops.Quote(d.dir()+"/"+name))
	}
	fmt.Fprintf(&test, `[ "$(readlink %s)" = %s ]`, ops.Quote(d.link()), ops.Quote(d.target()))
	res, err := st.h.sudo(ctx, test.String(), nil)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

// install brings one program to its pinned version and links it. A program that is
// there already stays as it is, so an update touches only what moved.
func (st *state) install(ctx context.Context, d download) error {
	if in, err := st.programInstalled(ctx, d); err != nil || in {
		return err
	}
	if err := st.probe(ctx); err != nil {
		return err
	}
	ar, ok := d.Archives[st.arch]
	if !ok {
		return fmt.Errorf("there is no pinned download of %s for the architecture %s", d.name, st.arch)
	}
	var members, installs strings.Builder
	for _, name := range d.files() {
		member := ops.Quote(path.Join(ar.Dir, d.Files[name]))
		members.WriteString(" " + member)
		fmt.Fprintf(&installs, "install -m 0755 -o root -g root \"$tmp\"/%s %s\n", member, ops.Quote(d.dir()+"/"+name))
	}
	script := fmt.Sprintf(`set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --retry 3 -o "$tmp/archive.tar.gz" %[1]s
echo %[2]s"  $tmp/archive.tar.gz" | %[3]ssum -c - >/dev/null 2>&1 || exit %[4]d
tar -xzf "$tmp/archive.tar.gz" -C "$tmp"%[5]s
install -d -m 0755 -o root -g root %[6]s %[7]s %[8]s
%[9]sln -sfn %[10]s %[11]s
`, ops.Quote(ar.URL), ar.Sum, d.Hash, exitBadChecksum, members.String(),
		ops.Quote(path.Dir(d.home)), ops.Quote(d.home), ops.Quote(d.dir()), installs.String(), ops.Quote(d.target()), ops.Quote(d.link()))
	res, err := st.h.sudo(ctx, script, nil)
	if err != nil {
		return err
	}
	switch res.ExitCode {
	case 0:
		return nil
	case exitBadChecksum:
		return fmt.Errorf("the download of %s %s does not match the pinned %s checksum. Nothing was installed", d.name, d.Version, strings.ToUpper(d.Hash))
	}
	return fmt.Errorf("install %s failed (exit %d): %s", d.name, res.ExitCode, st.h.output(res))
}

// programStep installs one program that every host gets: uv, mise or gh.
func (st *state) programStep(d download) ops.Step {
	check := func(ctx context.Context) (bool, string, error) {
		in, err := st.programInstalled(ctx, d)
		if err != nil {
			return false, "", err
		}
		if !in {
			return false, d.name + " " + d.Version + " is not installed yet.", nil
		}
		return true, d.name + " " + d.Version + " is installed, owned by root (already done).", nil
	}
	return st.step(d.name, check, func(ctx context.Context) error { return st.install(ctx, d) })
}

func (st *state) agentsCheck(ctx context.Context) (bool, string, error) {
	agents := st.chosenAgents()
	if len(agents) == 0 {
		return true, "Codex and Antigravity were not chosen.", nil
	}
	var names []string
	for _, a := range agents {
		in, err := st.programInstalled(ctx, a)
		if err != nil {
			return false, "", err
		}
		if !in {
			return false, a.name + " " + a.Version + " is not installed yet.", nil
		}
		names = append(names, a.name+" "+a.Version)
	}
	return true, strings.Join(names, " and ") + " are installed, owned by root (already done).", nil
}

func (st *state) agentsApply(ctx context.Context) error {
	for _, a := range st.chosenAgents() {
		if err := st.install(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// --- runner binary ---

// releaseBase is where the runner of a release comes from. No setting and no request changes it: only
// SetReleaseBase does, and that exists only in a build with the tag hostsetup.
var releaseBase = "https://github.com/ostendorf-cloud/windkraft/releases/download/"

// Who signs the archives of a release, beside where they come from: the release workflow of the
// project, as docs/02.guides/2.install-with-helm.md names it.
const (
	ReleaseIdentity = "https://github.com/ostendorf-cloud/windkraft/.github/workflows/release.yaml@refs/heads/main"
	ReleaseIssuer   = "https://token.actions.githubusercontent.com"
)

// ReleaseBase is where the archives of a release are downloaded from.
func ReleaseBase() string { return releaseBase }

// Release says what the script of a command installs.
func (s *Setup) Release() (cosign ops.Cosign, base, identity, issuer string) {
	cosign = ops.Cosign{Version: s.v.Cosign.Version, URL: map[string]string{}, SHA256: map[string]string{}}
	for arch, a := range s.v.Cosign.Archives {
		cosign.URL[arch], cosign.SHA256[arch] = a.URL, a.Sum
	}
	return cosign, releaseBase, ReleaseIdentity, ReleaseIssuer
}

func (st *state) binaryPaths(v string) (bin, current string) {
	return optDir + "/" + v + "/windkraft-runner", optDir + "/current"
}

// runnerLink is on the PATH of every user, so that a person can sign an account in with
// sudo -u windkraft -i windkraft-runner sign-in <program> <account>.
const runnerLink = binDir + "/windkraft-runner"

func (st *state) binaryCheck(ctx context.Context) (bool, string, error) {
	v, err := st.releaseVersion()
	if err != nil {
		return false, err.Error(), nil
	}
	bin, current := st.binaryPaths(v)
	res, err := st.h.sudo(ctx, fmt.Sprintf(`test -x %s && [ "$(readlink %s)" = %s ]`, bin, current, optDir+"/"+v), nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 {
		return false, "The runner " + v + " is not installed yet.", nil
	}
	res, err = st.h.sudo(ctx, "readlink "+ops.Quote(runnerLink), nil)
	if err != nil {
		return false, "", err
	}
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != current+"/windkraft-runner" {
		return false, "The link " + runnerLink + " is missing.", nil
	}
	return true, "The runner " + v + " is installed (already done).", nil
}

func (st *state) binaryApply(ctx context.Context) error {
	v, err := st.releaseVersion()
	if err != nil {
		return err
	}
	if self := st.s.opt.SelfProgram; self != "" {
		// The service has the version of the server, and its program was verified when it was
		// installed: the runner comes from it, without a second download.
		bin, current := st.binaryPaths(v)
		_, err := st.h.run(ctx, "install the runner", fmt.Sprintf(`set -eu
install -d -m 0755 -o root -g root %[1]s
install -m 0755 -o root -g root %[2]s %[3]s
ln -sfn %[1]s %[4]s
ln -sfn %[4]s/windkraft-runner %[5]s`, optDir+"/"+v, ops.Quote(self), bin, current, runnerLink))
		return err
	}
	if err := st.probe(ctx); err != nil {
		return err
	}
	archive := fmt.Sprintf("windkraft-runner_%s_linux_%s.tar.gz", v, st.arch)
	sums := fmt.Sprintf("windkraft-runner_%s_checksums.txt", v)
	base := releaseBase + "v" + v + "/"
	bin, current := st.binaryPaths(v)
	script := fmt.Sprintf(`set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
curl -fsSL --proto '=https' --retry 3 -O %[1]s -O %[2]s
grep " %[3]s\$" %[4]s | sha256sum -c - >/dev/null 2>&1 || exit %[5]d
tar -xzf %[3]s windkraft-runner
install -d -m 0755 -o root -g root %[6]s
install -m 0755 -o root -g root windkraft-runner %[7]s
ln -sfn %[6]s %[8]s
ln -sfn %[8]s/windkraft-runner %[9]s
`, ops.Quote(base+archive), ops.Quote(base+sums), archive, sums, exitBadChecksum, optDir+"/"+v, bin, current, runnerLink)
	res, err := st.h.sudo(ctx, script, nil)
	if err != nil {
		return err
	}
	switch res.ExitCode {
	case 0:
		return nil
	case exitBadChecksum:
		return fmt.Errorf("the archive %s does not match its line in %s. Nothing was installed", archive, sums)
	}
	return fmt.Errorf("install the runner failed (exit %d): %s", res.ExitCode, st.h.output(res))
}

// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// chosenAgent is an agent program the setup unpacks.
type chosenAgent struct {
	name string
	Agent
}

func (a chosenAgent) dir() string    { return agentsDir + "/" + a.name + "/" + a.Version }
func (a chosenAgent) target() string { return a.dir() + "/" + a.Binary }
func (a chosenAgent) link() string   { return "/usr/local/bin/" + a.Binary }

// files are the names of the installed files, sorted so that the scripts are stable.
func (a chosenAgent) files() []string { return slices.Sorted(maps.Keys(a.Files)) }

func (st *state) chosenAgents() []chosenAgent {
	var out []chosenAgent
	if st.body.Agents.Codex != nil && *st.body.Agents.Codex {
		out = append(out, chosenAgent{"codex", st.s.v.Agents["codex"]})
	}
	if st.body.Agents.Antigravity != nil && *st.body.Agents.Antigravity {
		out = append(out, chosenAgent{"antigravity", st.s.v.Agents["antigravity"]})
	}
	return out
}

// agentInstalled reports whether every file of the agent is installed at its pinned version and the program is linked.
func (st *state) agentInstalled(ctx context.Context, a chosenAgent) (bool, error) {
	var test strings.Builder
	for _, name := range a.files() {
		fmt.Fprintf(&test, "test -x %s && ", hosts.Quote(a.dir()+"/"+name))
	}
	fmt.Fprintf(&test, `[ "$(readlink %s)" = %s ]`, hosts.Quote(a.link()), hosts.Quote(a.target()))
	res, err := st.h.sudo(ctx, test.String(), nil)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

func (st *state) agentsCheck(ctx context.Context) (bool, string, error) {
	agents := st.chosenAgents()
	if len(agents) == 0 {
		return true, "Codex and Antigravity were not chosen.", nil
	}
	var names []string
	for _, a := range agents {
		in, err := st.agentInstalled(ctx, a)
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
	if err := st.probe(ctx); err != nil {
		return err
	}
	for _, a := range st.chosenAgents() {
		// An update brings one agent to a new version and leaves the others as they are.
		if in, err := st.agentInstalled(ctx, a); err != nil {
			return err
		} else if in {
			continue
		}
		ar, ok := a.Archives[st.arch]
		if !ok {
			return fmt.Errorf("there is no pinned download of %s for the architecture %s", a.name, st.arch)
		}
		var members, installs strings.Builder
		for _, name := range a.files() {
			member := hosts.Quote(a.Files[name])
			members.WriteString(" " + member)
			fmt.Fprintf(&installs, "install -m 0755 -o root -g root \"$tmp\"/%s %s\n", member, hosts.Quote(a.dir()+"/"+name))
		}
		script := fmt.Sprintf(`set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --retry 3 -o "$tmp/archive.tar.gz" %[1]s
echo %[2]s"  $tmp/archive.tar.gz" | %[3]ssum -c - >/dev/null 2>&1 || exit %[4]d
tar -xzf "$tmp/archive.tar.gz" -C "$tmp"%[5]s
install -d -m 0755 -o root -g root %[6]s %[7]s %[8]s
%[9]sln -sfn %[10]s %[11]s
`, hosts.Quote(ar.URL), ar.Sum, a.Hash, exitBadChecksum, members.String(),
			agentsDir, agentsDir+"/"+a.name, hosts.Quote(a.dir()), installs.String(), hosts.Quote(a.target()), hosts.Quote(a.link()))
		res, err := st.h.sudo(ctx, script, nil)
		if err != nil {
			return err
		}
		switch res.ExitCode {
		case 0:
		case exitBadChecksum:
			return fmt.Errorf("the download of %s %s does not match the pinned %s checksum. Nothing was installed", a.name, a.Version, strings.ToUpper(a.Hash))
		default:
			return fmt.Errorf("install %s failed (exit %d): %s", a.name, res.ExitCode, st.h.output(res))
		}
	}
	return nil
}

// --- runner binary ---

// releaseBase is where the runner of a release comes from. No setting and no request changes it: only
// SetReleaseBase does, and that exists only in a build with the tag hostsetup.
var releaseBase = "https://github.com/ostendorf-cloud/windkraft/releases/download/"

func (st *state) binaryPaths(v string) (bin, current string) {
	return optDir + "/" + v + "/windkraft-runner", optDir + "/current"
}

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
	return true, "The runner " + v + " is installed (already done).", nil
}

func (st *state) binaryApply(ctx context.Context) error {
	v, err := st.releaseVersion()
	if err != nil {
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
`, hosts.Quote(base+archive), hosts.Quote(base+sums), archive, sums, exitBadChecksum, optDir+"/"+v, bin, current)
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

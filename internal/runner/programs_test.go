// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// hostWithMise is a host whose programs come from mise: mise knows the tools it
// is told about and no other shim has an active version.
func hostWithMise(t *testing.T, active map[string]string) (home, shims string, put func(string, string)) {
	t.Helper()
	home = t.TempDir()
	put = func(path, data string) {
		full := filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o700); err != nil { //nolint:gosec // a program of the test
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\n[ \"$1\" = which ] || exit 1\ncase \"$2\" in\n"
	for name, path := range active {
		script += name + ") echo " + filepath.Join(home, path) + " ;;\n"
	}
	put("bin/mise", script+"*) exit 1 ;;\nesac\n")
	waitExecutable(t, filepath.Join(home, "bin/mise"))
	shims = filepath.Join(home, ".local/share/mise/shims")
	if err := os.MkdirAll(shims, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gh", "codex", "node"} {
		if err := os.Symlink(filepath.Join(home, "bin/mise"), filepath.Join(shims, name)); err != nil {
			t.Fatal(err)
		}
	}
	return home, shims, put
}

// waitExecutable runs a script until the system stops answering "text file
// busy": a test beside this one can fork while the script is open for writing.
func waitExecutable(t *testing.T, path string) {
	t.Helper()
	for range 50 {
		err := exec.CommandContext(t.Context(), path).Run() //nolint:gosec // the script of this test
		if !errors.Is(err, syscall.ETXTBSY) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the script stayed busy")
}

func TestAShimWithoutAnActiveVersionIsPassedOver(t *testing.T) {
	t.Parallel()
	home, shims, put := hostWithMise(t, nil)
	put("usr/gh", "#!/bin/sh\n")
	p := newHostPrograms([]string{"HOME=" + home, "PATH=" + shims + ":" + filepath.Join(home, "usr")})
	mounts, dir := p.tool(t.Context(), "gh")
	if dir != filepath.Join(home, "usr") || len(mounts) == 0 {
		t.Errorf("gh = %v in %q", mounts, dir)
	}
	if mounts, argv := p.agent(t.Context(), "codex"); mounts != nil || argv != nil {
		t.Errorf("codex = %v %v", mounts, argv)
	}
}

// What mise installed on the host runs in a box from a place of its own.
func TestAProgramOfMiseIsMountedOutsideTheCachesOfABox(t *testing.T) {
	t.Parallel()
	sandbox := boundary.New()
	if err := sandbox.Probe(t.Context()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skipf("no box on this host: %v", err)
	}
	const installs = ".local/share/mise/installs/"
	home, shims, put := hostWithMise(t, map[string]string{
		"gh":    installs + "gh/1.0.0/bin/gh",
		"codex": installs + "codex/2.0.0/bin/codex",
		"node":  installs + "node/22.0.0/bin/node",
	})
	put(installs+"gh/1.0.0/bin/gh", "#!/bin/sh\necho gh of the host\n")
	// A package of npm: a link to a script that needs node.
	put(installs+"codex/2.0.0/lib/node_modules/codex/codex.js", "#!/usr/bin/env node\n")
	if err := os.MkdirAll(filepath.Join(home, installs, "codex/2.0.0/bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/codex/codex.js", filepath.Join(home, installs, "codex/2.0.0/bin/codex")); err != nil {
		t.Fatal(err)
	}
	put(installs+"node/22.0.0/bin/node", "#!/bin/sh\necho node runs \"$@\"\n")
	env := []string{"HOME=" + home, "PATH=" + shims + ":/usr/bin:/bin"}
	b := &runBox{sandbox: sandbox}
	b.addPrograms(t.Context(), env, "codex")
	for _, m := range b.box.Mounts {
		if boundary.Below(m.Target, filepath.Join(home, ".local/share/mise")) {
			t.Errorf("mounted into the caches of the box: %+v", m)
		}
	}
	run := b.exec(env, "/tmp", time.Minute)
	for command, want := range map[string]string{"gh": "gh of the host", "codex": "node runs /run/windkraft/programs/codex/lib/node_modules/codex/codex.js --version"} {
		out, err := run(t.Context(), command, "--version")
		if err != nil || !strings.Contains(out.Stdout, want) {
			t.Errorf("%s = %q %q %v", command, out.Stdout, out.Stderr, err)
		}
	}
}

func TestACacheReachedThroughALinkIsTheSameCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	installs := filepath.Join(dir, "home/.local/share/mise/installs")
	if err := os.MkdirAll(installs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("home", filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if !newHostPrograms([]string{"HOME=" + filepath.Join(dir, "linked")}).isReserved(installs) {
		t.Error("a tool below the cache is not seen as such")
	}
}

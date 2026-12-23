// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

// A program of the host that a box needs may lie where the box has a directory
// of its own: the caches of the project. mise rebuilds its shims and reads its
// installations there, so nothing of the host is mounted below them. Such a
// program is mounted below programRoot instead.
const programRoot = "/run/windkraft"

// boxTools are programs a run calls by name. A host may keep them outside the
// system paths, for example mise in the home of the runner user.
var boxTools = []string{"mise", "gh", "git-lfs", "windkraft"}

// hostPrograms finds programs of the host and says how a box gets them.
type hostPrograms struct {
	env []string
	// reserved are the directories of a box that belong to the box.
	reserved []string
}

func newHostPrograms(env []string) hostPrograms {
	p := hostPrograms{env: env}
	for _, target := range cacheTargets(env) {
		p.reserved = append(p.reserved, target)
	}
	return p
}

func (p hostPrograms) isReserved(path string) bool {
	// A link can lead into a directory under another name.
	follow := func(path string) string {
		if target, err := filepath.EvalSymlinks(path); err == nil {
			return target
		}
		return path
	}
	for _, dir := range p.reserved {
		if boundary.Below(path, dir) || boundary.Below(follow(path), follow(dir)) {
			return true
		}
	}
	return false
}

// find is the program the host runs under name: the file as it is called and the
// file it is. A shim of mise is mise itself and would look for the tool in the
// box, so the tool of the host is named. A shim without an active version is no
// program: the next one of PATH counts.
func (p hostPrograms) find(ctx context.Context, name string) (path, target string) {
	candidates := []string{name}
	if !strings.ContainsRune(name, filepath.Separator) {
		candidates = nil
		for _, dir := range filepath.SplitList(lookupEnv(p.env)("PATH")) {
			if filepath.IsAbs(dir) {
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
	}
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		if path, err = filepath.Abs(path); err != nil {
			continue
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		if filepath.Base(target) == "mise" && filepath.Base(path) != "mise" {
			if path = p.miseWhich(ctx, target, filepath.Base(path)); path == "" {
				continue
			}
			if target, err = filepath.EvalSymlinks(path); err != nil {
				continue
			}
		}
		return path, target
	}
	return "", "" // the preflight reports it
}

func (p hostPrograms) miseWhich(ctx context.Context, mise, name string) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mise, "which", name) //nolint:gosec // the mise of the host
	cmd.Dir, cmd.Env = os.TempDir(), config.ChildEnv(p.env)
	found, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(found))
}

// installation is the directory a program needs as a whole, for a tool of mise
// or a package of npm, and empty for a program that is one file.
func installation(target string) string {
	sep := string(filepath.Separator)
	if _, after, ok := strings.Cut(target, sep+"installs"+sep); ok {
		if parts := strings.SplitN(after, sep, 3); len(parts) == 3 {
			return strings.TrimSuffix(target, sep+parts[2])
		}
	}
	if before, _, ok := strings.Cut(target, sep+"node_modules"+sep); ok {
		return filepath.Join(before, "node_modules")
	}
	return ""
}

// files are what a program that is no installation needs.
func files(target string) []string {
	// Codex runs no shell command without the program beside it.
	if filepath.Base(target) == "codex" {
		return []string{target, filepath.Join(filepath.Dir(target), "codex-code-mode-host")}
	}
	return []string{target}
}

func same(path string) boundary.Mount { return boundary.Mount{Source: path, Target: path} }

// tool mounts a program a run calls by name. dir is what the PATH of the box
// gets, empty when the program is not found.
func (p hostPrograms) tool(ctx context.Context, name string) (mounts []boundary.Mount, dir string) {
	path, target := p.find(ctx, name)
	if path == "" {
		return nil, ""
	}
	whole := installation(target)
	if !p.isReserved(path) && !p.isReserved(target) {
		if whole != "" {
			return []boundary.Mount{same(path), same(whole)}, filepath.Dir(path)
		}
		mounts = []boundary.Mount{same(path)}
		for _, file := range files(target) {
			mounts = append(mounts, same(file))
		}
		return mounts, filepath.Dir(path)
	}
	// One program under its name, without what else lies beside it on the host.
	dir = filepath.Join(programRoot, "bin")
	return []boundary.Mount{{Source: target, Target: filepath.Join(dir, name)}}, dir
}

// agent mounts an agent program. argv is how the box starts it, empty when it is
// not found and the box looks for the name itself.
func (p hostPrograms) agent(ctx context.Context, name string) (mounts []boundary.Mount, argv []string) {
	path, target := p.find(ctx, name)
	if path == "" {
		return nil, nil
	}
	whole := installation(target)
	// What is mounted, and where the program then is.
	move := func(from, to string) string {
		mounts = append(mounts, boundary.Mount{Source: from, Target: to})
		return to
	}
	moved := p.isReserved(target) || (whole != "" && p.isReserved(whole))
	var program string
	switch {
	case !moved:
		program = path
		if p.isReserved(path) {
			program = target
		} else {
			move(path, path)
		}
		if whole != "" {
			move(whole, whole)
		} else {
			for _, file := range files(target) {
				move(file, file)
			}
		}
	case whole != "":
		at := move(whole, filepath.Join(programRoot, "programs", filepath.Base(name)))
		rel, err := filepath.Rel(whole, target)
		if err != nil {
			return nil, nil
		}
		program = filepath.Join(at, rel)
	default:
		at := filepath.Join(programRoot, "programs", filepath.Base(name))
		for _, file := range files(target) {
			move(file, filepath.Join(at, filepath.Base(file)))
		}
		program = filepath.Join(at, filepath.Base(target))
	}
	// A script of Node needs the node of the host, which the PATH of the box may
	// not have.
	if !needsNode(target) {
		return mounts, []string{program}
	}
	if node := filepath.Join(whole, "bin", "node"); whole != "" && exists(node) {
		if moved {
			node = filepath.Join(programRoot, "programs", filepath.Base(name), "bin", "node")
		}
		return mounts, []string{node, program}
	}
	_, node := p.find(ctx, "node")
	switch {
	case node == "":
		return mounts, []string{program}
	case p.isReserved(node):
		return mounts, []string{move(node, filepath.Join(programRoot, "node", "node")), program}
	default:
		move(node, node)
		return mounts, []string{node, program}
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// needsNode reports whether a file is a script that asks env for node.
func needsNode(path string) bool {
	f, err := os.Open(path) //nolint:gosec // a program of the host
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	line, _ := bufio.NewReaderSize(f, 128).ReadSlice('\n')
	fields := strings.Fields(string(line))
	return len(fields) > 1 && fields[0] == "#!/usr/bin/env" && fields[len(fields)-1] == "node"
}

// runnerProgram mounts the runner itself, which the status line of an agent
// calls. at is its path in the box.
func (p hostPrograms) runnerProgram() (mount boundary.Mount, at string, ok bool) {
	exe, err := os.Executable()
	if err != nil {
		return boundary.Mount{}, "", false
	}
	if !p.isReserved(exe) {
		return same(exe), exe, true
	}
	at = filepath.Join(programRoot, "runner", strconv.Itoa(os.Getpid()), filepath.Base(exe))
	return boundary.Mount{Source: exe, Target: at}, at, true
}

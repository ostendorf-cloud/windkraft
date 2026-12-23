// SPDX-License-Identifier: Elastic-2.0

package boundary

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// systemPaths are the paths of the system every box reads.
var systemPaths = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/opt", "/etc"}

// resolvConf is a link into /run on many hosts, and no name resolves without its target.
const resolvConf = "/etc/resolv.conf"

// mountOp is one mount of a box.
type mountOp struct {
	target string
	args   []string
}

// arguments builds the arguments of bwrap for a box, up to the command. Mounts
// are applied from the root down, so a path below another one stays visible.
// infoFD is where bwrap writes the ID of the first process of the box, 0 for none.
func arguments(box Box, infoFD string) []string {
	args := []string{"--unshare-user", "--unshare-pid", "--unshare-ipc"}
	if box.NoNetwork {
		args = append(args, "--unshare-net")
	}
	if !box.Terminal {
		args = append(args, "--new-session")
	}
	if infoFD != "" {
		args = append(args, "--info-fd", infoFD)
	}
	ops := []mountOp{
		{"/proc", []string{"--proc", "/proc"}},
		{"/dev", []string{"--dev", "/dev"}},
		{"/tmp", []string{"--tmpfs", "/tmp"}},
		{"/var/tmp", []string{"--tmpfs", "/var/tmp"}},
	}
	bind := func(flag, source, target string) {
		ops = append(ops, mountOp{target, []string{flag, source, target}})
	}
	for _, p := range systemPaths {
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if to, err := os.Readlink(p); err == nil {
				ops = append(ops, mountOp{p, []string{"--symlink", to, p}})
			}
			continue
		}
		bind("--ro-bind", p, p)
	}
	if target, err := filepath.EvalSymlinks(resolvConf); err == nil && target != resolvConf && !Below(target, "/etc") {
		bind("--ro-bind", target, target)
	}
	for _, p := range box.Read {
		if exists(p) {
			bind("--ro-bind", p, p)
		}
	}
	for _, p := range box.Write {
		if exists(p) {
			bind("--bind", p, p)
		}
	}
	for _, m := range box.Mounts {
		if !exists(m.Source) {
			continue
		}
		flag := "--ro-bind"
		if m.Writable {
			flag = "--bind"
		}
		bind(flag, m.Source, m.Target)
	}
	for _, p := range hiddenPlaces(box) {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if st.IsDir() {
			ops = append(ops, mountOp{p, []string{"--tmpfs", p}})
		} else {
			bind("--ro-bind", os.DevNull, p)
		}
	}
	// A stable sort: of two mounts of one path the later one wins.
	slices.SortStableFunc(ops, func(a, b mountOp) int { return cmp.Compare(depth(a.target), depth(b.target)) })
	for i, op := range ops {
		if !shown(op, ops[:i]) {
			args = append(args, op.args...)
		}
	}
	if box.Dir != "" {
		args = append(args, "--chdir", box.Dir)
	}
	return append(args, "--")
}

// shown reports whether a read-only path is visible through an earlier mount of
// a directory around it. It is then not mounted again: where it is a link, as
// the programs of mise are, bwrap could not mount over it.
func shown(op mountOp, earlier []mountOp) bool {
	identity := func(o mountOp) bool { return o.args[0] == "--ro-bind" && o.args[1] == o.args[2] }
	if !identity(op) {
		return false
	}
	for i := len(earlier) - 1; i >= 0; i-- {
		// The nearest mount around the path decides what it shows.
		if o := earlier[i]; o.target != op.target && Below(op.target, o.target) {
			return identity(o)
		}
	}
	return false
}

// hiddenPlaces are the places in the box where a hidden path would show. Only
// below a path the box mounts is there anything to hide. A link can lead to one
// directory under several names, so both sides are compared by their real path.
func hiddenPlaces(box Box) []string {
	var mounts []Mount
	for _, p := range systemPaths {
		// A link among the system paths is a link in the box too.
		if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink == 0 {
			mounts = append(mounts, Mount{Source: p, Target: p})
		}
	}
	for _, p := range slices.Concat(box.Read, box.Write) {
		mounts = append(mounts, Mount{Source: p, Target: p})
	}
	mounts = append(mounts, box.Mounts...)
	var out []string
	for _, p := range box.Hide {
		hidden := realPath(p)
		for _, m := range mounts {
			source := realPath(m.Source)
			if !Below(hidden, source) {
				continue
			}
			rel, err := filepath.Rel(source, hidden)
			if err != nil {
				continue
			}
			if place := filepath.Join(m.Target, rel); !slices.Contains(out, place) {
				out = append(out, place)
			}
		}
	}
	return out
}

// realPath is p with its links followed, and p where that fails.
func realPath(p string) string {
	if target, err := filepath.EvalSymlinks(p); err == nil {
		return target
	}
	return p
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Below reports whether p is dir or lies in it.
func Below(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func depth(p string) int { return strings.Count(filepath.Clean(p), string(filepath.Separator)) }

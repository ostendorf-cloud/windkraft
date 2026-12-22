// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

const runnerHome = "/var/lib/windkraft"

// watched are the folders and files of the host the setup writes to. Whole folders, so that the file
// of a new step is seen without a change here. dpkg.log stands for the packages.
//
// Left out, because the programs rewrite them while they run: .claude.json, which Claude Code
// rewrites on every start, the rest of .claude except the settings the setup writes, and the other
// state of the programs in the home of the runner user (caches, sessions, tools of mise, work).
var watched = []string{
	"/etc/apt/keyrings",
	"/etc/apt/sources.list.d",
	"/etc/windkraft-runner",
	"/etc/systemd/system",
	"/opt/windkraft-runner",
	"/usr/local/bin",
	runnerHome + "/.gitconfig",
	runnerHome + "/.config/git",
	runnerHome + "/.ssh",
	runnerHome + "/.claude/settings.json",
	"/var/log/dpkg.log",
}

// snapshot records inode, time of the last change of the content, mode and owner of every watched file
// and link, by path. A write of the setup moves a new file or link into place or appends to it, so
// writing the same content again shows. It never reads a content.
func (c *container) snapshot(t *testing.T, withGH bool) map[string]string {
	t.Helper()
	paths := watched
	// The login of gh is written only with a token.
	if withGH {
		paths = append(slices.Clone(paths), runnerHome+"/.config/gh")
	}
	// find fails on a path that does not exist, so a wrong entry of the list cannot pass unnoticed.
	out := c.shell(t, "find "+strings.Join(paths, " ")+` \( -type f -o -type l \) -printf '%p|inode %i, modified %T@, mode %m, owner %u:%g\n'`)
	files := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		path, facts, ok := strings.Cut(line, "|")
		if !ok {
			t.Fatalf("cannot read the line %q of find", line)
		}
		files[path] = facts
	}
	return files
}

// unchanged fails the test for every file that was added, removed or written between two snapshots.
func unchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, path := range slices.Sorted(maps.Keys(all)) {
		was, had := before[path]
		is, has := after[path]
		switch {
		case !had:
			t.Errorf("the second setup added %s", path)
		case !has:
			t.Errorf("the second setup removed %s", path)
		case was != is:
			t.Errorf("the second setup wrote %s again: %s, now %s", path, was, is)
		}
	}
}

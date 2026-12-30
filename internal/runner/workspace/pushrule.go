// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// maxNamedViolations is how many commits or paths a violation names.
const maxNamedViolations = 10

var commitHash = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// CheckPushRule checks the commits of the task branch that the default branch
// lacks against the push rule of the project. It returns one sentence per
// violation, naming the commits or the paths, so the repeat of the step can
// fix them. Nothing is pushed or changed.
func (w *Workspace) CheckPushRule(ctx context.Context, taskID uuid.UUID, branch, defaultBranch string, rule wire.PushRule) ([]string, error) {
	if !rule.Active() {
		return nil, nil
	}
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	if !wire.ValidTaskBranch(branch) || !wire.ValidBranch(defaultBranch) {
		return nil, fmt.Errorf("branch %q or default branch %q is not valid", branch, defaultBranch)
	}
	// The mirror holds what a push would publish. The agent can write its clone,
	// so the rule reads nothing from there.
	mirror, _, release, err := w.taskClone(ctx, taskID)
	defer release()
	if err != nil {
		return nil, err
	}
	// The agent may have rebased onto commits of the default branch that are newer
	// than the start of the run.
	if err := w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return nil, err
	}
	base, head := "refs/remotes/origin/"+defaultBranch, "refs/heads/"+branch
	if !w.refExists(ctx, mirror, base) {
		return nil, fmt.Errorf("the default branch %q is not known to the runner", defaultBranch)
	}
	return w.checkRange(ctx, mirror, base, head, rule)
}

func (w *Workspace) checkRange(ctx context.Context, mirror, base, head string, rule wire.PushRule) ([]string, error) {
	var out []string
	if rule.RequireSignature {
		// The commit itself says whether it is signed. The %G? of git log answers
		// N for a signature of SSH on a host that lists no allowed signers.
		raw, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "rev-list", "--header", base+".."+head)
		if err != nil {
			return nil, err
		}
		var unsigned []string
		for _, rec := range strings.Split(raw, "\x00") {
			if strings.TrimSpace(rec) == "" {
				continue
			}
			hash, object, ok := strings.Cut(strings.TrimLeft(rec, "\n"), "\n")
			if !ok || !commitHash.MatchString(hash) {
				return nil, fmt.Errorf("git rev-list answered with an unexpected commit")
			}
			if !signed(object) {
				unsigned = append(unsigned, short(hash))
			}
		}
		if len(unsigned) > 0 {
			out = append(out, "commits that are not signed: "+named(unsigned))
		}
	}
	if rule.RequireSignoff {
		raw, err := w.gitOutput(ctx, gitQuickTimeout, mirror,
			"log", "--format=%H%x1f%(trailers:key=Signed-off-by,valueonly,separator=%x2c)%x1e", base+".."+head)
		if err != nil {
			return nil, err
		}
		var unsignedOff []string
		for _, rec := range strings.Split(raw, "\x1e") {
			rec = strings.TrimSpace(rec)
			if rec == "" {
				continue
			}
			f := strings.SplitN(rec, "\x1f", 2)
			if len(f) != 2 || !commitHash.MatchString(f[0]) {
				return nil, fmt.Errorf("git log answered with an unexpected line")
			}
			if strings.TrimSpace(f[1]) == "" {
				unsignedOff = append(unsignedOff, short(f[0]))
			}
		}
		if len(unsignedOff) > 0 {
			out = append(out, "commits without a Signed-off-by line: "+named(unsignedOff))
		}
	}
	if len(rule.BlockedPaths) > 0 {
		// The paths of every commit, not the net change of the branch: a blocked file that a
		// later commit removes again is still in the history that the push would publish.
		// --diff-merges=combined (log -c) also lists what a merge commit changes against all of its parents.
		raw, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "log", "--diff-merges=combined", "--name-only", "--no-renames", "--format=", "-z", base+".."+head)
		if err != nil {
			return nil, err
		}
		m := newPathMatcher(rule.BlockedPaths)
		var blocked []string
		seen := map[string]bool{}
		for _, p := range strings.Split(raw, "\x00") {
			p = strings.TrimPrefix(p, "\n")
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			if m.blocked(p) {
				blocked = append(blocked, p)
			}
		}
		if len(blocked) > 0 {
			out = append(out, "paths the project blocks, changed by a commit of the branch: "+named(blocked))
		}
	}
	return out, nil
}

// signed reports whether the header of a commit object holds a signature, of
// GPG, SSH or X.509. The message follows the header after an empty line.
func signed(object string) bool {
	header, _, _ := strings.Cut(object, "\n\n")
	for line := range strings.Lines(header) {
		if strings.HasPrefix(line, "gpgsig ") || strings.HasPrefix(line, "gpgsig-sha256 ") {
			return true
		}
	}
	return false
}

func short(hash string) string { return hash[:12] }

// named lists the first names, then the number of the rest.
func named(names []string) string {
	if len(names) <= maxNamedViolations {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamedViolations], ", "), len(names)-maxNamedViolations)
}

// pathMatcher decides whether a path matches patterns written like the lines
// of a .gitignore file: the last pattern that matches wins, a leading ! takes a
// path out again, a trailing slash names a directory, a slash inside anchors a
// pattern to the root and ** crosses directories. Everything inside a directory
// that matches is blocked, whatever a later pattern says.
type pathMatcher struct{ patterns []blockPattern }

type blockPattern struct {
	negated  bool
	dirOnly  bool
	anchored bool
	segments []string
}

func newPathMatcher(lines []string) pathMatcher {
	var m pathMatcher
	for _, line := range lines {
		if p, ok := parseBlockPattern(line); ok {
			m.patterns = append(m.patterns, p)
		}
	}
	return m
}

func parseBlockPattern(line string) (blockPattern, bool) {
	line = strings.TrimRight(line, " \t")
	if line == "" || strings.HasPrefix(line, "#") {
		return blockPattern{}, false
	}
	var p blockPattern
	if strings.HasPrefix(line, "!") {
		p.negated, line = true, line[1:]
	} else if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly, line = true, strings.TrimRight(line, "/")
	}
	if strings.Contains(line, "/") {
		p.anchored, line = true, strings.TrimLeft(line, "/")
	}
	if line == "" {
		return blockPattern{}, false
	}
	p.segments = strings.Split(line, "/")
	return p, true
}

// blocked reports whether a file path is blocked.
func (m pathMatcher) blocked(file string) bool {
	parts := strings.Split(strings.Trim(file, "/"), "/")
	for i := 1; i <= len(parts); i++ {
		isDir := i < len(parts)
		hit := false
		for _, p := range m.patterns {
			if p.matches(parts[:i], isDir) {
				hit = !p.negated
			}
		}
		if hit {
			return true
		}
	}
	return false
}

// matches reports whether the pattern names the entry at the end of parts.
func (p blockPattern) matches(parts []string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	if p.anchored {
		return matchSegments(p.segments, parts)
	}
	ok, err := path.Match(wire.Glob(p.segments[0]), parts[len(parts)-1])
	return err == nil && ok
}

func matchSegments(pattern, parts []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			rest := pattern[1:]
			if len(rest) == 0 {
				return len(parts) > 0
			}
			for i := 0; i <= len(parts); i++ {
				if matchSegments(rest, parts[i:]) {
					return true
				}
			}
			return false
		}
		if len(parts) == 0 {
			return false
		}
		if ok, err := path.Match(wire.Glob(pattern[0]), parts[0]); err != nil || !ok {
			return false
		}
		pattern, parts = pattern[1:], parts[1:]
	}
	return len(parts) == 0
}

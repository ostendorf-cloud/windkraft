// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// The attributes of the .gitattributes of the default branch that decide how a
// path counts in the identity of a diff.
const (
	// attrGenerated marks a path whose content a CI check compares with the
	// output of its generator. It is left out.
	attrGenerated = "windkraft-generated"
	// attrNumbered marks files whose name starts with a running number. An added
	// one counts by its content, so another number changes nothing.
	attrNumbered = "windkraft-numbered"
)

// identityVersion starts every identity. A change of the way it is computed
// raises it, so an older value never matches a newer one.
const identityVersion = "v1:"

const (
	modeAbsent = "000000"
	modeFile   = "100644"
	// maxPathArgs bounds the length of the paths of one git call: a command
	// line is limited, on Windows to 32 KiB.
	maxPathArgs = 8000
)

// diffEnv keeps settings of the host that would change what a diff shows out.
var diffEnv = []string{"GIT_ATTR_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1"}

type change struct {
	status, oldMode, newMode, newBlob, path string
}

// DiffIdentity identifies the hand-written diff of the branch of a task against
// the default branch, as it stands after a fetch. Two states of a branch have
// the same identity when they differ only in the place of the hunks, in
// generated paths and in the numbers of added numbered files. The server keeps
// the approval of a review while the identity stays the same, so every doubt is
// an error: no identity means a new review.
//
// Which paths are generated or numbered comes from the default branch only. A
// branch cannot mark its own files.
func (w *Workspace) DiffIdentity(ctx context.Context, taskID uuid.UUID, branch, defaultBranch string) (string, error) {
	if !wire.ValidTaskBranch(branch) || !wire.ValidBranch(defaultBranch) {
		return "", errors.New("branch name is not valid")
	}
	worktree, err := w.WorktreeDir(taskID)
	if err != nil {
		return "", err
	}
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return "", err
	}
	m, ok := w.readMeta(taskDir)
	if !ok {
		return "", errors.New("the task has no workspace record")
	}
	defer w.lock(m.Repository)()

	run := func(stdin io.Reader, args ...string) (string, error) {
		global := []string{
			"--literal-pathspecs", "-c", "core.attributesFile=" + os.DevNull, "-c", "core.quotePath=false",
			// An empty context line without its space would confuse the count of patch-id.
			"-c", "diff.suppressBlankEmpty=false",
		}
		return runGit(ctx, gitQuickTimeout, worktree, args[0], stdin, diffEnv, append(global, args...))
	}
	line := func(args ...string) (string, error) {
		out, err := run(nil, args...)
		return strings.TrimSpace(out), err
	}

	remote := "refs/remotes/origin/" + defaultBranch
	if _, err := run(nil, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+defaultBranch+":"+remote); err != nil {
		return "", err
	}
	head, err := line("rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	// The push sends the branch, so the worktree must stand on its tip.
	tip, err := line("rev-parse", "--verify", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if head != tip {
		return "", fmt.Errorf("the worktree does not stand on the branch %s", branch)
	}
	base, err := line("merge-base", head, remote)
	if err != nil {
		return "", err
	}
	if err := refuseLocalAttributes(worktree, line); err != nil {
		return "", err
	}

	raw, err := run(nil, "diff", "--raw", "-z", "--no-renames", "--no-abbrev", "--ignore-submodules=none", base, head)
	if err != nil {
		return "", err
	}
	changes, err := parseRaw(raw)
	if err != nil {
		return "", err
	}
	attrs, err := attributes(run, remote, changes)
	if err != nil {
		return "", err
	}

	var handWritten, numbered, entries []string
	for _, c := range changes {
		a := attrs[c.path]
		switch name, ok := unnumbered(c.path); {
		case a[attrGenerated] && regular(c.oldMode) && regular(c.newMode):
		case a[attrNumbered] && ok && c.status == "A" && c.newMode == modeFile:
			numbered = append(numbered, "numbered "+name+" "+c.newBlob)
		default:
			handWritten = append(handWritten, c.path)
			// patch-id leaves the name of a binary or empty file that follows a
			// binary one out of its id, so the names and modes count here.
			entries = append(entries, strings.Join([]string{"path", c.status, c.oldMode, c.newMode, c.path}, "\x00"))
		}
	}
	slices.Sort(numbered)
	slices.Sort(entries)

	// patch-id sums the hashes of the files, so the batches can be joined.
	var diff strings.Builder
	for _, batch := range batches(handWritten) {
		out, err := run(nil, append([]string{
			"diff", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color",
			"--diff-algorithm=myers", "--indent-heuristic", "--unified=3", "--inter-hunk-context=0",
			"--ignore-submodules=none", "--submodule=short", "--src-prefix=a/", "--dst-prefix=b/", base, head, "--",
		}, batch...)...)
		if err != nil {
			return "", err
		}
		// patch-id ignores the rest of a line after a NUL byte. git shows a file
		// with one as text when it stands late in the file or an attribute says so.
		// A binary patch is encoded and holds none.
		if strings.ContainsRune(out, 0) {
			return "", errors.New("the text diff holds a NUL byte, which git patch-id cannot read")
		}
		diff.WriteString(out)
	}
	hash := sha256.New()
	if diff.Len() > 0 {
		// --verbatim keeps white space, which can change what code does.
		id, err := run(strings.NewReader(diff.String()), "patch-id", "--verbatim")
		if err != nil {
			return "", err
		}
		if id == "" {
			return "", errors.New("git patch-id gave no id")
		}
		_, _ = io.WriteString(hash, id)
	}
	for _, entry := range slices.Concat(entries, numbered) {
		_, _ = io.WriteString(hash, entry+"\x00")
	}
	return identityVersion + hex.EncodeToString(hash.Sum(nil)), nil
}

// refuseLocalAttributes fails when the clone itself sets one of the attributes:
// info/attributes wins over the .gitattributes of every commit.
func refuseLocalAttributes(worktree string, line func(...string) (string, error)) error {
	dir, err := line("rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(worktree, dir)
	}
	data, err := os.ReadFile(filepath.Join(dir, "info", "attributes")) //nolint:gosec // A file of the clone of the runner.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read info/attributes: %w", err)
	}
	if strings.Contains(string(data), "windkraft-") {
		return errors.New("info/attributes of the clone sets a windkraft attribute")
	}
	return nil
}

// parseRaw reads the output of git diff --raw -z without renames.
func parseRaw(raw string) ([]change, error) {
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	if raw == "" {
		return nil, nil
	}
	if len(fields)%2 != 0 {
		return nil, errors.New("git diff --raw: odd number of fields")
	}
	out := make([]change, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(meta) != 5 {
			return nil, errors.New("git diff --raw: unexpected line")
		}
		out = append(out, change{oldMode: meta[0], newMode: meta[1], newBlob: meta[3], status: meta[4], path: fields[i+1]})
	}
	return out, nil
}

// attributes returns the attributes that are set on each changed path, read
// from the tree of source.
func attributes(run func(io.Reader, ...string) (string, error), source string, changes []change) (map[string]map[string]bool, error) {
	set := map[string]map[string]bool{}
	if len(changes) == 0 {
		return set, nil
	}
	var in strings.Builder
	for _, c := range changes {
		in.WriteString(c.path + "\x00")
	}
	out, err := run(strings.NewReader(in.String()), "check-attr", "--source="+source, "-z", "--stdin", attrGenerated, attrNumbered)
	if err != nil {
		return nil, err
	}
	// Each answer is a path, an attribute and its value.
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields) != len(changes)*2*3 {
		return nil, errors.New("git check-attr: unexpected number of answers")
	}
	for i := 0; i < len(fields); i += 3 {
		if fields[i+2] != "set" {
			continue
		}
		if set[fields[i]] == nil {
			set[fields[i]] = map[string]bool{}
		}
		set[fields[i]][fields[i+1]] = true
	}
	return set, nil
}

// regular reports whether a mode is that of a plain file or of no file.
func regular(mode string) bool { return mode == modeFile || mode == modeAbsent }

// unnumbered returns the path with the leading number of its name replaced by
// N. ok is false for a name that starts with no digit.
func unnumbered(p string) (string, bool) {
	dir, name := path.Split(p)
	rest := strings.TrimLeft(name, "0123456789")
	if rest == name {
		return "", false
	}
	return dir + "N" + rest, true
}

// batches splits paths so that the paths of one batch fit a command line.
func batches(paths []string) [][]string {
	var out [][]string
	start, size := 0, 0
	for i, p := range paths {
		if i > start && size+len(p) > maxPathArgs {
			out = append(out, paths[start:i])
			start, size = i, 0
		}
		size += len(p) + 1
	}
	if start < len(paths) {
		out = append(out, paths[start:])
	}
	return out
}

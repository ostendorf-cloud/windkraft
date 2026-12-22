// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
)

// maxFindings is the most findings an error of a refused push names.
const maxFindings = 10

// Finding is a secret in a commit. It never holds the value or the line.
type Finding struct {
	Commit string
	// File is the file, or empty for the message of the commit.
	File  string
	Match secrets.Match
	// Published says that the commit is on the remote already.
	Published bool
}

// SecretError is why a push was refused.
type SecretError struct{ Findings []Finding }

// Error tells the agent what to repair and how. The next run reads it.
func (e *SecretError) Error() string {
	var b strings.Builder
	b.WriteString("a secret is in the commits of the branch, so nothing was pushed:")
	published := false
	for i, f := range e.Findings {
		if i == maxFindings {
			fmt.Fprintf(&b, " and %d more;", len(e.Findings)-i)
			break
		}
		where := "the commit message"
		if f.File != "" {
			where = "file " + f.File
		}
		fmt.Fprintf(&b, " commit %.12s, %s: %s", f.Commit, where, f.Match.Kind())
		if f.Published {
			b.WriteString(" (this commit is on GitHub already)")
			published = true
		}
		b.WriteString(";")
	}
	b.WriteString(" Rewrite the commit that holds it, with git commit --amend or an interactive rebase: a new commit that removes it does not help, every commit of the branch is checked.")
	b.WriteString(` In a test or an example, build the value from two parts in the code, such as "ghp_" + "...", or use a shorter placeholder that is no real token.`)
	if published {
		b.WriteString(" What is on GitHub already can be read there: a real value must be replaced by its owner.")
	}
	return b.String()
}

// scanPush reads the commits of the branch that are not on the default branch
// and fails when one holds a secret: in an added line, a file name or its
// message. Without a known default branch it reads the commits that are on no
// remote branch.
func (w *Workspace) scanPush(ctx context.Context, worktree, ref, defaultBranch string, set *secrets.Set) error {
	// The branches are read from the standard input of git, so no name that came
	// from the server is an argument of the command.
	revisions, exclude := ref+"\n", []string{"--not", "--remotes"}
	if base := "refs/remotes/origin/" + defaultBranch; defaultBranch != "" && w.refExists(ctx, worktree, base) {
		revisions, exclude = revisions+"^"+base+"\n", nil
	}
	// Nothing here may depend on the configuration of the user or the files of
	// the repository: no external diff, no text conversion, fixed prefixes, and
	// every file read as text.
	args := []string{
		"--no-replace-objects", "-c", "core.quotePath=false", "-c", "log.showSignature=false", "-c", "log.showRoot=true",
		"log", "--no-color", "--no-decorate", "--no-notes", "--no-show-signature", "--encoding=UTF-8",
		"--format=%x00%H%x00%B%x00", "--patch", "--text", "--no-ext-diff", "--no-textconv", "--no-relative",
		"--find-renames", "--unified=0", "--inter-hunk-context=0", "--submodule=short", "--diff-merges=remerge",
		"--src-prefix=a/", "--dst-prefix=b/", "--stdin",
	}
	args = append(args, exclude...)
	ctx, cancel := context.WithTimeout(ctx, gitPushTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append(args, "--")...) //nolint:gosec // fixed program and arguments
	cmd.Dir = worktree
	cmd.Stdin = strings.NewReader(revisions)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = config.ChildEnv(w.BaseEnv(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("check the commits for secrets: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("check the commits for secrets: %w", err)
	}
	s := &scanner{set: set}
	readErr := s.read(bufio.NewReaderSize(out, 64<<10))
	if readErr != nil {
		cancel()
	}
	if err := errors.Join(readErr, cmd.Wait()); err != nil {
		text, _ := set.Redact(strings.TrimSpace(stderr.String()))
		return fmt.Errorf("check the commits for secrets: %w: %.500s", err, text)
	}
	if len(s.findings) == 0 {
		return nil
	}
	for i := range s.findings {
		s.findings[i].Published = w.published(ctx, worktree, s.findings[i].Commit)
	}
	return &SecretError{Findings: s.findings}
}

// published tells whether a remote branch holds the commit.
func (w *Workspace) published(ctx context.Context, worktree, commit string) bool {
	out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "for-each-ref", "--count=1", "--contains", commit, "refs/remotes")
	return err == nil && strings.TrimSpace(out) != ""
}

// scanner reads the output of the git log of scanPush.
type scanner struct {
	set      *secrets.Set
	findings []Finding
	commit   string
	file     string
	// added reads the added lines of one file of one commit as one text, so a
	// secret over several lines is found.
	added *secrets.Filter
}

func (s *scanner) found(file string, matches []secrets.Match) {
	for _, m := range matches {
		// A file name can hold the secret itself.
		name, _ := s.set.Redact(file)
		f := Finding{Commit: s.commit, File: name, Match: m}
		for _, have := range s.findings {
			if have == f {
				f.Commit = ""
				break
			}
		}
		if f.Commit != "" {
			s.findings = append(s.findings, f)
		}
	}
}

func (s *scanner) text(file, text string) {
	_, matches := s.set.Redact(text)
	s.found(file, matches)
}

func (s *scanner) endFile() {
	if s.added != nil {
		_, matches := s.added.Flush()
		s.found(s.file, matches)
		s.added = nil
	}
}

func (s *scanner) read(r *bufio.Reader) error {
	// The lines of the current hunk that are still to come.
	removed, added := 0, 0
	gitLine := ""
	for {
		first, err := r.Peek(1)
		if errors.Is(err, io.EOF) {
			s.endFile()
			return nil
		}
		if err != nil {
			return err
		}
		inHunk := removed > 0 || added > 0
		switch {
		case inHunk:
			switch first[0] {
			case '+':
				added--
			case '-':
				removed--
			case '\\': // "\ No newline at end of file"
			default:
				return errors.New("a hunk of the diff has an unknown line")
			}
			if err := s.hunkLine(r, first[0] == '+'); err != nil {
				return err
			}
		case first[0] == 0:
			s.endFile()
			if err := s.header(r); err != nil {
				return err
			}
		default:
			line, err := r.ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case strings.HasPrefix(line, "diff --git "):
				s.endFile()
				s.file, gitLine = "", line
			case strings.HasPrefix(line, "new file mode "):
				// An empty file has no other line with its name.
				s.text(fileOfGitLine(gitLine), gitLine)
			case strings.HasPrefix(line, "rename to "):
				s.name(strings.TrimPrefix(line, "rename to "))
			case strings.HasPrefix(line, "+++ "):
				if name := strings.TrimPrefix(line, "+++ "); name != "/dev/null" {
					s.name(strings.TrimPrefix(strings.Trim(strings.TrimSuffix(name, "\t"), `"`), "b/"))
				}
			case strings.HasPrefix(line, "@@ "):
				if removed, added, err = hunkSize(line); err != nil {
					return err
				}
			}
		}
	}
}

func (s *scanner) name(file string) {
	s.file = file
	s.text(file, file)
}

func fileOfGitLine(line string) string {
	_, name, ok := strings.Cut(line, " b/")
	if !ok {
		return "a new file"
	}
	return name
}

// hunkLine reads one line of a hunk, however long, and searches an added one.
func (s *scanner) hunkLine(r *bufio.Reader, isAdded bool) error {
	if isAdded && s.added == nil {
		s.added = s.set.Filter()
	}
	for first := true; ; first = false {
		part, err := r.ReadSlice('\n')
		if isAdded {
			if first {
				part = part[1:]
			}
			_, matches := s.added.Write(part)
			s.found(s.file, matches)
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}
}

// header reads "\0<commit>\0<message>\0".
func (s *scanner) header(r *bufio.Reader) error {
	var parts [3]string
	for i := range parts {
		part, err := r.ReadString(0)
		if err != nil {
			return fmt.Errorf("read the header of a commit: %w", err)
		}
		parts[i] = strings.TrimSuffix(part, "\x00")
	}
	s.commit, s.file = parts[1], ""
	s.text("", parts[2])
	return nil
}

// hunkSize reads "@@ -a[,b] +c[,d] @@" and returns b and d.
func hunkSize(line string) (removed, added int, err error) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return 0, 0, errors.New("a hunk header of the diff is not valid")
	}
	size := func(field string) (int, error) {
		_, n, ok := strings.Cut(field, ",")
		if !ok {
			return 1, nil
		}
		return strconv.Atoi(n)
	}
	if removed, err = size(fields[1]); err != nil {
		return 0, 0, fmt.Errorf("a hunk header of the diff is not valid: %w", err)
	}
	if added, err = size(fields[2]); err != nil {
		return 0, 0, fmt.Errorf("a hunk header of the diff is not valid: %w", err)
	}
	return removed, added, nil
}

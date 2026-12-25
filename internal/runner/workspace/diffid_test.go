// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

const code = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve\n"

// identified is a task whose branch has work of its own on top of a default
// branch that marks generated and numbered paths.
type identified struct {
	t        *testing.T
	host     *host
	ws       *workspace.Workspace
	taskID   uuid.UUID
	worktree string
	other    string // a clone that moves the default branch
}

func newIdentified(t *testing.T) *identified {
	t.Helper()
	h := newHost(t)
	other := filepath.Join(t.TempDir(), "other")
	h.git(t, filepath.Dir(other), "clone", "--quiet", h.remote, other)
	i := &identified{t: t, host: h, ws: h.workspace(t), taskID: uuid.New(), other: other}
	i.moveMain(map[string]string{
		".gitattributes": "gen/** windkraft-generated\nmigrations/*.sql windkraft-numbered\n",
		"code.txt":       code, "other.txt": "x\n", "gen/out.txt": "1\n", "migrations/00001_a.sql": "a\n",
	})
	p, err := i.ws.Prepare(context.Background(), input(i.taskID, 7))
	if err != nil {
		t.Fatal(err)
	}
	i.worktree = p.Worktree
	i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SIX", 1), "migrations/00007_x.sql": "create\n"})
	return i
}

func writeAll(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (i *identified) moveMain(files map[string]string) {
	i.t.Helper()
	writeAll(i.t, i.other, files)
	i.host.git(i.t, i.other, "add", "-A")
	i.host.git(i.t, i.other, "commit", "--quiet", "-m", "chore: move main")
	i.host.git(i.t, i.other, "push", "--quiet", "origin", "HEAD:main")
}

func (i *identified) commit(files map[string]string) {
	i.t.Helper()
	writeAll(i.t, i.worktree, files)
	i.host.git(i.t, i.worktree, "add", "-A")
	i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: work")
}

func (i *identified) identity() string {
	i.t.Helper()
	id, _ := i.identities()
	return id
}

// identities returns the identity of the diff and that of the change alone.
func (i *identified) identities() (identity, change string) {
	i.t.Helper()
	identity, change, err := i.ws.DiffIdentity(context.Background(), i.taskID, branchOf(7), "main")
	if err != nil {
		i.t.Fatal(err)
	}
	for _, id := range []string{identity, change} {
		if !strings.HasPrefix(id, "v1:") || len(id) != 3+64 {
			i.t.Fatalf("identity %q", id)
		}
	}
	return identity, change
}

// The server compares a new identity with a stored one: the way the first value
// is computed must not change without a new version prefix.
func TestDiffIdentityKeepsItsValue(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.commit(map[string]string{"b.bin": "\x00\x01", "end.txt": "no newline"})
	const want = "v1:a3475538ab7931b2de3698e7901106667d968a6f6f9b6bdbf8bd84f835a053e7"
	if got := i.identity(); got != want {
		t.Errorf("identity = %s, want %s", got, want)
	}
}

func TestChangeIdentity(t *testing.T) {
	t.Parallel()
	mode := func(i *identified) {
		i.host.git(i.t, i.worktree, "update-index", "--chmod=+x", "code.txt")
		i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: mode")
	}
	tests := []struct {
		name   string
		change func(i *identified)
		same   bool
	}{
		{"a neighbor of a changed line that the default branch changed", func(i *identified) {
			i.onMain(map[string]string{"code.txt": strings.Replace(code, "four", "FOUR", 1)})
		}, true},
		{"a neighbor of a changed line that the default branch removed", func(i *identified) {
			i.onMain(map[string]string{"code.txt": strings.Replace(code, "nine\n", "", 1)})
		}, true},
		{"an added line", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SIX\nmore", 1)})
		}, false},
		{"a removed line", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six\n", "", 1)})
		}, false},
		{"a changed line", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SEVEN", 1)})
		}, false},
		{"a change of white space only", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SIX ", 1)})
		}, false},
		{"a new mode", mode, false},
		{"a new binary file", func(i *identified) { i.commit(map[string]string{"b.bin": "\x00\x01"}) }, false},
		{"another path", func(i *identified) {
			i.host.git(i.t, i.worktree, "mv", "other.txt", "another.txt")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: rename")
		}, false},
		{"a generated path only", func(i *identified) { i.commit(map[string]string{"gen/out.txt": "2\n"}) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			_, before := i.identities()
			tt.change(i)
			if _, after := i.identities(); (after == before) != tt.same {
				t.Errorf("change identities %s, %s, want the same: %v", before, after, tt.same)
			}
		})
	}
}

func TestChangeIdentityReadsTheContentOfABinaryFile(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.commit(map[string]string{"b.bin": "\x00a"})
	_, before := i.identities()
	i.commit(map[string]string{"b.bin": "\x00b"})
	if _, after := i.identities(); after == before {
		t.Errorf("another content keeps the change identity %s", after)
	}
}

func TestDiffIdentity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// change changes the branch or the default branch.
		change func(i *identified)
		same   bool
	}{
		{"a rebase onto a default branch that changed other files", func(i *identified) {
			i.moveMain(map[string]string{"other.txt": "y\n"})
			i.host.git(i.t, i.worktree, "fetch", "--quiet", "origin")
			i.host.git(i.t, i.worktree, "rebase", "--quiet", "origin/main")
		}, true},
		{"a rebase that moves the lines of a hunk", func(i *identified) {
			i.moveMain(map[string]string{"code.txt": "zero\nzero\nzero\n" + code})
			i.host.git(i.t, i.worktree, "fetch", "--quiet", "origin")
			i.host.git(i.t, i.worktree, "rebase", "--quiet", "origin/main")
		}, true},
		{"a rebase onto a change of the context of a hunk", func(i *identified) {
			i.moveMain(map[string]string{"code.txt": strings.Replace(code, "five", "FIVE", 1)})
			i.host.git(i.t, i.worktree, "fetch", "--quiet", "origin")
			i.host.git(i.t, i.worktree, "rebase", "--quiet", "-X", "theirs", "origin/main")
		}, false},
		{"a default branch that moved without a rebase", func(i *identified) {
			i.moveMain(map[string]string{"other.txt": "y\n"})
		}, true},
		{"a changed line", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SEVEN", 1)})
		}, false},
		{"a change of white space only", func(i *identified) {
			i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SIX ", 1)})
		}, false},
		{"a new mode", func(i *identified) {
			i.host.git(i.t, i.worktree, "update-index", "--chmod=+x", "other.txt")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: mode")
		}, false},
		{"a new empty file", func(i *identified) { i.commit(map[string]string{"empty": ""}) }, false},
		{"a new binary file", func(i *identified) { i.commit(map[string]string{"b.bin": "\x00\x01"}) }, false},
		{"a file name that git could read as a pattern", func(i *identified) {
			i.commit(map[string]string{"[c]ode.txt": "x\n"})
		}, false},
		{"a generated path only", func(i *identified) { i.commit(map[string]string{"gen/out.txt": "2\n"}) }, true},
		{"a generated path that becomes executable", func(i *identified) {
			i.host.git(i.t, i.worktree, "update-index", "--chmod=+x", "gen/out.txt")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: mode")
		}, false},
		{"a numbered file with another number", func(i *identified) {
			i.host.git(i.t, i.worktree, "mv", "migrations/00007_x.sql", "migrations/00008_x.sql")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: renumber")
		}, true},
		{"a numbered file with another number and other content", func(i *identified) {
			i.host.git(i.t, i.worktree, "rm", "--quiet", "migrations/00007_x.sql")
			i.commit(map[string]string{"migrations/00008_x.sql": "drop\n"})
		}, false},
		{"a numbered file with another name after the number", func(i *identified) {
			i.host.git(i.t, i.worktree, "mv", "migrations/00007_x.sql", "migrations/00007_y.sql")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: rename")
		}, false},
		{"a numbered file without a number", func(i *identified) {
			i.host.git(i.t, i.worktree, "mv", "migrations/00007_x.sql", "migrations/N_x.sql")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: rename")
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			before := i.identity()
			tt.change(i)
			if after := i.identity(); (after == before) != tt.same {
				t.Fatalf("before %s, after %s, want the same: %v", before, after, tt.same)
			}
		})
	}
}

// A change of a numbered file that exists on the default branch counts as
// written by hand: another number is not ignored there.
func TestDiffIdentityReadsAModifiedNumberedFileAsHandWritten(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	before := i.identity()
	i.commit(map[string]string{"migrations/00001_a.sql": "b\n"})
	if i.identity() == before {
		t.Fatal("the change of a numbered file did not count")
	}
}

// The branch cannot take a path out of the identity, neither with its own
// .gitattributes nor with one that hides the diff.
func TestDiffIdentityIgnoresTheAttributesOfTheBranch(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.commit(map[string]string{".gitattributes": "code.txt windkraft-generated -diff\n"})
	before := i.identity()
	i.commit(map[string]string{"code.txt": strings.Replace(code, "six", "SEVEN", 1)})
	if i.identity() == before {
		t.Fatal("the branch marked its own file as generated")
	}
}

func TestDiffIdentityOfABranchWithoutHandWrittenWork(t *testing.T) {
	t.Parallel()
	i := newIdentified(t)
	i.host.git(t, i.worktree, "reset", "--quiet", "--hard", "origin/main")
	empty := i.identity()
	i.commit(map[string]string{"gen/out.txt": "2\n"})
	// sha256 of empty input
	const want = "v1:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := i.identity(); got != want || empty != want {
		t.Fatalf("identities %s and %s, want %s", empty, got, want)
	}
}

func TestDiffIdentityFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		spoil func(i *identified)
	}{
		{"a failed fetch", func(i *identified) {
			i.host.git(i.t, filepath.Join(i.ws.Root(), "mirrors", "example__shop"), "remote", "set-url", "origin", filepath.Join(i.other, "no-such-repository"))
		}},
		{"no merge base", func(i *identified) {
			i.host.git(i.t, i.other, "checkout", "--quiet", "--orphan", "new-root")
			i.host.git(i.t, i.other, "commit", "--quiet", "-m", "chore: another history")
			i.host.git(i.t, i.other, "push", "--quiet", "--force", "origin", "HEAD:main")
		}},
		{"a worktree that does not stand on the branch", func(i *identified) {
			i.host.git(i.t, i.worktree, "checkout", "--quiet", "--detach", "HEAD~1")
		}},
		{"attributes of the clone itself", func(i *identified) {
			dir := filepath.Join(i.ws.Root(), "mirrors", "example__shop")
			writeAll(i.t, dir, map[string]string{"info/attributes": "code.txt windkraft-generated\n"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			tt.spoil(i)
			if id, _, err := i.ws.DiffIdentity(context.Background(), i.taskID, branchOf(7), "main"); err == nil {
				t.Fatalf("identity %q, want an error", id)
			}
		})
	}
}

// git patch-id leaves parts of a diff out of its id: the rest of a line after a
// NUL byte, and the path of a binary or empty file that follows a binary one.
// Such a change gives another identity or none.
func TestDiffIdentitySeesWhatPatchIDSkips(t *testing.T) {
	t.Parallel()
	// git takes a file for text when its first NUL byte stands after 8000 bytes.
	long := strings.Repeat("line\n", 2000)
	rename := func(i *identified, from, to string) {
		i.host.git(i.t, i.worktree, "mv", from, to)
		i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: rename")
	}
	tests := []struct {
		name   string
		before map[string]string
		change func(i *identified)
	}{
		{
			name: "text after a late NUL byte", before: map[string]string{"late.txt": long + "a\x00b\n"},
			change: func(i *identified) { i.commit(map[string]string{"late.txt": long + "a\x00EVIL\n"}) },
		},
		{
			name: "text after a NUL byte that the branch shows as text", before: map[string]string{".gitattributes": "* diff\n", "early.txt": "a\x00b\n"},
			change: func(i *identified) { i.commit(map[string]string{"early.txt": "a\x00EVIL\n"}) },
		},
		{
			name: "the name of a binary file after a binary file", before: map[string]string{"a.bin": "\x00a", "b.bin": "\x00b"},
			change: func(i *identified) { rename(i, "b.bin", "c.bin") },
		},
		{
			name: "the name of an empty file after a binary file", before: map[string]string{"a.bin": "\x00a", "b.empty": ""},
			change: func(i *identified) { rename(i, "b.empty", "c.empty") },
		},
		{
			name: "the content of a binary file after a binary file", before: map[string]string{"a.bin": "\x00a", "b.bin": "\x00b"},
			change: func(i *identified) { i.commit(map[string]string{"b.bin": "\x00c"}) },
		},
		{
			name: "the text of a file after a binary file", before: map[string]string{"a.bin": "\x00a", "b.txt": "one\n"},
			change: func(i *identified) { i.commit(map[string]string{"b.txt": "two\n"}) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			i.commit(tt.before)
			identity := func() (string, error) {
				id, _, err := i.ws.DiffIdentity(context.Background(), i.taskID, branchOf(7), "main")
				return id, err
			}
			before, errBefore := identity()
			tt.change(i)
			after, errAfter := identity()
			if errBefore == nil && errAfter == nil && before == after {
				t.Fatalf("both states have the identity %s", before)
			}
		})
	}
}

// handlers is a file with two places of the same shape: their names stand
// further from the changed line than the context of a diff reaches.
func handlers(read, del string) string {
	block := func(name, guard string) string {
		return "func " + name + "() {\n\ta\n\tb\n\tc\n" + guard + "\tdo()\n\td\n\te\n\tf\n}\n"
	}
	return block("Read", read) + block("Delete", del)
}

// onMain puts files on the default branch and rebases the task branch onto it.
func (i *identified) onMain(files map[string]string) {
	i.t.Helper()
	i.moveMain(files)
	i.host.git(i.t, i.worktree, "fetch", "--quiet", "origin")
	i.host.git(i.t, i.worktree, "rebase", "--quiet", "origin/main")
}

func TestDiffIdentityKnowsWhichOfTheSamePlacesChanged(t *testing.T) {
	t.Parallel()
	const guard = "\tif !isAdmin() { return }\n"
	i := newIdentified(t)
	i.onMain(map[string]string{"h.go": handlers("", "")})
	i.commit(map[string]string{"h.go": handlers("", guard)})
	approved := i.identity()

	i.onMain(map[string]string{"h.go": "// new\n// lines\n\n\n\n" + handlers("", "")})
	if got := i.identity(); got != approved {
		t.Errorf("a rebase that only shifts the lines: %s, want %s", got, approved)
	}
	i.commit(map[string]string{"h.go": "// new\n// lines\n\n\n\n" + handlers(guard, "")})
	if got := i.identity(); got == approved {
		t.Errorf("the guard moved to the other function and the identity stays %s", got)
	}
}

// git patch-id adds up the files and drops the name of a binary file that
// follows one, so the content of binary files has to be tied to their names.
func TestDiffIdentityTiesTheContentOfABinaryFileToItsName(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, attributes, ext, prefix string
	}{
		{name: "binary files", ext: ".bin", prefix: "\x00"},
		{name: "source files that the branch shows as binary", attributes: "*.go -diff\n", ext: ".go", prefix: "package "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			files := func(second, third string) map[string]string {
				return map[string]string{"a" + tt.ext: tt.prefix + "a", "b" + tt.ext: tt.prefix + second, "c" + tt.ext: tt.prefix + third}
			}
			if tt.attributes != "" {
				i.commit(map[string]string{".gitattributes": tt.attributes})
			}
			i.commit(files("b", "c"))
			before := i.identity()
			i.commit(files("c", "b"))
			if after := i.identity(); after == before {
				t.Fatalf("swapped content keeps the identity %s", after)
			}
		})
	}
}

// Changes whose old lines are read back from the file: each gives an identity
// that stays the same when it is computed again.
func TestDiffIdentityReadsEveryKindOfChange(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(i *identified){
		"the last line without a newline": func(i *identified) { i.commit(map[string]string{"code.txt": code + "end"}) },
		"a newline added at the end": func(i *identified) {
			i.onMain(map[string]string{"end.txt": "a\nb"})
			i.commit(map[string]string{"end.txt": "a\nb\n"})
		},
		"blank and windows lines": func(i *identified) {
			i.onMain(map[string]string{"w.txt": "a\r\n\r\n\nb\r\n"})
			i.commit(map[string]string{"w.txt": "a\r\n\r\n\nc\r\n"})
		},
		"a removed file": func(i *identified) {
			i.host.git(i.t, i.worktree, "rm", "--quiet", "other.txt")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: remove")
		},
		"a file that becomes a link": func(i *identified) {
			blob := strings.TrimSpace(i.host.git(i.t, i.worktree, "rev-parse", "HEAD:other.txt"))
			i.host.git(i.t, i.worktree, "update-index", "--cacheinfo", "120000,"+blob+",other.txt")
			i.host.git(i.t, i.worktree, "commit", "--quiet", "-m", "feat: link")
		},
		"lines that look like headers": func(i *identified) {
			i.commit(map[string]string{"code.txt": "@@ -1 +1 @@\nGIT binary patch\ndiff --git a/x b/x\n-- \n"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := newIdentified(t)
			before := i.identity()
			change(i)
			after := i.identity()
			if after == before || after != i.identity() {
				t.Fatalf("identities %s, %s", before, after)
			}
		})
	}
}

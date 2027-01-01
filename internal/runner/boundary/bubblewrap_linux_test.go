// SPDX-License-Identifier: Elastic-2.0

package boundary_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// realBox is the box of this host. A host that cannot build one skips the test,
// except in CI, where every one of these tests must run.
func realBox(t *testing.T) boundary.Boundary {
	t.Helper()
	box := boundary.New()
	err := box.Probe(t.Context())
	if err == nil {
		return box
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("no box in CI: %v", err)
	}
	t.Skipf("no box on this host: %v", err)
	return nil
}

func wait(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("waited for " + what)
		}
	}
}

func size(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

func TestABoxShowsOnlyWhatItLists(t *testing.T) {
	t.Parallel()
	sandbox := realBox(t)
	dir := t.TempDir()
	for _, name := range []string{"work", "read", "secret"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "file"), []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	work, read := filepath.Join(dir, "work"), filepath.Join(dir, "read")
	// A link below a readable directory is listed too, as the programs of mise are.
	link := filepath.Join(read, "link")
	if err := os.Symlink("file", link); err != nil {
		t.Fatal(err)
	}
	cmd, err := sandbox.Command(t.Context(), boundary.Box{Write: []string{work}, Read: []string{read, link}, Dir: work, Env: []string{"PATH=/usr/bin:/bin"}},
		"/bin/sh", "-c", `cat file `+read+`/file; cat `+dir+`/secret/file; echo x > `+read+`/file; echo new > made; test -e /run/systemd/system && echo systemd; true`)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cmd.Started()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	cmd.Close()
	if got := out.String(); got != "work\nread\n" {
		t.Errorf("output = %q", got)
	}
	if data, _ := os.ReadFile(filepath.Join(read, "file")); string(data) != "read\n" { //nolint:gosec // a file of the test
		t.Errorf("the read path was written: %q", data)
	}
	if size(filepath.Join(work, "made")) == 0 {
		t.Error("the write path was not written")
	}
}

func TestEndingABoxEndsEverythingInIt(t *testing.T) {
	t.Parallel()
	sandbox := realBox(t)
	dir := t.TempDir()
	// A process with its own session and an empty environment is not of the
	// process group of the agent and carries no mark of the run.
	script := `setsid env -i /bin/sh -c 'while true; do echo x >> beat; sleep 0.05; done' &
trap 'sleep 0.3; echo done > ended; exit 0' TERM
echo > ready
while true; do sleep 0.05; done`
	cmd, err := sandbox.Command(t.Context(), boundary.Box{Write: []string{dir}, Dir: dir, Env: []string{"PATH=/usr/bin:/bin"}}, "/bin/sh", "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cmd.Started()
	beat := filepath.Join(dir, "beat")
	wait(t, "the processes", func() bool { return size(beat) > 0 && size(filepath.Join(dir, "ready")) > 0 })
	cmd.Terminate()
	// The agent gets its time after SIGTERM.
	wait(t, "the end of the agent", func() bool { return size(filepath.Join(dir, "ended")) > 0 })
	cmd.Close()
	_ = cmd.Wait()
	before := size(beat)
	time.Sleep(300 * time.Millisecond)
	if after := size(beat); after != before {
		t.Errorf("a process of the box still runs: %d then %d bytes", before, after)
	}
}

func TestWhatIsHiddenStaysHiddenThroughLinks(t *testing.T) {
	t.Parallel()
	sandbox := realBox(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "real", "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "secrets", "token"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("real", link); err != nil {
		t.Fatal(err)
	}
	direct := filepath.Join(dir, "real")
	// The box reads under one name and hides under the other, both ways.
	for _, c := range [][2]string{{link, direct}, {direct, link}, {link, link}} {
		read, hidden := c[0], filepath.Join(c[1], "secrets")
		cmd, err := sandbox.Command(t.Context(), boundary.Box{Read: []string{read}, Hide: []string{hidden}, Dir: "/", Env: []string{"PATH=/usr/bin:/bin"}},
			"/bin/sh", "-c", "cat "+read+"/secrets/token 2>/dev/null; true")
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmd.Started()
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		cmd.Close()
		if out.String() != "" {
			t.Errorf("read %s, hidden %s: %q", read, hidden, out.String())
		}
	}
}

func TestProbeCutsAtCharacters(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("a", 199)
	path := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+prefix+"界 >&2\nexit 1\n"), 0o700); err != nil { //nolint:gosec // The probe runs this private test executable.
		t.Fatal(err)
	}
	err := (boundary.Bubblewrap{Program: path}).Probe(t.Context())
	var unavailable *boundary.Unavailable
	if !errors.As(err, &unavailable) || unavailable.Detail != prefix {
		t.Errorf("got %v", err)
	}
}

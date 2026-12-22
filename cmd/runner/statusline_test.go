// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// statusLine runs the command status-line with the given stdin.
func statusLine(t *testing.T, stdin string, args ...string) (stdout string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut}
	root := a.command()
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SilenceUsage, root.SilenceErrors = true, true
	root.SetArgs(append([]string{"status-line"}, args...))
	err = root.Execute()
	return out.String(), err
}

func TestStatusLineKeepsTheJSONOfClaudeCodeInAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "claude-status-line.json")
	in := `{"model":{"id":"m"},"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":` + "4102444800" + `}}}`
	stdout, err := statusLine(t, in+"\n", "--out", file)
	if err != nil || strings.TrimSpace(stdout) == "" {
		t.Fatalf("stdout %q, err %v: the command prints a short line for the status line", stdout, err)
	}
	got, err := os.ReadFile(file) //nolint:gosec // the path is from the test
	if err != nil || string(got) != in {
		t.Fatalf("file = %q, %v, want the JSON", got, err)
	}
	// The adapter reads that file: the limit of the five hour window comes from it.
	limits := agent.Claude{StatusLineFile: file}.Limits(t.Context())
	if len(limits) != 1 || limits[0].Window != "five_hour" || limits[0].LeftPercent == nil || *limits[0].LeftPercent != 75 || limits[0].ResetsAt == nil || limits[0].ResetsAt.Unix() != 4102444800 {
		t.Fatalf("limits = %+v", limits)
	}
	// The next call replaces the file and leaves no temporary file behind.
	if _, err := statusLine(t, `{"a":1,"rate_limits":{"seven_day":{"used_percentage":5}}}`, "--out", file); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 1 {
		t.Fatalf("directory = %v, want only the file", entries)
	}
}

func TestStatusLineKeepsTheLastReadingAgainstALineWithoutLimits(t *testing.T) {
	good := `{"rate_limits":{"seven_day":{"used_percentage":41,"resets_at":4102444800}}}`
	later := `{"rate_limits":{"seven_day":{"used_percentage":50,"resets_at":4102444800}}}`
	file := filepath.Join(t.TempDir(), "s.json")
	// Into a missing file a line without limits is written.
	if _, err := statusLine(t, `{"model":{"id":"m"}}`, "--out", file); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != `{"model":{"id":"m"}}` { //nolint:gosec // the path is from the test
		t.Fatalf("file = %q, want the line without limits", got)
	}
	// So is a line with limits over it.
	if _, err := statusLine(t, good, "--out", file); err != nil {
		t.Fatal(err)
	}
	past := time.Unix(1700000000, 0)
	if err := os.Chtimes(file, past, past); err != nil {
		t.Fatal(err)
	}
	// The first lines of a new session have no limits, or an empty or null object: the reading stays.
	for _, in := range []string{`{"model":{"id":"m"}}`, `{"rate_limits":null}`, `{"rate_limits":{}}`} {
		if _, err := statusLine(t, in, "--out", file); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(file); string(got) != good { //nolint:gosec // the path is from the test
			t.Fatalf("after %s file = %q, want the reading kept", in, got)
		}
	}
	if info, err := os.Stat(file); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("info = %v, %v: the reading keeps its time", info, err)
	}
	// A later line with limits replaces it.
	if _, err := statusLine(t, later, "--out", file); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != later { //nolint:gosec // the path is from the test
		t.Fatalf("file = %q, want the later reading", got)
	}
}

func TestStatusLineRefusesWhatIsNoJSONObject(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(file, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{``, `not json`, `[1,2]`, `"text"`, `{"a":` + strings.Repeat("1", 2<<20) + `}`} {
		if _, err := statusLine(t, in, "--out", file); err == nil {
			t.Errorf("input of %d bytes was taken", len(in))
		}
	}
	if got, _ := os.ReadFile(file); string(got) != `{"keep":true}` { //nolint:gosec // the path is from the test
		t.Fatalf("file = %q, want it unchanged", got)
	}
	if _, err := statusLine(t, `{}`); err == nil {
		t.Error("a call without --out worked")
	}
}

func TestStatusLineIsHiddenFromTheHelp(t *testing.T) {
	_, stdout, _ := run(t, nil, "--help")
	if strings.Contains(stdout, "status-line") {
		t.Fatalf("the help names the hidden command:\n%s", stdout)
	}
}

func TestStatusLineForQuotesThePaths(t *testing.T) {
	command, file := statusLineFor("/var/lib/it's here")
	if command == "" {
		t.Skip("no status line command on this system")
	}
	if file != "/var/lib/it's here/"+statusLineFileName || !strings.HasSuffix(command, ` status-line --out '/var/lib/it'\''s here/`+statusLineFileName+`'`) {
		t.Fatalf("command %q, file %q", command, file)
	}
}

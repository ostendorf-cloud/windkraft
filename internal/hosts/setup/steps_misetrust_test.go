// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// trustSetting finds each value of MISE_TRUSTED_CONFIG_PATHS: in a unit, a command, a Containerfile
// and the plist of launchd.
var trustSetting = regexp.MustCompile(`MISE_TRUSTED_CONFIG_PATHS(?:=|</key><string>)([^\s<` + "`" + `]+)`)

// checkTrust asserts that mise trusts the worktrees below the work directory and not the temporary
// folders of the runs: an agent puts foreign code there, and mise runs commands of a trusted file.
func checkTrust(t *testing.T, where, text, workDir string) {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskID, runID := uuid.New(), uuid.New()
	// below is a path of the workspace, moved to the work directory the text names.
	below := func(p string, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(ws.Root(), p)
		if err != nil {
			t.Fatal(err)
		}
		return path.Join(workDir, filepath.ToSlash(rel))
	}
	temp, worktree := below(ws.TempDir(runID)), below(ws.WorktreeDir(taskID))

	found := trustSetting.FindAllStringSubmatch(text, -1)
	if len(found) == 0 {
		t.Errorf("%s sets no MISE_TRUSTED_CONFIG_PATHS", where)
	}
	for _, m := range found {
		trusted := false
		for dir := range strings.SplitSeq(m[1], ":") {
			dir = path.Clean(dir) + "/"
			if strings.HasPrefix(temp+"/", dir) {
				t.Errorf("%s trusts %s, which holds the temporary folders of the runs", where, m[1])
			}
			trusted = trusted || strings.HasPrefix(worktree+"/", dir)
		}
		if !trusted {
			t.Errorf("%s does not trust the worktrees: %s", where, m[1])
		}
	}
}

func TestTheSetupDoesNotTrustTheTemporaryFoldersOfRuns(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	const workDir = "/var/lib/windkraft/work"
	checkTrust(t, "the unit", r.fake.Content(runnerUnit), workDir)
	var checks []string
	for _, c := range r.host.Commands() {
		if strings.Contains(c, "windkraft-runner check") {
			// The smoke run quotes each setting, and the whole command is quoted for the shell.
			checks = append(checks, strings.ReplaceAll(strings.ReplaceAll(c, `'\''`, ""), "'", ""))
		}
	}
	checkTrust(t, "the check of the runner", strings.Join(checks, "\n"), workDir)
}

func TestTheImageAndTheGuideDoNotTrustTheTemporaryFoldersOfRuns(t *testing.T) {
	t.Parallel()
	read := func(name ...string) string {
		data, err := os.ReadFile(filepath.Join(append([]string{"..", "..", ".."}, name...)...)) //nolint:gosec // a file of this repository
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	checkTrust(t, "the image", read("build", "runner", "Containerfile"), "/var/lib/windkraft-runner/work")
	for _, lang := range []string{".", "de"} {
		page := read("docs", lang, "02.guides", "3.run-a-runner.md")
		// The guide has a unit of systemd and a plist of launchd, each with a work directory of its own.
		_, unit, _ := strings.Cut(page, "```ini")
		unit, _, _ = strings.Cut(unit, "```")
		checkTrust(t, "the unit of the guide "+lang, unit, "/var/lib/windkraft-runner")
		_, plist, _ := strings.Cut(page, "```xml")
		plist, _, _ = strings.Cut(plist, "```")
		checkTrust(t, "the plist of the guide "+lang, plist, "/Users/example/.windkraft-runner")
	}
}

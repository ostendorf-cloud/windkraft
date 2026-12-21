// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestBriefStartsWithTheCoreRulesAndEndsWithThePathsOfTheSkills(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(brief)
	if !strings.HasPrefix(text, "# Core rules\n\nThe core rules of the test.\n\n") {
		t.Errorf("the brief does not start with the core rules:\n%s", text)
	}
	if !strings.HasSuffix(text, "\n# Rules of this step\n\nRead these skill files first. Their paths are absolute.\n\n- "+g.skillsFile()+"\n") {
		t.Errorf("the brief does not end with the paths of the skills:\n%s", text)
	}
	if !filepath.IsAbs(g.skillsFile()) {
		t.Error("the path is not absolute")
	}
	if _, err := os.Stat(g.skillsFile()); err != nil {
		t.Errorf("the listed skill file does not exist: %v", err)
	}
}

func TestAgentGetsTheSkillsDirectoryAndTheCommitIsReported(t *testing.T) {
	t.Setenv("WINDKRAFT_SKILLS_DIR", "/inherited")
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	out := g.srv.output(start.RunID)
	dir := filepath.Dir(filepath.Dir(filepath.Dir(g.skillsFile())))
	if !strings.Contains(out, "skills-dir="+dir+"\r\n") || strings.Contains(out, "/inherited") {
		t.Errorf("the agent does not see the checkout in WINDKRAFT_SKILLS_DIR:\n%s", out)
	}
	if !strings.Contains(out, "--add-dir "+dir) {
		t.Errorf("the agent may not read the checkout:\n%s", out)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if got := g.srv.startedCommit[start.RunID]; got != g.skillsCommit {
		t.Errorf("started frame carries the commit %q, want %q", got, g.skillsCommit)
	}
}

func TestRunWithAMissingSkillEndsBeforeTheAgent(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Skills.Names = []string{"windkraft-ghost"} })
	if fin.Error == nil || !strings.Contains(*fin.Error, "windkraft-ghost") || !strings.Contains(*fin.Error, "example/skills") {
		t.Fatalf("finished frame %+v", fin)
	}
	if fin.ExitCode != nil {
		t.Error("the agent ran")
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if g.srv.started[start.RunID] != 0 {
		t.Error("a started frame was sent")
	}
}

func TestRunWithAnUnknownRefEndsBeforeTheAgent(t *testing.T) {
	for _, ref := range []string{"v9.9.9", "main", strings.Repeat("b", 40)} {
		t.Run(ref, func(t *testing.T) {
			g := newRig(t)
			_, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Skills.Ref = ref })
			if fin.Error == nil || !strings.Contains(*fin.Error, ref) || !strings.Contains(*fin.Error, "https://github.com/example/skills") {
				t.Errorf("error %q does not name the repository and the ref", deref(fin.Error))
			}
			if fin.ExitCode != nil {
				t.Error("the agent ran")
			}
		})
	}
}

func TestRunWithACommitAsThePin(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Skills.Ref = g.skillsCommit })
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if got := g.srv.startedCommit[start.RunID]; got != g.skillsCommit {
		t.Errorf("commit %q, want %q", got, g.skillsCommit)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

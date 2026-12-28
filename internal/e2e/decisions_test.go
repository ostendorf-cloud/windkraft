// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// A run indexes the default branch of its repository. A search then finds a
// record by a word of its body, and the next brief names it.
func TestARunIndexesTheDecisionRecords(t *testing.T) {
	w := newWorld(t, 1)
	seed := filepath.Join(t.TempDir(), "seed")
	testutil.Git(t, t.TempDir(), "clone", "--quiet", w.bare, seed)
	for name, content := range map[string]string{
		"CONCEPT.md":                 "# Shop\n\nA shop.\n",
		"decisions/0001-cursor.md":   "---\nstatus: accepted\ndate: 2026-03-02\n---\n\n# Page with a cursor\n\n## Context\n\nOffsets skip rows.\n\n## Decision\n\nA quetzal of a cursor.\n",
		"decisions/0002-no-front.md": "# No front matter\n",
	} {
		path := filepath.Join(seed, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Git(t, seed, "add", "--all")
	testutil.Git(t, seed, "-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "records")
	testutil.Git(t, seed, "push", "--quiet", "origin", "HEAD:main")

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := cli.NewClient(cli.Config{Server: "http://" + w.addr, Token: cli.Secret(secret)}, "e2e")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	w.script(ok(questionsResult), ok(questionsResult))
	first := w.newTask("Add cursor pagination")
	w.waitAt(first.Id, "answers", "waiting_for_person")

	page, err := c.DecisionPage(ctx, cli.DecisionFilter{Words: "quetzal"}, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Title != "Page with a cursor" || page.Items[0].Number != 1 {
		t.Fatalf("search = %+v", page.Items)
	}
	concept, err := c.GetProjectConcept(ctx, w.project.Id)
	if err != nil {
		t.Fatal(err)
	}
	if concept.Concept == nil || concept.Skipped == nil || len(*concept.Skipped) != 1 {
		t.Errorf("concept = %+v", concept)
	}

	second := w.newTask("Add a filter")
	w.waitAt(second.Id, "answers", "waiting_for_person")
	if brief := w.brief(2); !strings.Contains(brief, "0001 Page with a cursor") || !strings.Contains(brief, "`CONCEPT.md`") {
		t.Errorf("the next brief lacks the records:\n%s", brief)
	}
}

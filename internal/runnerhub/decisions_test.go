// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func indexFrame(run uuid.UUID, repository, commit string, numbers ...string) wire.RepositoryIndex {
	f := wire.RepositoryIndex{
		Type: wire.TypeRepositoryIndex, RunID: run, RepositoryURL: repository,
		Commit: strings.Repeat(commit, 40), Skipped: []wire.SkippedFile{},
	}
	for _, name := range numbers {
		f.Files = append(f.Files, wire.IndexFile{
			Path:    "decisions/" + name + ".md",
			Content: fmt.Sprintf("---\nstatus: accepted\n---\n\n# %s\n", name),
		})
	}
	return f
}

// records lists the stored records as "<repository> <path>".
func (e *env) records() []string {
	e.t.Helper()
	var out []string
	if err := e.pool.QueryRow(e.t.Context(),
		`SELECT coalesce(array_agg(repository_key || ' ' || path ORDER BY repository_key, path), '{}') FROM decision_records`).Scan(&out); err != nil {
		e.t.Fatalf("records: %v", err)
	}
	return out
}

func TestRepositoryIndexIsStoredForTheRunsOwnRepositories(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	other, _ := e.addRunner("other", true)
	wf := e.queryID(`SELECT workflow_id FROM projects LIMIT 1`)
	global := e.queryID(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('g', 'https://github.com/o/global', $1) RETURNING id`, wf)
	e.exec(`UPDATE settings SET decisions_project_id = $1`, global)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	send := func(f wire.RepositoryIndex) {
		t.Helper()
		c.sendJSON(f)
		recv(t, e.handled, "repository_index")
	}
	own := "https://github.com/o/r"
	send(indexFrame(s.RunID, own, "a", "0001-a", "0001-b", "0002-c"))
	send(indexFrame(s.RunID, "https://github.com/o/global", "a", "0001-g"))
	send(indexFrame(s.RunID, "https://github.com/o/stranger", "a", "0001-s"))
	want := []string{
		"o__global decisions/0001-g.md",
		"o__r decisions/0001-a.md", "o__r decisions/0001-b.md", "o__r decisions/0002-c.md",
	}
	if got := e.records(); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
	if n := e.bus.count(events.KindProject, e.queryID(`SELECT id FROM projects WHERE name = 'p'`)); n == 0 {
		t.Error("no project event")
	}

	kept := e.queryID(`SELECT id FROM decision_records WHERE path = 'decisions/0001-a.md'`)
	send(indexFrame(s.RunID, own, "b", "0001-a", "0003-d"))
	want = []string{"o__global decisions/0001-g.md", "o__r decisions/0001-a.md", "o__r decisions/0003-d.md"}
	if got := e.records(); !slices.Equal(got, want) {
		t.Errorf("after the second report: %q, want %q", got, want)
	}
	if got := e.queryID(`SELECT id FROM decision_records WHERE path = 'decisions/0001-a.md'`); got != kept {
		t.Error("a record got a new ID")
	}

	// A run of another runner reports nothing.
	foreign := e.seedRun(other, "running")
	send(indexFrame(foreign.RunID, own, "c", "0009-x"))
	if got := e.records(); !slices.Equal(got, want) {
		t.Errorf("after the report of another runner: %q", got)
	}
}

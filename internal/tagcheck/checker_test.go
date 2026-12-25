// SPDX-License-Identifier: Elastic-2.0

package tagcheck

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// fakeGitHub is a repository as a graph of commits.
type fakeGitHub struct {
	parents map[string][]string
	tags    []githubapp.Tag
	pulls   map[int]string // the merge commit, "" while open; a missing one is unreadable
	// fail is the error of the next calls, failures how many get it.
	fail     error
	failures int
	// during runs once in the next call.
	during   func()
	requests int
}

func (f *fakeGitHub) call() error {
	f.requests++
	if run := f.during; run != nil {
		f.during = nil
		run()
	}
	if f.failures > 0 {
		f.failures--
		return f.fail
	}
	return nil
}

func (f *fakeGitHub) VersionTags(context.Context, string, string) ([]githubapp.Tag, int, error) {
	if err := f.call(); err != nil {
		return nil, 1, err
	}
	return f.tags, 1, nil
}

func (f *fakeGitHub) MergeCommit(_ context.Context, _, _ string, number int) (string, error) {
	if err := f.call(); err != nil {
		return "", err
	}
	sha, ok := f.pulls[number]
	if !ok {
		return "", githubapp.ErrUnreadable
	}
	return sha, nil
}

func (f *fakeGitHub) Contains(_ context.Context, _, _, commit, tagCommit string) (bool, error) {
	if err := f.call(); err != nil {
		return false, err
	}
	if _, ok := f.parents[commit]; !ok {
		return false, githubapp.ErrUnreadable
	}
	seen := map[string]bool{}
	open := []string{tagCommit}
	for len(open) > 0 {
		c := open[0]
		open = open[1:]
		if c == commit {
			return true, nil
		}
		if !seen[c] {
			seen[c] = true
			open = append(open, f.parents[c]...)
		}
	}
	return false, nil
}

// line adds commits in one line after parent, "" for a root.
func (f *fakeGitHub) line(parent string, commits ...string) {
	for _, c := range commits {
		if parent == "" {
			f.parents[c] = nil
		} else {
			f.parents[c] = []string{parent}
		}
		parent = c
	}
}

func (f *fakeGitHub) tag(name, sha string) {
	f.tags = append(f.tags, githubapp.Tag{Name: name, SHA: sha})
}

type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	github  *fakeGitHub
	checker *Checker
	project uuid.UUID
	now     time.Time
	numbers int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	e := &env{t: t, pool: pool, now: time.Now(), github: &fakeGitHub{parents: map[string][]string{}, pulls: map[int]string{}}}
	e.exec(`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ci","type":"check"}]}')`)
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow' RETURNING id`,
	).Scan(&e.project); err != nil {
		t.Fatal(err)
	}
	e.restart()
	return e
}

// restart is a new checker, as after a restart of the server.
func (e *env) restart() {
	e.checker = New(Options{
		Pool: e.pool, GitHub: e.github, Bus: events.NewMemory(), Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return e.now },
	})
}

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
}

// task inserts a done task. An empty url or released is none.
func (e *env) task(url, released, target string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(),
		`INSERT INTO tasks (project_id, title, state, created_by, pull_request_url, released_in, target_release)
		 VALUES ($1, 'task', 'done', 'agent', NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, '')) RETURNING id`,
		e.project, url, released, target).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// merged inserts a task of the version whose pull request merged as the commit.
func (e *env) merged(version, commit string) uuid.UUID {
	e.t.Helper()
	e.numbers++
	e.github.pulls[e.numbers] = commit
	return e.task(fmt.Sprintf("https://github.com/Example/Shop/pull/%d", e.numbers), version, "")
}

// ask publishes the version and asks for its check.
func (e *env) ask(version string) {
	e.t.Helper()
	e.exec(`INSERT INTO project_releases (project_id, version, published_at) VALUES ($1, $2, now()) ON CONFLICT DO NOTHING`, e.project, version)
	if _, err := sqlcgen.New(e.pool).RequestTagCheck(e.t.Context(), sqlcgen.RequestTagCheckParams{ProjectID: e.project, Version: version, Renew: true}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) expectState(state, reason string) {
	e.t.Helper()
	got, err := sqlcgen.New(e.pool).GetReleaseTagCheck(e.t.Context(), sqlcgen.GetReleaseTagCheckParams{ProjectID: e.project, Version: "0.9.0"})
	if err != nil {
		e.t.Fatal(err)
	}
	if got.TagCheckState != state || got.TagCheckReason != reason {
		e.t.Errorf("check = %s %q, want %s %q", got.TagCheckState, got.TagCheckReason, state, reason)
	}
}

// tagOf is the stored result of a task: the tag, "none" without one, else the
// reason it was not checked, and "unseen" without a result.
func (e *env) tagOf(id uuid.UUID) string {
	e.t.Helper()
	var out string
	err := e.pool.QueryRow(e.t.Context(),
		`SELECT COALESCE((SELECT CASE WHEN reason <> '' THEN reason ELSE COALESCE(tag_version, 'none') END
		 FROM task_tag_checks WHERE task_id = $1), 'unseen')`, id).Scan(&out)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) expectTags(want map[uuid.UUID]string) {
	e.t.Helper()
	got := map[uuid.UUID]string{}
	for id := range want {
		got[id] = e.tagOf(id)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		e.t.Errorf("tags of the tasks (-want +got):\n%s", diff)
	}
}

func TestLowestTag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// main: a1 (0.8.0) a2 a3 (0.9.0) a4 (0.10.0) a5; a patch branch of 0.8.0:
	// b1 (0.8.1). A pre-release on a2 and a prefixed tag do not count.
	e.github.line("", "a0000001", "a0000002", "a0000003", "a0000004", "a0000005")
	e.github.line("a0000001", "b0000001")
	e.github.tag("v0.8.0", "a0000001")
	e.github.tag("0.8.1", "b0000001")
	e.github.tag("v0.9.0-rc.1", "a0000002")
	e.github.tag("api/v0.8.2", "a0000002")
	e.github.tag("0.9.0", "a0000001") // v0.9.0 counts
	e.github.tag("v0.9.0", "a0000003")
	e.github.tag("0.10.0", "a0000004")
	want := map[uuid.UUID]string{
		e.merged("0.9.0", "a0000002"): "0.9.0",
		e.merged("0.9.0", "a0000001"): "0.8.0",
		e.merged("0.9.0", "a0000004"): "0.10.0",
		e.merged("0.9.0", "a0000005"): "none",
		// Only the patch branch has it, which is not an ancestor of 0.9.0.
		e.merged("0.9.0", "b0000001"): "0.8.1",
		// GitHub does not know the commit or the pull request.
		e.merged("0.9.0", "f0000001"): "unreadable",
		e.merged("0.9.0", ""):         "not_merged",
		e.task("", "0.9.0", ""):       "no_pull_request",
		e.task("https://github.com/example/other/pull/1", "0.9.0", ""):  "other_repository",
		e.task("https://github.com/example/shop/pull/999", "0.9.0", ""): "unreadable",
		// Finished, not contained: planned for the version and released in none.
		e.task("https://github.com/example/shop/pull/1", "", "0.9.0"): "0.9.0",
		// Released in another version.
		e.task("https://github.com/example/shop/pull/1", "0.10.0", "0.9.0"): "unseen",
	}
	e.ask("0.9.0")
	e.checker.pass(t.Context())
	e.expectState("done", "")
	e.expectTags(want)
}

func TestRequestsOnALinearHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const tags, tasks = 30, 20
	parent := ""
	for i := range tags {
		sha := fmt.Sprintf("aaaa%04d", i)
		e.github.line(parent, fmt.Sprintf("bbbb%04d", i), sha)
		e.github.tag(fmt.Sprintf("v1.%d.0", i), sha)
		parent = sha
	}
	var ids []uuid.UUID
	commit := "aaaa0028"
	for i := range tasks {
		next := fmt.Sprintf("cccc%04d", i)
		e.github.line(commit, next)
		commit = next
		ids = append(ids, e.merged("1.29.0", next))
	}
	e.github.parents["aaaa0029"] = []string{"bbbb0029", commit}
	e.ask("1.29.0")
	e.checker.pass(t.Context())
	for _, id := range ids {
		if got := e.tagOf(id); got != "1.29.0" {
			t.Fatalf("tag = %s", got)
		}
	}
	// The tags, one merge commit and two comparisons per task, and once the
	// comparisons of the tags with the one below.
	if most := 1 + 3*tasks + tags; e.github.requests > most {
		t.Errorf("%d requests, want at most %d", e.github.requests, most)
	}
}

func TestWholeCheckFails(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		fail   error
		reason string
	}{
		"not installed": {githubapp.ErrNotInstalled, "not_installed"},
		"no permission": {githubapp.ErrNoPermission, "no_permission"},
		"unreadable":    {githubapp.ErrUnreadable, "unreadable"},
		"too many tags": {githubapp.ErrTooManyTags, "too_large"},
		"no tag":        {nil, "no_tag"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.github.line("", "a0000001")
			e.github.tag("v0.8.0", "a0000001")
			id := e.merged("0.9.0", "a0000001")
			if test.fail != nil {
				e.github.fail, e.github.failures = test.fail, 1
			}
			e.ask("0.9.0")
			e.checker.pass(t.Context())
			e.expectState("failed", test.reason)
			e.expectTags(map[uuid.UUID]string{id: "unseen"})
		})
	}
}

func TestTooManyRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.github.line("", "a0000001")
	e.github.tag("v0.9.0", "a0000001")
	// No tag has the commits, so each costs a merge commit and a comparison.
	for i := range maxRequests/2 + 1 {
		sha := fmt.Sprintf("b%07d", i)
		e.github.line("", sha)
		e.merged("0.9.0", sha)
	}
	e.ask("0.9.0")
	e.checker.pass(t.Context())
	e.expectState("failed", "too_large")
	if e.github.requests != maxRequests {
		t.Errorf("%d requests, want %d", e.github.requests, maxRequests)
	}
}

func TestLimitResumes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.github.line("", "a0000001", "a0000002")
	e.github.tag("v0.9.0", "a0000002")
	id := e.merged("0.9.0", "a0000001")
	until := e.now.Add(10 * time.Minute)
	e.ask("0.9.0")
	// The limit comes with the comparison, after the tags and the merge commit.
	e.github.during = func() {
		e.github.during = func() {
			e.github.during = func() { e.github.fail, e.github.failures = &githubapp.LimitError{Until: until}, 1 }
		}
	}
	if next := e.checker.pass(t.Context()); !next.Equal(until) {
		t.Fatalf("next = %v, want %v", next, until)
	}
	e.expectState("pending", "")
	before := e.github.requests
	e.checker.pass(t.Context())
	if e.github.requests != before {
		t.Error("a request went out before the limit ended")
	}
	e.now = until
	e.checker.pass(t.Context())
	e.expectState("done", "")
	e.expectTags(map[uuid.UUID]string{id: "0.9.0"})
	if got := e.github.requests - before; got != 1 {
		t.Errorf("%d requests after the limit, want 1: what was learned is kept", got)
	}
}

func TestNoAnswerIsTriedThreeMoreTimes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.github.fail, e.github.failures = errors.New("GitHub does not answer the tags"), 10
	e.ask("0.9.0")
	for i := range maxRetries {
		next := e.checker.pass(t.Context())
		if want := e.now.Add(retryDelay); !next.Equal(want) {
			t.Fatalf("try %d: next = %v, want %v", i+1, next, want)
		}
		e.expectState("pending", "")
		e.now = next
	}
	e.checker.pass(t.Context())
	e.expectState("failed", "unreadable")
}

func TestRepositoryChangedDuringTheCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.github.line("", "a0000001")
	e.github.tag("v0.9.0", "a0000001")
	id := e.merged("0.9.0", "a0000001")
	e.ask("0.9.0")
	e.github.during = func() {
		e.exec(`UPDATE projects SET repository_url = 'https://github.com/example/moved' WHERE id = $1`, e.project)
	}
	e.checker.pass(t.Context())
	// Nothing of the old repository is saved, and the check runs again.
	e.expectState("pending", "")
	e.expectTags(map[uuid.UUID]string{id: "unseen"})
	e.checker.pass(t.Context())
	e.expectState("done", "")
	e.expectTags(map[uuid.UUID]string{id: "other_repository"})
}

func TestPendingCheckSurvivesARestart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.github.line("", "a0000001")
	e.github.tag("v0.9.0", "a0000001")
	id := e.merged("0.9.0", "a0000001")
	e.ask("0.9.0")
	e.restart()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	bus := e.checker.bus.Subscribe(ctx)
	go func() {
		defer close(done)
		e.checker.Run(ctx)
	}()
	select {
	case <-bus:
	case <-time.After(30 * time.Second):
		t.Error("no event of a finished check")
	}
	cancel()
	<-done
	e.expectState("done", "")
	e.expectTags(map[uuid.UUID]string{id: "0.9.0"})
}

func TestVersionTags(t *testing.T) {
	t.Parallel()
	var tags []githubapp.Tag
	for _, name := range []string{"v0.10.0", "0.9.0", "v0.9.0", "1.0", "v01.0.0", "V1.0.0", "v1.0.0+build", "release-1.0.0", "2.0.0"} {
		tags = append(tags, githubapp.Tag{Name: name, SHA: name})
	}
	var got []string
	for _, v := range versionTags(tags) {
		got = append(got, v.sha)
	}
	if want := []string{"v0.9.0", "v0.10.0", "2.0.0"}; !slices.Equal(got, want) {
		t.Errorf("version tags = %v, want %v", got, want)
	}
}

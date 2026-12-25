// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/tagcheck"
)

func (e *env) checkRelease(project uuid.UUID, version string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/projects/"+project.String()+"/releases/"+version+"/check", nil)
}

// withPull is a finished task with a pull request of the stand-in.
func (e *env) withPull(project uuid.UUID, release, pull string) uuid.UUID {
	e.t.Helper()
	id := e.doneTask(project, time.Now().Add(-time.Hour), false)
	e.exec("UPDATE tasks SET pull_request_url = 'https://github.com/example/shop/pull/' || $2::text WHERE id = $1", id, pull)
	e.target(release, id)
	return id
}

func TestPublishAsksForATagCheck(t *testing.T) {
	t.Parallel()
	var wakes atomic.Int32
	e := newEnvOptions(t, nil, nil, nil, nil, httpserver.WithTagCheck(func() { wakes.Add(1) }))
	_, project := e.taskFlow()

	got := e.publish(project.Id, "0.9.0", nil).TagCheck
	if !got.Available || got.State != gen.ReleaseTagCheckStatePending || wakes.Load() != 1 {
		t.Errorf("after publishing = %+v, %d wakes", got, wakes.Load())
	}
	// While a check is pending, a request changes nothing.
	decode[gen.ReleaseDetail](t, e.checkRelease(project.Id, "0.9.0"), http.StatusOK)
	if wakes.Load() != 1 {
		t.Errorf("a pending check was asked again, %d wakes", wakes.Load())
	}
	e.exec("UPDATE project_releases SET tag_check_state = 'failed', tag_check_reason = 'no_tag', tag_checked_at = now()")
	failed := e.release(project.Id, "0.9.0").TagCheck
	if failed.State != gen.ReleaseTagCheckStateFailed || failed.Reason == nil || *failed.Reason != "no_tag" || failed.CheckedAt == nil {
		t.Errorf("failed check = %+v", failed)
	}
	if again := e.publish(project.Id, "0.9.0", nil).TagCheck; again.State != gen.ReleaseTagCheckStatePending || again.Reason != nil {
		t.Errorf("after a repeat = %+v", again)
	}
	open := e.release(project.Id, "1.0.0").TagCheck
	if open.State != gen.ReleaseTagCheckStateNone || open.Counts.Matching+open.Counts.Different+open.Counts.NotChecked != 0 {
		t.Errorf("an unpublished release = %+v", open)
	}
	p := expectProblem(t, e.checkRelease(project.Id, "1.0.0"), http.StatusConflict, gen.InvalidState)
	if deref(p.Detail) != "The version is not published" {
		t.Errorf("detail = %q", deref(p.Detail))
	}
	expectProblem(t, e.checkRelease(uuid.New(), "1.0.0"), http.StatusNotFound, gen.NotFound)
}

func TestTagCheckWithoutTheApp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	got := e.publish(project.Id, "0.9.0", nil).TagCheck
	if got.Available || got.State != gen.ReleaseTagCheckStateNone {
		t.Errorf("published without the App = %+v", got)
	}
	p := expectProblem(t, e.checkRelease(project.Id, "0.9.0"), http.StatusConflict, gen.InvalidState)
	if deref(p.Detail) != "The server has no GitHub App to read the tags with" {
		t.Errorf("detail = %q", deref(p.Detail))
	}
}

// A check shows both kinds of difference and changes nothing of a task, and
// another repository drops what was seen.
func TestTagCheckShowsDifferences(t *testing.T) {
	t.Parallel()
	stub := githubstub.New(githubstub.Config{})
	api := httptest.NewServer(stub.Handler())
	t.Cleanup(api.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var checker *tagcheck.Checker
	var wake func()
	e := newEnvOptions(t, nil, nil, nil, nil, httpserver.WithTagCheck(func() { wake() }))
	checker = tagcheck.New(tagcheck.Options{
		Pool: e.pool, Bus: e.bus, Logger: slog.New(slog.DiscardHandler),
		GitHub: githubapp.New(githubapp.Options{AppID: "1", Key: key, APIURL: api.URL}),
	})
	wake = checker.Wake
	_, project := e.taskFlow()
	e.exec("UPDATE projects SET repository_url = 'https://github.com/example/shop' WHERE id = $1", project.Id)
	stub.SetReleases("example", "shop", githubstub.Releases{
		Commits: []string{"aaaaaaa1", "aaaaaaa2", "aaaaaaa3"},
		Tags:    []githubstub.Tag{{Name: "v0.9.0", SHA: "aaaaaaa2"}, {Name: "v0.10.0", SHA: "aaaaaaa3"}},
		PullRequests: []githubstub.PullRequest{
			{Number: 1, Merged: true, MergeCommitSHA: "aaaaaaa1"},
			{Number: 2, Merged: true, MergeCommitSHA: "aaaaaaa3"},
		},
	})
	matching := e.withPull(project.Id, "0.9.0", "1")
	later := e.withPull(project.Id, "0.9.0", "2")
	// Finished after the publication, although the tag has it.
	missed := e.withPull(project.Id, "0.9.0", "1")
	e.exec("UPDATE tasks SET state_changed_at = now() + interval '1 hour' WHERE id = $1", missed)
	e.publish(project.Id, "0.9.0", nil)
	before := [][2]string{e.releaseOf(matching), e.releaseOf(later), e.releaseOf(missed)}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	var got gen.ReleaseTagCheck
	for end := time.Now().Add(30 * time.Second); got.State != gen.ReleaseTagCheckStateDone; time.Sleep(20 * time.Millisecond) {
		if got = e.release(project.Id, "0.9.0").TagCheck; time.Now().After(end) {
			t.Fatalf("the check did not finish: %+v", got)
		}
	}
	if got.Counts.Matching != 1 || got.Counts.Different != 2 || got.Counts.NotChecked != 0 || len(got.Differences) != 2 {
		t.Fatalf("result = %+v", got)
	}
	released, contained := got.Differences[0], got.Differences[1]
	if released.TaskId != later || released.ReleasedIn == nil || *released.ReleasedIn != "0.9.0" || released.TagVersion == nil || *released.TagVersion != "0.10.0" {
		t.Errorf("released in another tag = %+v", released)
	}
	if contained.TaskId != missed || contained.ReleasedIn != nil || contained.TagVersion == nil || *contained.TagVersion != "0.9.0" {
		t.Errorf("finished, not contained = %+v", contained)
	}
	for i, id := range []uuid.UUID{matching, later, missed} {
		if after := e.releaseOf(id); after != before[i] {
			t.Errorf("the check changed task %d from %q to %q", i, before[i], after)
		}
	}

	// Another branch keeps the result, another repository drops it.
	e.exec("UPDATE tasks SET state = 'done' WHERE project_id = $1", project.Id)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"default_branch": "trunk"}), http.StatusOK)
	if got := e.release(project.Id, "0.9.0").TagCheck; got.State != gen.ReleaseTagCheckStateDone {
		t.Errorf("after another branch = %+v", got)
	}
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"repository_url": "https://github.com/example/moved"}), http.StatusOK)
	if got := e.release(project.Id, "0.9.0").TagCheck; got.State != gen.ReleaseTagCheckStateNone || got.CheckedAt != nil {
		t.Errorf("after another repository = %+v", got)
	}
	var rows int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM task_tag_checks").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d results of the tasks are left: %v", rows, err)
	}
}

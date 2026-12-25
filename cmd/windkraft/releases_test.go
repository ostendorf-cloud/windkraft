// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// releaseFake answers the release calls on top of the fake server.
func releaseFake(t *testing.T) (*fakeServer, map[string]string) {
	t.Helper()
	f, srv := newFake(t)
	planned, shipped := "0.10.0", "0.9.0"
	task := summary(42, task42, "Ship it")
	task.TargetRelease, task.ReleasedIn = &planned, &shipped
	later, dropped, why := "next", summary(7, task42, "Later"), "too\nlarge"
	moved := summary(8, task42, "Moved on")
	moved.TargetRelease = &later
	detail := gen.ReleaseDetail{
		MovedOut: []gen.MovedOutTask{
			{Task: moved, MovedAt: created, MovedBy: gen.TaskHoldAuthor{ByOrchestrator: true}, Reason: &why},
			{Task: dropped, MovedAt: created, MovedBy: gen.TaskHoldAuthor{User: &gen.User{GithubLogin: "octocat"}}},
		},
		Release: "0.9.0", PublishedAt: &created, Counts: gen.ReleaseCounts{Done: 1, Waiting: 2},
		Groups: gen.ReleaseGroups{Done: []gen.TaskSummary{task}, Waiting: []gen.TaskSummary{summary(3, task42, "Open")}},
	}
	reply := func(w http.ResponseWriter, v any) bool {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
		return true
	}
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/v1/releases":
			list := gen.ProjectReleaseList{Items: []gen.ProjectRelease{}}
			if r.URL.Query().Get("cursor") == "" {
				next := "second"
				list.NextCursor = &next
				list.Items = append(list.Items, gen.ProjectRelease{ProjectId: shopID, ProjectName: "shop-api", Release: "next", Counts: gen.ReleaseCounts{Done: 1, Running: 1}})
			} else {
				list.Items = append(list.Items, gen.ProjectRelease{ProjectId: shopID, ProjectName: "web\nshop", Release: "0.9.0", PublishedAt: &created})
			}
			return reply(w, list)
		case r.URL.Path == "/v1/tasks/target-release":
			return reply(w, gen.TargetReleaseResult{Items: []gen.TaskSummary{summary(42, task42, "Ship it")}})
		case r.URL.Path == "/v1/projects/"+shopID.String()+"/releases":
			return reply(w, gen.ReleaseList{Items: []gen.Release{{Release: "next", Counts: gen.ReleaseCounts{Done: 1, Running: 1}}}})
		case strings.HasPrefix(r.URL.Path, "/v1/projects/"+shopID.String()+"/releases/"):
			return reply(w, detail)
		}
		return false
	}
	return f, map[string]string{cli.EnvServer: srv.URL, cli.EnvToken: secret}
}

func TestReleasesCommands(t *testing.T) {
	t.Parallel()
	f, env := releaseFake(t)

	for _, tt := range []struct {
		name, method, path, body string
		args, want               []string
	}{
		{
			name: "list", args: []string{"releases", "list", "--project", "shop-api"},
			method: http.MethodGet, path: "/releases", want: []string{"next", "1 of 2"},
		},
		{
			name: "list of all projects", args: []string{"releases", "list"},
			method: http.MethodGet, path: "/v1/releases",
			want: []string{"PROJECT", "shop-api", "1 of 2", "web shop", "2026-12-19T10:00:00Z"},
		},
		{
			name: "show drops the v", args: []string{"releases", "show", "--project", "shop-api", "v0.9.0"},
			method: http.MethodGet, path: "/releases/0.9.0",
			want: []string{
				"1 of 3 done", "published 2026-12-19T10:00:00Z", "not checked against the tag", "0.9.0 (planned 0.10.0)", "Waiting (2)", "showing 1 of 2",
				"Moved out (2)", "orchestrator", "too large", "octocat", "no reason recorded",
			},
		},
		{
			name: "publish now", args: []string{"releases", "publish", "--project", "shop-api", "v0.9.0"},
			method: http.MethodPost, path: "/releases/0.9.0/publish", body: `{}`, want: []string{"1 of 3 done"},
		},
		{
			name: "publish at a time", args: []string{"releases", "publish", "--project", "shop-api", "0.9.0", "--published-at", "2026-12-22T09:00:00Z"},
			method: http.MethodPost, path: "/releases/0.9.0/publish", body: `{"published_at":"2026-12-22T09:00:00Z"}`,
		},
		{
			name: "target", args: []string{"tasks", "target", "42", "--release", "v0.9.0"},
			method: http.MethodPost, path: "/tasks/target-release",
			body: `{"target_release":"0.9.0","task_ids":["` + task42.String() + `"]}`, want: []string{"Planned task #42 for 0.9.0"},
		},
		{
			name: "clear", args: []string{"tasks", "target", "42", "--clear"},
			method: http.MethodPost, path: "/tasks/target-release",
			body: `{"target_release":null,"task_ids":["` + task42.String() + `"]}`, want: []string{"out of its release"},
		},
		{
			name: "list by release", args: []string{"tasks", "list", "--release", "next"},
			method: http.MethodGet, path: "/tasks", want: []string{"RELEASE"},
		},
	} {
		res := run(t, env, "", tt.args...)
		if res.code != 0 {
			t.Fatalf("%s: code %d: %s", tt.name, res.code, res.errOut)
		}
		last := f.last()
		if last.Method != tt.method || !strings.HasSuffix(last.URL.Path, tt.path) {
			t.Errorf("%s: called %s %s", tt.name, last.Method, last.URL.Path)
		}
		if tt.body != "" && strings.TrimSpace(f.lastBody()) != tt.body {
			t.Errorf("%s: body %s, want %s", tt.name, f.lastBody(), tt.body)
		}
		for _, want := range tt.want {
			if !strings.Contains(res.out, want) {
				t.Errorf("%s: output lacks %q:\n%s", tt.name, want, res.out)
			}
		}
		if tt.name == "list by release" && last.URL.Query().Get("release") != "next" {
			t.Errorf("query = %s", last.URL.RawQuery)
		}
	}
}

func TestReleasesUsageErrors(t *testing.T) {
	t.Parallel()
	_, env := releaseFake(t)
	for _, args := range [][]string{
		{"tasks", "target", "42"},
		{"tasks", "target", "42", "--release", "next", "--clear"},
		{"tasks", "target", "42", "--release", "0.9"},
		{"tasks", "create", "--project", "shop-api", "--title", "t", "--release", "soon"},
		{"tasks", "list", "--release", "1.0.0-rc.1"},
		{"tasks", "list", "--attention", "--release", "next"},
		{"releases", "show", "0.9.0"},
		{"releases", "publish", "0.9.0"},
		{"releases", "list", "--project", ""},
		{"releases", "list", "--project="},
		{"releases", "publish", "--project", "shop-api", "next"},
		{"releases", "publish", "--project", "shop-api", "0.9.0", "--published-at", "today"},
	} {
		if res := run(t, env, "", args...); res.code != 2 {
			t.Errorf("%v: code %d, want 2: %s%s", args, res.code, res.out, res.errOut)
		}
	}
}

func TestReleasesListJSON(t *testing.T) {
	t.Parallel()
	f, env := releaseFake(t)

	res := run(t, env, "", "releases", "list", "-o", "json")
	var all []gen.ProjectRelease
	if err := json.Unmarshal([]byte(res.out), &all); err != nil || res.code != 0 {
		t.Fatalf("code %d: %v: %s%s", res.code, err, res.out, res.errOut)
	}
	if len(all) != 2 || all[0].ProjectName != "shop-api" || all[0].ProjectId != shopID {
		t.Errorf("releases = %+v", all)
	}
	res = run(t, env, "", "releases", "list", "--project", "shop-api")
	if res.code != 0 || strings.Contains(res.out, "PROJECT") || !strings.HasPrefix(res.out, "RELEASE") {
		t.Errorf("with a project: code %d:\n%s", res.code, res.out)
	}

	f.answer = func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		return true
	}
	if res := run(t, env, "", "releases", "list", "-o", "json"); strings.TrimSpace(res.out) != "[]" {
		t.Errorf("no releases = %q", res.out)
	}
}

func TestReleasesShowJSONHasWhatWasMovedOut(t *testing.T) {
	t.Parallel()
	_, env := releaseFake(t)
	res := run(t, env, "", "releases", "show", "--project", "shop-api", "0.9.0", "-o", "json")
	var out gen.ReleaseDetail
	if err := json.Unmarshal([]byte(res.out), &out); err != nil || res.code != 0 {
		t.Fatalf("code %d: %v: %s%s", res.code, err, res.out, res.errOut)
	}
	if len(out.MovedOut) != 2 || out.MovedOut[0].Task.Number != 8 || out.MovedOut[1].Reason != nil {
		t.Errorf("moved_out = %+v", out.MovedOut)
	}
}

func TestReleaseTagCheckOutput(t *testing.T) {
	t.Parallel()
	released, tag := "0.9.0", "0.9.1"
	reason := gen.ReleaseTagCheckFailureNoPermission
	done := gen.ReleaseTagCheck{
		Available: true, State: gen.ReleaseTagCheckStateDone, CheckedAt: &created,
		Differences: []gen.ReleaseTagDifference{
			{Number: 5, Title: "moved", ReleasedIn: &released, TagVersion: &tag},
			{Number: 6, Title: "lost", ReleasedIn: &released},
			{Number: 7, Title: "missed", TagVersion: &released},
		},
		NotChecked: []gen.ReleaseTagSkipped{{Number: 8, Title: "by hand", Reason: gen.ReleaseTagSkipReasonNoPullRequest}},
	}
	done.Counts.Matching, done.Counts.Different, done.Counts.NotChecked = 2, 60, 1
	for name, tt := range map[string]struct {
		check gen.ReleaseTagCheck
		want  []string
		note  bool
	}{
		"done": {check: done, want: []string{
			"2 matching, 60 different, 1 not checked", "Released in 0.9.0, first tag 0.9.1", "Released in 0.9.0, in no version tag",
			"Finished, not contained, first tag 0.9.0", "showing 3 of 60", "no pull request",
		}},
		"pending":             {check: gen.ReleaseTagCheck{Available: true, State: gen.ReleaseTagCheckStatePending}, want: []string{"being read"}, note: true},
		"failed":              {check: gen.ReleaseTagCheck{Available: true, State: gen.ReleaseTagCheckStateFailed, Reason: &reason}, want: []string{"Pull requests: read"}, note: true},
		"none":                {check: gen.ReleaseTagCheck{Available: true, State: gen.ReleaseTagCheckStateNone}, want: []string{"releases check"}, note: true},
		"no app":              {check: gen.ReleaseTagCheck{State: gen.ReleaseTagCheckStateNone}, want: []string{"no GitHub App"}, note: true},
		"pending without app": {check: gen.ReleaseTagCheck{State: gen.ReleaseTagCheckStatePending}, want: []string{"no GitHub App"}, note: true},
	} {
		f, srv := newFake(t)
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.Contains(r.URL.Path, "/releases/") {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.ReleaseDetail{Release: "0.9.0", PublishedAt: &created, TagCheck: tt.check})
			return true
		}
		env := map[string]string{cli.EnvServer: srv.URL, cli.EnvToken: secret}
		for _, command := range []string{"show", "check"} {
			res := run(t, env, "", "releases", command, "--project", "shop-api", "0.9.0")
			if res.code != 0 {
				t.Fatalf("%s %s: code %d: %s", name, command, res.code, res.errOut)
			}
			for _, want := range tt.want {
				if !strings.Contains(res.out, want) {
					t.Errorf("%s %s: output lacks %q:\n%s", name, command, want, res.out)
				}
			}
			if strings.Contains(res.out, "not checked against the tag") != tt.note {
				t.Errorf("%s %s: note:\n%s", name, command, res.out)
			}
		}
		if last := f.last(); last.Method != http.MethodPost || !strings.HasSuffix(last.URL.Path, "/releases/0.9.0/check") {
			t.Errorf("%s: called %s %s", name, last.Method, last.URL.Path)
		}
	}
}

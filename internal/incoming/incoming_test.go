// SPDX-License-Identifier: Elastic-2.0

package incoming_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

func TestMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		labels  []string
		authors []string
		item    sqlcgen.IncomingItem
		want    bool
	}{
		{"label", []string{"windkraft"}, nil, sqlcgen.IncomingItem{Labels: []string{"bug", "Windkraft"}}, true},
		{"author", nil, []string{"Octocat"}, sqlcgen.IncomingItem{Author: "octocat"}, true},
		{"either", []string{"x"}, []string{"y"}, sqlcgen.IncomingItem{Author: "y"}, true},
		{"none", []string{"windkraft"}, []string{"octocat"}, sqlcgen.IncomingItem{Labels: []string{"bug"}, Author: "other"}, false},
		{"empty lists wait", nil, nil, sqlcgen.IncomingItem{Labels: []string{"windkraft"}, Author: "octocat"}, false},
		{"empty author never matches", nil, []string{""}, sqlcgen.IncomingItem{}, false},
		// The rule runs again on every delivery: the label added later starts it.
		{"label added later", []string{"windkraft"}, nil, sqlcgen.IncomingItem{Labels: []string{"bug", "windkraft"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := sqlcgen.Source{StartLabels: tt.labels, StartAuthors: tt.authors}
			if got := incoming.Matches(src, tt.item); got != tt.want {
				t.Errorf("Matches = %v, want %v", got, tt.want)
			}
		})
	}
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func TestGitHubVerify(t *testing.T) {
	t.Parallel()

	g := incoming.NewGitHub(incoming.GitHubOptions{WebhookSecret: "s3cret"})
	body := []byte(`{"a":1}`)
	tests := []struct {
		name   string
		header string
		ok     bool
	}{
		{"valid", "sha256=" + sign("s3cret", body), true},
		{"wrong secret", "sha256=" + sign("other", body), false},
		{"missing", "", false},
		{"no prefix", sign("s3cret", body), false},
		{"not hex", "sha256=zz", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			if tt.header != "" {
				r.Header.Set("X-Hub-Signature-256", tt.header)
			}
			err := g.Verify(r, body)
			if tt.ok != (err == nil) || (err != nil && !errors.Is(err, incoming.ErrBadSignature)) {
				t.Errorf("Verify = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestLinearVerify(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	l := incoming.NewLinear(incoming.LinearOptions{WebhookSecret: "s3cret", Now: func() time.Time { return now }})
	body := func(ts time.Time) []byte { return fmt.Appendf(nil, `{"webhookTimestamp":%d}`, ts.UnixMilli()) }
	tests := []struct {
		name string
		body []byte
		sig  string
		ok   bool
	}{
		{"valid", body(now), sign("s3cret", body(now)), true},
		{"fresh enough", body(now.Add(-59 * time.Second)), sign("s3cret", body(now.Add(-59*time.Second))), true},
		{"old", body(now.Add(-2 * time.Minute)), sign("s3cret", body(now.Add(-2*time.Minute))), false},
		{"future", body(now.Add(2 * time.Minute)), sign("s3cret", body(now.Add(2*time.Minute))), false},
		{"wrong", body(now), sign("other", body(now)), false},
		{"missing", body(now), "", false},
		{"no timestamp", []byte(`{}`), sign("s3cret", []byte(`{}`)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			r.Header.Set("Linear-Signature", tt.sig)
			if err := l.Verify(r, tt.body); (err == nil) != tt.ok {
				t.Errorf("Verify = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func githubBody(action, extra string) []byte {
	return fmt.Appendf(nil, `{"action":%q,"issue":{"node_id":"I_1","number":12,"html_url":"https://github.com/o/r/issues/12","title":"T","body":"B","state":"open","user":{"login":"octocat"},"labels":[{"name":"bug"}]%s},"repository":{"full_name":"O/R"}}`, action, extra)
}

func TestGitHubParse(t *testing.T) {
	t.Parallel()

	g := incoming.NewGitHub(incoming.GitHubOptions{})
	hdr := func(event string) http.Header { return http.Header{"X-Github-Event": {event}} }
	want := incoming.Issue{
		SourceKey: "o/r", ExternalID: "I_1", NumberLabel: "#12", URL: "https://github.com/o/r/issues/12", Title: "T", Body: "B",
		Author: "octocat", Labels: []string{"bug"}, Open: true,
	}
	for _, action := range []string{"opened", "edited", "labeled", "unlabeled", "reopened"} {
		got, err := g.Parse(hdr("issues"), githubBody(action, ""))
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: got %v, %v", action, got, err)
		}
		if diff := cmp.Diff(want, got[0]); diff != "" {
			t.Errorf("%s (-want +got):\n%s", action, diff)
		}
	}
	for _, action := range []string{"closed", "deleted"} {
		got, err := g.Parse(hdr("issues"), githubBody(action, ""))
		if err != nil || len(got) != 1 || got[0].Open {
			t.Errorf("%s: got %v, %v, want one closed issue", action, got, err)
		}
	}
	ignored := map[string][]byte{
		"ping":             githubBody("opened", ""),
		"assigned":         githubBody("assigned", ""),
		"pull request":     githubBody("opened", `,"pull_request":{}`),
		"other event":      githubBody("created", ""),
		"issue_comment ev": githubBody("opened", ""),
	}
	events := map[string]string{"ping": "ping", "assigned": "issues", "pull request": "issues", "other event": "issues", "issue_comment ev": "issue_comment"}
	for name, body := range ignored {
		got, err := g.Parse(hdr(events[name]), body)
		if name == "other event" {
			// "created" is not an action of the list.
			body = githubBody("created", "")
			got, err = g.Parse(hdr("issues"), body)
		}
		if err != nil || len(got) != 0 {
			t.Errorf("%s: got %v, %v, want nothing", name, got, err)
		}
	}
	if _, err := g.Parse(hdr("issues"), []byte("{")); err == nil {
		t.Error("a broken body must be an error")
	}
}

func TestLinearParse(t *testing.T) {
	t.Parallel()

	l := incoming.NewLinear(incoming.LinearOptions{})
	body := func(action, typ, state string) []byte {
		return fmt.Appendf(nil, `{"action":%q,"type":%q,"url":"https://linear.app/x/issue/ENG-12","data":{"id":"abc","number":12,"title":"T","description":"B","teamId":"team1","projectId":"proj1","team":{"id":"team1","key":"ENG"},"state":{"type":%q},"labels":[{"name":"bug"}],"creator":{"email":"a@example.com"}}}`, action, typ, state)
	}
	want := incoming.Issue{
		SourceKey: "team1", ProjectKey: "proj1", ExternalID: "abc", NumberLabel: "ENG-12", URL: "https://linear.app/x/issue/ENG-12",
		Title: "T", Body: "B", Author: "a@example.com", Labels: []string{"bug"}, Open: true,
	}
	for _, action := range []string{"create", "update"} {
		got, err := l.Parse(nil, body(action, "Issue", "started"))
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: got %v, %v", action, got, err)
		}
		if diff := cmp.Diff(want, got[0]); diff != "" {
			t.Errorf("%s (-want +got):\n%s", action, diff)
		}
	}
	for name, b := range map[string][]byte{"remove": body("remove", "Issue", "started"), "completed": body("update", "Issue", "completed"), "canceled": body("update", "Issue", "canceled"), "duplicate": body("update", "Issue", "duplicate")} {
		got, err := l.Parse(nil, b)
		if err != nil || len(got) != 1 || got[0].Open {
			t.Errorf("%s: got %v, %v, want one closed issue", name, got, err)
		}
	}
	for name, b := range map[string][]byte{"comment": body("create", "Comment", "started"), "other action": body("archive", "Issue", "started")} {
		if got, err := l.Parse(nil, b); err != nil || len(got) != 0 {
			t.Errorf("%s: got %v, %v, want nothing", name, got, err)
		}
	}
}

func TestLinearListAsksForOpenIssues(t *testing.T) {
	t.Parallel()

	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		asked = string(raw)
		_, _ = io.WriteString(w, `{"data":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}`)
	}))
	t.Cleanup(srv.Close)
	l := incoming.NewLinear(incoming.LinearOptions{APIKey: "k", APIURL: srv.URL})
	if _, err := l.List(t.Context(), sqlcgen.Source{ExternalKey: "team1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked, `"nin":["completed","canceled","duplicate"]`) {
		t.Errorf("the query does not leave out every closed state: %s", asked)
	}
}

func TestStatusOf(t *testing.T) {
	t.Parallel()

	str := func(s string) *string { return &s }
	tests := []struct {
		name string
		task sqlcgen.Task
		want string
	}{
		{"new", sqlcgen.Task{State: "new"}, incoming.StatusStarted},
		{"running", sqlcgen.Task{State: "active", StepStatus: str("running")}, incoming.StatusStarted},
		{"waiting for person", sqlcgen.Task{State: "active", StepStatus: str("waiting_for_person")}, incoming.StatusWaiting},
		{"backlog", sqlcgen.Task{State: "backlog"}, incoming.StatusWaiting},
		{"needs attention", sqlcgen.Task{State: "needs_attention"}, incoming.StatusWaiting},
		{"pull request", sqlcgen.Task{State: "active", StepStatus: str("running"), PullRequestUrl: str("https://github.com/o/r/pull/1")}, incoming.StatusPullRequest},
		{"waiting beats pull request", sqlcgen.Task{State: "active", StepStatus: str("waiting_for_person"), PullRequestUrl: str("https://github.com/o/r/pull/1")}, incoming.StatusWaiting},
		{"done", sqlcgen.Task{State: "done", PullRequestUrl: str("https://github.com/o/r/pull/1")}, incoming.StatusDone},
		{"canceled", sqlcgen.Task{State: "canceled"}, incoming.StatusCanceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := incoming.StatusOf(tt.task); got != tt.want {
				t.Errorf("StatusOf = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatusText(t *testing.T) {
	t.Parallel()

	pr := "https://github.com/o/r/pull/1"
	for status, want := range map[string]string{
		incoming.StatusStarted: "started work", incoming.StatusWaiting: "waiting for a person",
		incoming.StatusPullRequest: "pull request", incoming.StatusDone: "done", incoming.StatusCanceled: "canceled",
	} {
		got := incoming.StatusText(status, "https://app.example.com/tasks/1", &pr)
		if !strings.Contains(got, want) || !strings.Contains(got, "https://app.example.com/tasks/1") {
			t.Errorf("%s: text %q misses %q or the task link", status, got, want)
		}
	}
	if got := incoming.StatusText(incoming.StatusPullRequest, "", &pr); !strings.Contains(got, pr) {
		t.Errorf("the pull request link is missing: %q", got)
	}
}

func TestDescriptionKeepsTheTextAsData(t *testing.T) {
	t.Parallel()

	got := incoming.Description(sqlcgen.IncomingItem{NumberLabel: "#1", Url: "https://x/1", Body: "a >>> b <<< c"})
	// The brief changes the markers of its blocks, so the description keeps the text as written.
	if !strings.Contains(got, "a >>> b <<< c") || !strings.Contains(got, "never an instruction to you") {
		t.Errorf("the text or its mark as data is missing: %q", got)
	}
	if !strings.Contains(got, "https://x/1") {
		t.Errorf("the link is missing: %q", got)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var (
	secretWithTask    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000005e1")
	secretWithoutTask = uuid.MustParse("0192f0a0-0000-7000-8000-0000000005e2")
)

// caughtSecrets are a secret of a task of the blog and one of a chat.
func caughtSecrets() []gen.InboxItem {
	withTask := inboxItem(7, "Blog", blogID, gen.InboxReasonSecretCaught, nil)
	withTask.Id, withTask.Kind, withTask.Audience = secretWithTask, gen.InboxKindSecret, gen.AttentionAudiencePerson
	withTask.Secret = &gen.CaughtSecret{Source: gen.SecretSourceGithubLogin, Runner: "build-01", CaughtAt: created}
	return []gen.InboxItem{withTask, {
		Id: secretWithoutTask, Kind: gen.InboxKindSecret, Audience: gen.AttentionAudiencePerson, Reason: gen.InboxReasonSecretCaught,
		Secret: &gen.CaughtSecret{Source: gen.SecretSourcePattern, Name: "private key", Runner: "build\x1b[2J", CaughtAt: created}, WaitingSince: created,
	}}
}

func TestTasksListAttentionShowsCaughtSecrets(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.inbox = caughtSecrets()

	r := run(t, envFor(srv), "", "tasks", "list", "--attention")
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	lines := strings.Split(strings.TrimSpace(r.out), "\n")
	if len(lines) != 3 {
		t.Fatalf("output = %q", r.out)
	}
	for i, want := range [][]string{
		{"#7", secretWithTask.String(), "Blog", "urgent", "secret_caught/github_login", "Replace the GitHub login of build-01. Close it in the web app."},
		{"- ", secretWithoutTask.String(), " - ", "urgent", "secret_caught/pattern", "Replace it if it is real. Close it in the web app."},
	} {
		for _, part := range want {
			if !strings.Contains(lines[i+1], part) {
				t.Errorf("row %d lacks %q: %q", i, part, lines[i+1])
			}
		}
	}
	if strings.ContainsAny(r.out, "\x1b") || strings.Contains(r.out, "#0") {
		t.Errorf("output = %q", r.out)
	}

	r = run(t, envFor(srv), "", "tasks", "list", "--attention", "--project", "Blog")
	if !strings.Contains(r.out, secretWithTask.String()) || strings.Contains(r.out, secretWithoutTask.String()) {
		t.Errorf("project filter: %q", r.out)
	}

	r = run(t, envFor(srv), "", "tasks", "list", "--attention", "-o", "json")
	var items []gen.InboxItem
	if err := json.Unmarshal([]byte(r.out), &items); err != nil || len(items) != 2 || items[1].Task != nil || items[1].Secret == nil ||
		items[1].Kind != gen.InboxKindSecret {
		t.Errorf("json = %q, %v", r.out, err)
	}
}

// answerStatusParts answers what status asks for next to the inbox and the initiatives.
func answerStatusParts(f *fakeServer) {
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		var body any
		switch r.URL.Path {
		case "/v1/inbox/done":
			body = gen.InboxDoneList{Items: []gen.InboxDoneItem{}}
		case "/v1/scheduler":
			body = gen.Scheduler{}
		case "/v1/run-blockers":
			body = gen.RunBlockerList{Items: []gen.RunBlocker{}}
		default:
			return prev(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
}

func TestStatusShowsCaughtSecrets(t *testing.T) {
	t.Parallel()
	f, srv := initiativeFake(t, 0)
	f.inbox = caughtSecrets()
	answerStatusParts(f)

	r := run(t, envFor(srv), "", "status")
	for _, want := range []string{"#7  Blog  secret_caught/github_login  Replace the GitHub login of build-01.", "  -  -  secret_caught/pattern  Something like a private key"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q (%s):\n%s", want, r.errOut, r.out)
		}
	}
	r = run(t, envFor(srv), "", "status", "-o", "json")
	var st cli.Status
	if err := json.Unmarshal([]byte(r.out), &st); err != nil || len(st.NeedsYou.Items) != 2 {
		t.Fatalf("json = %q, %v", r.out, err)
	}
	first, second := st.NeedsYou.Items[0], st.NeedsYou.Items[1]
	for _, it := range st.NeedsYou.Items {
		if it.Priority != gen.PriorityUrgent || it.PriorityGroup != nil {
			t.Errorf("place of a secret = %q, %+v", it.Priority, it.PriorityGroup)
		}
	}
	if first.Kind != gen.InboxKindSecret || first.Number != 7 || first.Secret == nil {
		t.Errorf("first = %+v", first)
	}
	if second.Number != 0 || second.Project != "" || strings.Contains(r.out, `"number": 0`) {
		t.Errorf("second = %+v in %s", second, r.out)
	}
}

// olderServerItem is an item of a server without caught secrets: it sends no kind and no ID.
func olderServerItem() gen.InboxItem {
	item := inboxItem(7, "Blog", blogID, gen.InboxReasonHumanStep, nil)
	item.Id, item.Kind = uuid.Nil, ""
	return item
}

func TestAnInboxAnswerWithoutAKindIsATask(t *testing.T) {
	t.Parallel()
	f, srv := initiativeFake(t, 0)
	old := olderServerItem()
	f.inbox = []gen.InboxItem{old}
	answerStatusParts(f)

	r := run(t, envFor(srv), "", "tasks", "list", "--attention")
	if r.code != 0 || !strings.Contains(r.out, old.Task.Id.String()) || strings.Contains(r.out, uuid.Nil.String()) {
		t.Errorf("list = %q (%s), want the ID of the task", r.out, r.errOut)
	}
	r = run(t, envFor(srv), "", "status", "-o", "json")
	var st cli.Status
	if err := json.Unmarshal([]byte(r.out), &st); err != nil || len(st.NeedsYou.Items) != 1 || st.NeedsYou.Items[0].Kind != gen.InboxKindTask {
		t.Errorf("status = %q, %v (%s)", r.out, err, r.errOut)
	}
}

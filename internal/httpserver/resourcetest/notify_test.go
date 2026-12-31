// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
)

type storedNotification struct {
	Kind       string
	Reason     *string
	TaskID     uuid.UUID
	TaskNumber int64
	Title      string
	Level      *string
}

func (e *env) notifications() []storedNotification {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT kind, reason, task_id, task_number, title, level FROM notifications ORDER BY created_at, id`)
	if err != nil {
		e.t.Fatalf("query notifications: %v", err)
	}
	defer rows.Close()
	var out []storedNotification
	for rows.Next() {
		var n storedNotification
		if err := rows.Scan(&n.Kind, &n.Reason, &n.TaskID, &n.TaskNumber, &n.Title, &n.Level); err != nil {
			e.t.Fatalf("scan notification: %v", err)
		}
		out = append(out, n)
	}
	return out
}

func TestNotificationPreference(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/me/notifications"
	get := func() bool {
		return decode[gen.NotificationPreferences](t, e.do(http.MethodGet, path, nil), http.StatusOK).IncludeOrchestrator
	}
	if get() {
		t.Fatal("operator notifications enabled by default")
	}
	for _, include := range []bool{true, false} {
		rec := e.do(http.MethodPut, path, gen.NotificationPreferences{IncludeOrchestrator: include})
		if rec.Code != http.StatusNoContent || get() != include {
			t.Fatalf("include_orchestrator = %t: %d %s", include, rec.Code, rec.Body.String())
		}
	}
}

func TestQuietHoursAndAwayUntil(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/me/notifications"
	get := func() gen.NotificationPreferences {
		return decode[gen.NotificationPreferences](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	}
	if body := e.do(http.MethodGet, path, nil).Body.String(); !strings.Contains(body, `"quiet_hours":null`) || !strings.Contains(body, `"away_until":null`) {
		t.Fatalf("defaults = %s", body)
	}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	want := gen.NotificationPreferences{
		IncludeOrchestrator: true, AwayUntil: &until,
		QuietHours: &gen.QuietHours{From: "22:00", To: "07:05", TimeZone: "Europe/Berlin"},
	}
	if rec := e.do(http.MethodPut, path, want); rec.Code != http.StatusNoContent {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	got := get()
	if !got.IncludeOrchestrator || got.QuietHours == nil || *got.QuietHours != *want.QuietHours || got.AwayUntil == nil || !got.AwayUntil.Equal(until) {
		t.Fatalf("saved = %+v", got)
	}

	hours := func(from, to, zone string) map[string]any {
		return map[string]any{"from": from, "to": to, "time_zone": zone}
	}
	for name, c := range map[string]struct {
		hours, away any
		field       string
	}{
		"a wrong start":      {hours("7:00", "08:00", "UTC"), nil, "quiet_hours.from"},
		"a wrong end":        {hours("07:00", "24:00", "UTC"), nil, "quiet_hours.to"},
		"equal times":        {hours("07:00", "07:00", "UTC"), nil, "quiet_hours.to"},
		"an unknown zone":    {hours("07:00", "08:00", "Mars/Olympus"), nil, "quiet_hours.time_zone"},
		"no zone":            {hours("07:00", "08:00", ""), nil, "quiet_hours.time_zone"},
		"the zone Local":     {hours("07:00", "08:00", "Local"), nil, "quiet_hours.time_zone"},
		"a time in the past": {nil, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), "away_until"},
	} {
		rec := e.do(http.MethodPut, path, map[string]any{"include_orchestrator": false, "quiet_hours": c.hours, "away_until": c.away})
		p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != c.field {
			t.Errorf("%s: errors = %s, want one on %s", name, rec.Body, c.field)
		}
	}
	// Nothing of a refused call is stored.
	if got := get(); !got.IncludeOrchestrator || got.QuietHours == nil || got.AwayUntil == nil {
		t.Fatalf("after the refused calls = %+v", got)
	}
	// All three values are required.
	expectProblem(t, e.do(http.MethodPut, path, map[string]any{"include_orchestrator": true}), http.StatusBadRequest, gen.ValidationFailed)

	// An absence that is over reads as none, and both can be ended.
	e.exec(`UPDATE users SET away_until = now() - interval '1 minute'`)
	if got := get(); got.AwayUntil != nil {
		t.Errorf("a past absence = %v", got.AwayUntil)
	}
	if rec := e.do(http.MethodPut, path, gen.NotificationPreferences{}); rec.Code != http.StatusNoContent {
		t.Fatalf("end = %d %s", rec.Code, rec.Body)
	}
	if got := get(); got.QuietHours != nil || got.AwayUntil != nil || got.IncludeOrchestrator {
		t.Errorf("ended = %+v", got)
	}
}

func TestNotificationsFollowTheTransitions(t *testing.T) {
	t.Parallel()
	type want struct{ kind, reason string }
	tests := []struct {
		name string
		run  func(e *env) (task uuid.UUID, steps []func() int)
		// after is the expected notifications after each step of the scenario.
		after [][]want
	}{
		{
			name: "a new and a started task send nothing",
			run: func(e *env) (uuid.UUID, []func() int) {
				_, project := e.taskFlow()
				task := e.newTask(project.Id, "task")
				return task.Id, []func() int{
					func() int { return len(e.notifications()) },
					func() int { e.apply(task.Id, engine.Command{Kind: engine.CmdStart}); return len(e.notifications()) },
				}
			},
			after: [][]want{{}, {}},
		},
		{
			name: "a human step sends one notification, a comment and the answer none",
			run: func(e *env) (uuid.UUID, []func() int) {
				_, project := e.taskFlow()
				task := e.started(project.Id)
				return task.Id, []func() int{
					func() int {
						e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
						return len(e.notifications())
					},
					func() int {
						decode[gen.Comment](e.t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "hi"}), http.StatusCreated)
						return len(e.notifications())
					},
					func() int {
						pending := e.getTask(task.Id).PendingRequest
						if pending == nil || pending.Kind != gen.Approval {
							e.t.Fatalf("want pending approval, got %+v", pending)
						}
						body := map[string]any{"outcome": "approve", "request_id": pending.Id}
						moved := decode[gen.Task](e.t, e.do(http.MethodPost, respondPath(task), body), http.StatusOK)
						if moved.StepKey == nil || *moved.StepKey != "ready" || moved.PendingRequest != nil {
							e.t.Fatalf("want ready without a pending request, got step %v, request %+v", moved.StepKey, moved.PendingRequest)
						}
						return len(e.notifications())
					},
				}
			},
			after: [][]want{{{"needs_person", "human_step"}}, {{"needs_person", "human_step"}}, {{"needs_person", "human_step"}}},
		},
		{
			name: "needs attention sends one notification, a retry none",
			run: func(e *env) (uuid.UUID, []func() int) {
				_, project := e.taskFlow()
				task := e.started(project.Id)
				return task.Id, []func() int{
					func() int {
						e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed", Detail: "boom"})
						return len(e.notifications())
					},
					func() int {
						decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusOK)
						return len(e.notifications())
					},
				}
			},
			after: [][]want{{{"needs_person", "needs_attention"}}, {{"needs_person", "needs_attention"}}},
		},
		{
			name: "done sends one notification",
			run: func(e *env) (uuid.UUID, []func() int) {
				project := e.project("shop", e.workflow("one", "build").Id)
				task := e.started(project.Id)
				return task.Id, []func() int{
					func() int { return len(e.notifications()) },
					func() int {
						e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "ok"})
						return len(e.notifications())
					},
				}
			},
			after: [][]want{{}, {{"done", ""}}},
		},
		{
			name: "a canceled task sends nothing",
			run: func(e *env) (uuid.UUID, []func() int) {
				_, project := e.taskFlow()
				task := e.started(project.Id)
				return task.Id, []func() int{
					func() int {
						e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil)
						return len(e.notifications())
					},
				}
			},
			after: [][]want{{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			task, steps := tt.run(e)
			for i, step := range steps {
				if got, wantN := step(), len(tt.after[i]); got != wantN {
					t.Fatalf("after step %d: %d notifications, want %d: %+v", i+1, got, wantN, e.notifications())
				}
				for j, n := range e.notifications() {
					w := tt.after[i][j]
					reason := ""
					if n.Reason != nil {
						reason = *n.Reason
					}
					// A question and a fault are important, a done task has no level.
					if wantLevel := n.Kind == "needs_person"; (n.Level != nil) != wantLevel || (n.Level != nil && *n.Level != "important") {
						t.Errorf("after step %d: notification %d has the level %v", i+1, j, n.Level)
					}
					if n.Kind != w.kind || reason != w.reason || n.TaskID != task || n.Title != "task" || n.TaskNumber < 1 {
						t.Errorf("after step %d: notification %d = %+v, want %+v for task %s", i+1, j, n, w, task)
					}
				}
			}
		})
	}
}

// A change that rolls back leaves no notification.
func TestARolledBackChangeLeavesNoNotification(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.started(project.Id)
	err := e.svc.Do(t.Context(), func(tx *engine.Tx) error {
		if _, err := tx.Transition(t.Context(), task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"}); err != nil {
			return err
		}
		return context.Canceled // Anything that fails after the transition.
	})
	if err == nil {
		t.Fatal("the change did not fail")
	}
	if n := len(e.notifications()); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

// receiverOf is a webhook receiver the server can reach: loopback with a
// certificate its client trusts.
type receiverOf struct {
	mu     sync.Mutex
	status int
	hits   []receivedHook
	srv    *httptest.Server
}

type receivedHook struct {
	header http.Header
	body   []byte
}

func newHookReceiver(t *testing.T, status int) *receiverOf {
	t.Helper()
	r := &receiverOf{status: status}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, receivedHook{header: req.Header.Clone(), body: body})
		status := r.status
		r.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiverOf) setStatus(s int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = s
}

func (r *receiverOf) waitHits(t *testing.T, n int) []receivedHook {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		got := len(r.hits)
		r.mu.Unlock()
		if got >= n {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.hits) != n {
		t.Fatalf("hooks received = %d, want %d", len(r.hits), n)
	}
	return append([]receivedHook(nil), r.hits...)
}

// waitLastDelivery polls the webhook of the signed-in user until its last
// delivery satisfies ok, because the server stores the result only after the
// receiver has answered. It returns the delivery that matched.
func (e *env) waitLastDelivery(t *testing.T, what string, ok func(*gen.WebhookDelivery) bool) *gen.WebhookDelivery {
	t.Helper()
	var last *gen.WebhookDelivery
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		last = decode[gen.Webhook](t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusOK).LastDelivery
		if last != nil && ok(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no last delivery that is %s, last seen %+v", what, last)
	return nil
}

func webhookEnv(t *testing.T, r *receiverOf) *env {
	t.Helper()
	return newEnvNotify(t, nil, nil, nil, nil, r.srv.Client())
}

func putWebhook(e *env, url string, enabled bool) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPut, "/me/webhook", map[string]any{"url": url, "enabled": enabled})
}

// pointWebhook sets the webhook of the user to a test receiver on loopback. The
// API refuses such an address, so the test writes the row.
func (e *env) pointWebhook(url string, enabled bool) gen.WebhookSaved {
	e.t.Helper()
	saved := decode[gen.WebhookSaved](e.t, putWebhook(e, "https://hooks.example.com/x", enabled), http.StatusOK)
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE user_webhooks SET url = $1`, url); err != nil {
		e.t.Fatalf("point the webhook: %v", err)
	}
	return saved
}

func TestWebhookLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	expectProblem(t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodPost, "/me/webhook/secret", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodDelete, "/me/webhook", nil), http.StatusNotFound, gen.NotFound)

	// Create: the secret is in this answer.
	created := decode[gen.WebhookSaved](t, putWebhook(e, "https://hooks.example.com/windkraft", true), http.StatusOK)
	if created.Secret == nil || len(*created.Secret) != 43 || created.Url != "https://hooks.example.com/windkraft" || !created.Enabled || created.LastDelivery != nil {
		t.Fatalf("created = %+v", created)
	}
	var stored string
	if err := e.pool.QueryRow(t.Context(), `SELECT secret FROM user_webhooks`).Scan(&stored); err != nil || stored != *created.Secret {
		t.Errorf("stored secret = %q, %v", stored, err)
	}

	// Read: no secret.
	rec := e.do(http.MethodGet, "/me/webhook", nil)
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), *created.Secret) {
		t.Errorf("the read shows the secret: %s", rec.Body)
	}
	got := decode[gen.Webhook](t, rec, http.StatusOK)
	if got.Url != created.Url || !got.Enabled || got.LastDelivery != nil {
		t.Errorf("read = %+v", got)
	}

	// Change: no new secret.
	changed := decode[gen.WebhookSaved](t, putWebhook(e, "https://hooks.example.com/other", false), http.StatusOK)
	if changed.Secret != nil || changed.Url != "https://hooks.example.com/other" || changed.Enabled {
		t.Errorf("changed = %+v", changed)
	}
	if !changed.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at moved: %v -> %v", created.CreatedAt, changed.CreatedAt)
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT secret FROM user_webhooks`).Scan(&stored); err != nil || stored != *created.Secret {
		t.Errorf("a change replaced the secret: %q, %v", stored, err)
	}

	// Rotate.
	rotated := decode[gen.WebhookSecret](t, e.do(http.MethodPost, "/me/webhook/secret", nil), http.StatusOK)
	if len(rotated.Secret) != 43 || rotated.Secret == *created.Secret {
		t.Errorf("rotated = %+v", rotated)
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT secret FROM user_webhooks`).Scan(&stored); err != nil || stored != rotated.Secret {
		t.Errorf("stored secret after a rotation = %q, %v", stored, err)
	}

	// Delete.
	if rec := e.do(http.MethodDelete, "/me/webhook", nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
	expectProblem(t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusNotFound, gen.NotFound)
}

func TestWebhookValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tests := []struct {
		name, url string
		code      gen.FieldErrorCode
	}{
		{"http", "http://hooks.example.com/x", gen.InvalidFormat},
		{"no host", "https://", gen.InvalidFormat},
		{"loopback", "https://127.0.0.1/x", gen.InvalidFormat},
		{"private v4", "https://10.0.0.5:8443/x", gen.InvalidFormat},
		{"private v6", "https://[fd00::1]/x", gen.InvalidFormat},
		{"link local", "https://169.254.169.254/latest", gen.InvalidFormat},
		{"shared space", "https://100.64.0.1/x", gen.InvalidFormat},
		{"too long", "https://example.com/" + strings.Repeat("a", 2000), gen.InvalidFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := expectProblem(t, putWebhook(e, tt.url, true), http.StatusBadRequest, gen.ValidationFailed)
			if p.Errors == nil || len(*p.Errors) == 0 {
				t.Fatalf("no field errors: %+v", p)
			}
			found := false
			for _, f := range *p.Errors {
				found = found || f.Field == "url"
			}
			if !found {
				t.Errorf("no error on url: %+v", *p.Errors)
			}
		})
	}
	if n := e.count(`SELECT count(*) FROM user_webhooks`); n != 0 {
		t.Errorf("a refused URL was stored: %d webhooks", n)
	}
	// A public address literal and a host name pass.
	for _, url := range []string{"https://93.184.216.34/x", "https://hooks.example.com:8443/a?b=c"} {
		decode[gen.WebhookSaved](t, putWebhook(e, url, true), http.StatusOK)
	}
	expectProblem(t, e.do(http.MethodPut, "/me/webhook", map[string]any{"enabled": true}), http.StatusBadRequest, gen.ValidationFailed)
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

func TestWebhookNeedsASession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	decode[gen.WebhookSaved](t, putWebhook(e, "https://hooks.example.com/x", true), http.StatusOK)
	for name, tt := range map[string]struct {
		method, path string
		body         any
	}{
		"preferences": {http.MethodGet, "/me/notifications", nil},
		"opt in":      {http.MethodPut, "/me/notifications", map[string]any{"include_orchestrator": true, "quiet_hours": nil, "away_until": nil}},
		"get":         {http.MethodGet, "/me/webhook", nil},
		"put":         {http.MethodPut, "/me/webhook", map[string]any{"url": "https://evil.example.com/x", "enabled": true}},
		"rotate":      {http.MethodPost, "/me/webhook/secret", nil},
		"delete":      {http.MethodDelete, "/me/webhook", nil},
	} {
		expectProblem(t, e.withToken(tt.method, tt.path, tt.body), http.StatusForbidden, gen.SessionRequired)
		_ = name
	}
	got := decode[gen.Webhook](t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusOK)
	if got.Url != "https://hooks.example.com/x" {
		t.Errorf("a call with a token changed the webhook: %+v", got)
	}
}

// as returns the same server for another user.
func (e *env) as(login string, githubID int) *env {
	e.t.Helper()
	other := auth.User{ID: uuid.New(), Login: login}
	if _, err := e.pool.Exec(e.t.Context(),
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, $2, $3, 'https://example.com/a.png', now(), now())`,
		other.ID, githubID, login); err != nil {
		e.t.Fatalf("insert user: %v", err)
	}
	api, err := httpserver.NewAPI(e.pool, nil, nil, e.svc)
	if err != nil {
		e.t.Fatalf("NewAPI: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Metrics: httpserver.NewMetrics(), Database: e.pool, AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: api, Events: e.bus, Sessions: allowAll{user: other},
	})
	if err != nil {
		e.t.Fatalf("New: %v", err)
	}
	return &env{t: e.t, h: h, pool: e.pool, logs: e.logs, svc: e.svc, bus: e.bus, user: other, notifier: e.notifier}
}

func TestOneUserDoesNotSeeTheWebhookOfAnother(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := e.as("other", 2)
	mine := decode[gen.WebhookSaved](t, putWebhook(e, "https://hooks.example.com/mine", true), http.StatusOK)

	expectProblem(t, other.do(http.MethodGet, "/me/webhook", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, other.do(http.MethodPost, "/me/webhook/secret", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, other.do(http.MethodDelete, "/me/webhook", nil), http.StatusNotFound, gen.NotFound)

	theirs := decode[gen.WebhookSaved](t, putWebhook(other, "https://hooks.example.com/theirs", true), http.StatusOK)
	if theirs.Secret == nil || *theirs.Secret == *mine.Secret {
		t.Errorf("secrets = %v and %v", mine.Secret, theirs.Secret)
	}
	if got := decode[gen.Webhook](t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusOK); got.Url != "https://hooks.example.com/mine" {
		t.Errorf("my webhook = %+v", got)
	}
	if rec := other.do(http.MethodDelete, "/me/webhook", nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
	if got := decode[gen.Webhook](t, e.do(http.MethodGet, "/me/webhook", nil), http.StatusOK); got.Url != "https://hooks.example.com/mine" {
		t.Errorf("my webhook after the other user deleted theirs = %+v", got)
	}
}

func TestWebhookReceivesTheNotificationsAndRetries(t *testing.T) {
	t.Parallel()
	rcv := newHookReceiver(t, http.StatusOK)
	e := webhookEnv(t, rcv)
	_, project := e.taskFlow()
	saved := e.pointWebhook(rcv.srv.URL+"/hook", true)

	// A task that waits for a person.
	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	hits := rcv.waitHits(t, 1)
	first := hits[0]
	if got, want := first.header.Get(webhook.SignatureHeader), webhook.Sign([]byte(*saved.Secret), first.body); got != want {
		t.Errorf("signature = %q, want %q", got, want)
	}
	if first.header.Get(notify.DeliveryHeader) == "" || first.header.Get("User-Agent") != "windkraft-notify" {
		t.Errorf("headers = %v", first.header)
	}
	var body struct {
		ID     string  `json:"id"`
		Event  string  `json:"event"`
		Reason *string `json:"reason"`
		Task   struct {
			ID     string `json:"id"`
			Number int64  `json:"number"`
			Title  string `json:"title"`
		} `json:"task"`
	}
	if err := json.Unmarshal(first.body, &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body.Event != "task.needs_person" || body.Reason == nil || *body.Reason != "human_step" || body.Task.ID != task.Id.String() || body.Task.Title != "task" {
		t.Errorf("body = %s", first.body)
	}
	last := e.waitLastDelivery(t, "delivered", func(d *gen.WebhookDelivery) bool {
		return d.Status == gen.WebhookDeliveryStatus("delivered")
	})
	if last.Error != nil {
		t.Errorf("last delivery = %+v", last)
	}

	// A clock that stepped back gives the next delivery an earlier time than the
	// first one. It is still the last delivery.
	e.exec(`UPDATE notification_deliveries SET created_at = created_at + interval '1 hour'`)

	// The receiver fails: the delivery waits for a retry and the card says why.
	rcv.setStatus(http.StatusServiceUnavailable)
	second := e.started(project.Id)
	e.outcome(second.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	rcv.waitHits(t, 2)
	// A delivery is also pending before its first attempt, so wait for the stored failure.
	last2 := e.waitLastDelivery(t, "pending with an error", func(d *gen.WebhookDelivery) bool {
		return d.Status == gen.WebhookDeliveryStatus("pending") && d.Error != nil
	})
	if *last2.Error != "status 503" {
		t.Fatalf("last delivery = %+v", last2)
	}
	if strings.Contains(e.logs.String(), rcv.srv.URL) || strings.Contains(e.logs.String(), *saved.Secret) {
		t.Error("the URL or the secret is in the log")
	}

	// The receiver recovers: the retry is delivered, with the same delivery ID.
	rcv.setStatus(http.StatusOK)
	// The test makes the retry due itself and does not wait for the clock.
	e.exec(`UPDATE notification_deliveries SET next_attempt_at = now() - interval '1 hour' WHERE status = 'pending'`)
	e.notifier.Wake()
	hits = rcv.waitHits(t, 3)
	if hits[1].header.Get(notify.DeliveryHeader) != hits[2].header.Get(notify.DeliveryHeader) {
		t.Error("a retry has another delivery ID")
	}
	e.waitLastDelivery(t, "delivered after the retry", func(d *gen.WebhookDelivery) bool {
		return d.Status == gen.WebhookDeliveryStatus("delivered")
	})
}

func TestADisabledWebhookGetsNothingAndADoneTaskIsSent(t *testing.T) {
	t.Parallel()
	rcv := newHookReceiver(t, http.StatusOK)
	e := webhookEnv(t, rcv)
	project := e.project("shop", e.workflow("one", "build").Id)
	e.pointWebhook(rcv.srv.URL, false)

	first := e.started(project.Id)
	e.outcome(first.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "ok"})
	time.Sleep(300 * time.Millisecond)
	rcv.mu.Lock()
	n := len(rcv.hits)
	rcv.mu.Unlock()
	if n != 0 {
		t.Fatalf("a disabled webhook received %d calls", n)
	}

	e.do(http.MethodPut, "/me/webhook", map[string]any{"url": "https://hooks.example.com/x", "enabled": true})
	if _, err := e.pool.Exec(t.Context(), `UPDATE user_webhooks SET url = $1`, rcv.srv.URL); err != nil {
		t.Fatal(err)
	}
	second := e.started(project.Id)
	e.outcome(second.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "ok"})
	hits := rcv.waitHits(t, 1)
	var body struct {
		Event  string  `json:"event"`
		Reason *string `json:"reason"`
	}
	if err := json.Unmarshal(hits[0].body, &body); err != nil || body.Event != "task.done" || body.Reason != nil {
		t.Errorf("body = %s, %v", hits[0].body, err)
	}
}

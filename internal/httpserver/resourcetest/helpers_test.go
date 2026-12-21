// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/message"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/push"
)

const (
	origin = "https://app.example.com"
	host   = "api.example.com"
)

// allowAll accepts every session as one user: the tests here are not about
// the sign-in.
type allowAll struct{ user auth.User }

func (a allowAll) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return a.user, uuid.Nil, nil
}

func (allowAll) SessionCookieName() string { return "__Host-session" }

// syncBuffer is a log buffer that a test reads while the push worker still writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// env is a server on its own migrated database.
type env struct {
	t    *testing.T
	h    http.Handler
	pool *pgxpool.Pool
	logs *syncBuffer
	svc  *engine.Service
	bus  events.Bus
	user auth.User
	// api and logger let a test build a second handler on the same database.
	api    *httpserver.API
	logger *slog.Logger
	// notifier sends the notifications. A test wakes it to run a retry.
	notifier *notify.Service
}

// The skills repository and the pin every test environment starts with.
const (
	skillsRepository = "https://github.com/example/skills"
	skillsRef        = "v1.0.0"
)

func newEnv(t *testing.T) *env { return newEnvWith(t, nil, nil) }

// newEnvWith builds a server with a runner hub and a clock for the engine.
func newEnvWith(t *testing.T, hub engine.Hub, clock func() time.Time) *env {
	t.Helper()
	return newEnvFull(t, hub, clock, nil)
}

// newEnvFull also takes the options of web push. Without them push is off.
func newEnvFull(t *testing.T, hub engine.Hub, clock func() time.Time, pushOptions *push.Options) *env {
	t.Helper()
	return newEnvOptions(t, hub, clock, pushOptions, nil)
}

// newEnvOptions also lets the test change the options of the engine.
func newEnvOptions(t *testing.T, hub engine.Hub, clock func() time.Time, pushOptions *push.Options, change func(*engine.Options), apiOptions ...httpserver.APIOption) *env {
	t.Helper()
	return newEnvNotify(t, hub, clock, pushOptions, change, nil, apiOptions...)
}

// retryBackoff is short, so a test that waits for a retry does not wait long.
var retryBackoff = []time.Duration{50 * time.Millisecond}

// newEnvNotify also takes the client of the webhook channel. Nil is the client
// that refuses private addresses, which a test server on loopback is.
func newEnvNotify(t *testing.T, hub engine.Hub, clock func() time.Time, pushOptions *push.Options, change func(*engine.Options), webhookClient *http.Client, apiOptions ...httpserver.APIOption) *env {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	user := auth.User{ID: uuid.New(), Login: "tester"}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 1, 'tester', 'https://example.com/a.png', now(), now())`,
		user.ID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	// The runs of the tests take their rules from this repository, as an installation sets it.
	if _, err := pool.Exec(t.Context(), `UPDATE settings SET skills_repository_url = $1, skills_ref = $2`, skillsRepository, skillsRef); err != nil {
		t.Fatalf("set the skills repository: %v", err)
	}
	bus := events.NewMemory()
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	po := push.Options{}
	if pushOptions != nil {
		po = *pushOptions
	}
	po.Pool, po.Logger = pool, logger
	pushService := push.New(po)
	channels := map[string]notify.Channel{notify.ChannelWebhook: notify.NewWebhook(pool, webhookClient, logger)}
	if pushService.Enabled() {
		channels[notify.ChannelPush] = pushService
	}
	notifier := notify.New(notify.Options{Pool: pool, Channels: channels, Logger: logger, Interval: time.Hour, Backoff: retryBackoff})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		notifier.Close(ctx)
	})
	engineOptions := engine.Options{Pool: pool, Bus: bus, Hub: hub, Now: clock, Notify: notifier, Logger: logger}
	if change != nil {
		change(&engineOptions)
	}
	svc := engine.NewService(engineOptions)
	svc.SetSortActions(message.Applier{})
	api, err := httpserver.NewAPI(pool, nil, logger, svc, append([]httpserver.APIOption{httpserver.WithPush(pushService)}, apiOptions...)...)
	if err != nil {
		t.Fatalf("NewAPI: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger:         logger,
		Metrics:        httpserver.NewMetrics(),
		Database:       pool,
		AllowedOrigins: []string{origin},
		AllowedHosts:   []string{host},
		API:            api,
		Events:         bus,
		Sessions:       allowAll{user: user},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &env{t: t, h: h, pool: pool, logs: logs, svc: svc, bus: bus, user: user, api: api, logger: logger, notifier: notifier}
}

// do sends a request. A body that is not a string or nil is sent as JSON.
func (e *env) do(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	contentType := "application/json"
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
		contentType = "application/yaml"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatalf("encode body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, "/v1"+path, reader)
	req.Host = host
	req.Header.Set("Origin", origin)
	if reader != nil {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// decode reads a JSON answer of the wanted status.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

// expectProblem checks an error answer and returns it.
func expectProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code gen.ErrorCode) gen.Problem {
	t.Helper()
	p := decode[gen.Problem](t, rec, status)
	if p.Code != code {
		t.Fatalf("code = %s, want %s: %s", p.Code, code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content type = %q", ct)
	}
	return p
}

// expectField checks that a validation answer holds the field error.
func expectField(t *testing.T, p gen.Problem, field string, code gen.FieldErrorCode) {
	t.Helper()
	if p.Errors != nil {
		for _, f := range *p.Errors {
			if f.Field == field && f.Code == code {
				return
			}
		}
	}
	t.Errorf("no field error %s %s in %+v", field, code, p.Errors)
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), sql, args...); err != nil {
		e.t.Fatalf("exec %q: %v", sql, err)
	}
}

// profile creates an agent profile.
func (e *env) profile(name string) {
	e.t.Helper()
	decode[gen.AgentProfile](e.t, e.do(http.MethodPost, "/agent-profiles", map[string]any{
		"name": name, "agent_type": "claude", "model": "sonnet",
	}), http.StatusCreated)
}

// agentStep is a valid agent step that goes to the next step.
func agentStep(key, profile string) map[string]any {
	return map[string]any{
		"key": key, "name": strings.ToUpper(key), "type": "agent",
		"agent":    map[string]any{"agent_profile": profile, "skills": []string{"windkraft-implement"}},
		"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
	}
}

// workflow creates a workflow of agent steps and returns it.
func (e *env) workflow(name, profile string, keys ...string) gen.Workflow {
	e.t.Helper()
	steps := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		steps = append(steps, agentStep(k, profile))
	}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": name, "steps": steps}), http.StatusCreated)
}

// project creates a project on a workflow and returns it.
func (e *env) project(name string, workflowID uuid.UUID) gen.Project {
	e.t.Helper()
	return decode[gen.Project](e.t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": name, "repository_url": "https://github.com/example/" + name, "workflow_id": workflowID, "private": true,
	}), http.StatusCreated)
}

// task inserts a task of a project directly: the task handlers follow in a later step.
func (e *env) task(projectID uuid.UUID, state, stepKey string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	err := e.pool.QueryRow(e.t.Context(),
		`INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, created_by)
		 VALUES ($1, 'task', $2, NULLIF($3, ''),
		         CASE WHEN $2 = 'active' THEN 'waiting' END,
		         CASE WHEN $2 = 'needs_attention' THEN 'run_failed' END,
		         'agent') RETURNING id`,
		projectID, state, stepKey).Scan(&id)
	if err != nil {
		e.t.Fatalf("insert task: %v", err)
	}
	return id
}

// pages follows next_cursor until the end and returns the number of pages and
// every item name in order. get returns the names and the cursor of a page.
func pages(t *testing.T, e *env, path string, names func(rec *httptest.ResponseRecorder) ([]string, *string)) (int, []string) {
	t.Helper()
	var all []string
	cursor := ""
	for n := 1; n < 100; n++ {
		target := path + "?limit=2"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		got, next := names(e.do(http.MethodGet, target, nil))
		all = append(all, got...)
		if next == nil {
			return n, all
		}
		cursor = *next
	}
	t.Fatal("pagination does not end")
	return 0, nil
}

func nopLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// recv waits for a value, but never longer than ten seconds.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

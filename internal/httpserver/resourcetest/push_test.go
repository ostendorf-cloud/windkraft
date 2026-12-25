// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/push"
)

// pushService is a stand-in for the push service of a browser vendor.
type pushService struct {
	mu       sync.Mutex
	requests []*http.Request
	status   int
	srv      *httptest.Server
}

func newPushService(t *testing.T) *pushService {
	t.Helper()
	p := &pushService{status: http.StatusCreated}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.requests = append(p.requests, r.Clone(r.Context()))
		status := p.status
		p.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// waitCount waits until the worker has made n requests. It fails when it makes
// more, after a short wait.
func (p *pushService) waitCount(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for p.count() < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := p.count(); got != n {
		t.Fatalf("pushes = %d, want %d", got, n)
	}
}

// pushNow gives the pushes that wait for their turn that turn: it waits until
// their deliveries exist, ends the wait and the 5 minutes since the last push,
// and wakes the worker.
func (e *env) pushNow() {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.count(`SELECT count(*) FROM notifications WHERE expanded_at IS NULL`) > 0 {
		if time.Now().After(deadline) {
			e.t.Fatal("the notifications were not expanded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.exec(`UPDATE notification_deliveries SET released_at = released_at - interval '1 hour'`)
	e.exec(`UPDATE notification_deliveries SET next_attempt_at = now() - interval '1 second' WHERE status = 'pending' AND released_at IS NULL`)
	e.notifier.Wake()
}

// subscription makes the keys a browser would send.
func subscriptionKeys(t *testing.T) (p256dh, auth string) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(secret)
}

func pushEnv(t *testing.T, service *pushService) (*env, string) {
	t.Helper()
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	e := newEnvFull(t, nil, nil, &push.Options{
		PublicKey: public, PrivateKey: private, Subject: "mailto:ops@example.com", Client: service.srv.Client(),
	})
	return e, public
}

func (e *env) subscribe(endpoint string) gen.PushSubscription {
	e.t.Helper()
	p256dh, auth := subscriptionKeys(e.t)
	return decode[gen.PushSubscription](e.t, e.do(http.MethodPost, "/push/subscriptions", map[string]any{
		"endpoint": endpoint, "keys": map[string]any{"p256dh": p256dh, "auth": auth}, "locale": "de-DE",
	}), http.StatusCreated)
}

func TestPushConfigIsEmptyWithoutKeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got := decode[gen.PushConfig](t, e.do(http.MethodGet, "/push/config", nil), http.StatusOK)
	if got.PublicKey != "" {
		t.Errorf("public key = %q", got.PublicKey)
	}
	// With push off nothing is sent, and a subscription can still be stored.
	e.subscribe("https://push.example.com/a")
}

func TestPushSubscriptions(t *testing.T) {
	t.Parallel()
	service := newPushService(t)
	e, public := pushEnv(t, service)

	if got := decode[gen.PushConfig](t, e.do(http.MethodGet, "/push/config", nil), http.StatusOK); got.PublicKey != public {
		t.Errorf("public key = %q", got.PublicKey)
	}
	first := e.subscribe(service.srv.URL + "/endpoint")
	again := e.subscribe(service.srv.URL + "/endpoint")
	if first.Id != again.Id {
		t.Error("the same endpoint twice made two subscriptions")
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM push_subscriptions").Scan(&n); err != nil || n != 1 {
		t.Errorf("subscriptions = %d, %v", n, err)
	}

	t.Run("validation", func(t *testing.T) {
		p256dh, auth := subscriptionKeys(t)
		keys := map[string]any{"p256dh": p256dh, "auth": auth}
		p := expectProblem(t, e.do(http.MethodPost, "/push/subscriptions", map[string]any{"endpoint": "http://insecure.example.com", "keys": keys, "locale": "en"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "endpoint", gen.InvalidFormat)
		p = expectProblem(t, e.do(http.MethodPost, "/push/subscriptions", map[string]any{"endpoint": "https://push.example.com/x", "keys": keys, "locale": "not a locale!"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "locale", gen.InvalidFormat)
	})
	t.Run("delete", func(t *testing.T) {
		if rec := e.do(http.MethodDelete, "/push/subscriptions/"+first.Id.String(), nil); rec.Code != http.StatusNoContent {
			t.Errorf("delete = %d", rec.Code)
		}
		expectProblem(t, e.do(http.MethodDelete, "/push/subscriptions/"+first.Id.String(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodDelete, "/push/subscriptions/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
	})
}

func TestPushSubscriptionsNeedASession(t *testing.T) {
	t.Parallel()
	e, public := pushEnv(t, newPushService(t))
	kept := e.subscribe("https://push.example.com/session")
	p256dh, auth := subscriptionKeys(t)

	expectProblem(t, e.withToken(http.MethodPost, "/push/subscriptions", map[string]any{
		"endpoint": "https://push.example.com/token", "keys": map[string]any{"p256dh": p256dh, "auth": auth}, "locale": "en",
	}), http.StatusForbidden, gen.SessionRequired)
	expectProblem(t, e.withToken(http.MethodDelete, "/push/subscriptions/"+kept.Id.String(), nil), http.StatusForbidden, gen.SessionRequired)

	var id uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT id FROM push_subscriptions").Scan(&id); err != nil || id != kept.Id || e.count(`SELECT count(*) FROM push_subscriptions`) != 1 {
		t.Errorf("subscription = %s, %v, want only %s", id, err, kept.Id)
	}
	if got := decode[gen.PushConfig](t, e.withToken(http.MethodGet, "/push/config", nil), http.StatusOK); got.PublicKey != public {
		t.Errorf("public key = %q", got.PublicKey)
	}
}

func TestPushForANewInboxItemAndExpiredSubscriptions(t *testing.T) {
	t.Parallel()
	service := newPushService(t)
	e, _ := pushEnv(t, service)
	_, project := e.taskFlow()
	e.subscribe(service.srv.URL + "/endpoint")

	// A task that waits on a person is a new inbox item.
	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	// A question is important: nothing is pushed before its wait is over.
	service.waitCount(t, 0)
	e.pushNow()
	service.waitCount(t, 1)
	req := service.requests[0]
	if req.Method != http.MethodPost || !strings.HasPrefix(req.Header.Get("Authorization"), "vapid ") ||
		req.Header.Get("Content-Encoding") != "aes128gcm" || req.Header.Get("TTL") == "" {
		t.Errorf("request = %s %v", req.Method, req.Header)
	}

	// A change that is no new item sends nothing.
	e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "hi"})
	service.waitCount(t, 1)

	// The push service says the subscription is gone: it is removed.
	service.mu.Lock()
	service.status = http.StatusGone
	service.mu.Unlock()
	second := e.started(project.Id)
	e.outcome(second.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	e.pushNow()
	service.waitCount(t, 2)
	// The server removes the subscription after it read the answer, so the request arrives first.
	var n int
	var err error
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err = e.pool.QueryRow(t.Context(), "SELECT count(*) FROM push_subscriptions").Scan(&n); err != nil || n == 0 {
			break
		}
	}
	if err != nil || n != 0 {
		t.Errorf("expired subscriptions left: %d, %v", n, err)
	}
	// And no more pushes follow.
	third := e.started(project.Id)
	e.outcome(third.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	e.pushNow()
	service.waitCount(t, 2)
}

func TestPushRefusedByTheServiceKeepsTheSubscription(t *testing.T) {
	t.Parallel()
	service := newPushService(t)
	service.status = http.StatusInternalServerError
	e, _ := pushEnv(t, service)
	_, project := e.taskFlow()
	e.subscribe(service.srv.URL + "/endpoint")

	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	e.pushNow()
	service.waitCount(t, 1)
	// The claim alone already sets the status and the attempts, so wait until
	// the answer is stored.
	var stored int
	for deadline := time.Now().Add(10 * time.Second); stored == 0; time.Sleep(20 * time.Millisecond) {
		if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM notification_deliveries WHERE last_error = 'status 500'").Scan(&stored); err != nil {
			t.Fatalf("read the deliveries: %v", err)
		}
		if stored == 0 && time.Now().After(deadline) {
			t.Fatal("the refused send was not stored")
		}
	}
	// A retry that is wrongly due by then would be sent.
	time.Sleep(100 * time.Millisecond)
	if claimed, err := e.notifier.SendDue(t.Context()); err != nil || claimed != 0 {
		t.Errorf("claimed = %d, %v, want none", claimed, err)
	}
	service.waitCount(t, 1)
	var status string
	var attempts int
	if err := e.pool.QueryRow(t.Context(), "SELECT status, attempts FROM notification_deliveries").Scan(&status, &attempts); err != nil || status != "pending" || attempts != 1 {
		t.Errorf("delivery = %q after %d attempts, %v, want pending after 1", status, attempts, err)
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM push_subscriptions").Scan(&n); err != nil || n != 1 {
		t.Errorf("subscriptions = %d, %v", n, err)
	}
	if strings.Contains(e.logs.String(), service.srv.URL) {
		t.Error("the endpoint of a subscription is in the log")
	}
}

func TestEventsOfTheResources(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := e.bus.Subscribe(ctx)

	next := func(kind events.Kind) events.Event {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Kind == kind {
					return ev
				}
			case <-deadline:
				t.Fatalf("no %s event", kind)
			}
		}
	}

	w := e.workflow("flow", "a")
	if ev := next(events.KindWorkflow); ev.ID != w.Id {
		t.Errorf("workflow event = %+v", ev)
	}
	project := e.project("shop", w.Id)
	if ev := next(events.KindProject); ev.ID != project.Id || ev.ProjectID == nil {
		t.Errorf("project event = %+v", ev)
	}
	runner := e.runner("r1")
	if ev := next(events.KindRunner); ev.ID != runner {
		t.Errorf("runner event = %+v", ev)
	}
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"name": "shop2"}), http.StatusOK)
	next(events.KindProject)
	decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners/"+runner.String()+"/rotate-token", nil), http.StatusOK)
	next(events.KindRunner)
}

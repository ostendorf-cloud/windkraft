// SPDX-License-Identifier: Elastic-2.0

package notify_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
)

// receiver is a webhook receiver on loopback. It answers with a scripted status.
type receiver struct {
	mu       sync.Mutex
	status   int
	location string
	hits     []hit
	srv      *httptest.Server
}

type hit struct {
	path   string
	header http.Header
	body   []byte
}

func newReceiver(t *testing.T, status int) *receiver {
	t.Helper()
	r := &receiver{status: status}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, hit{path: req.URL.Path, header: req.Header.Clone(), body: body})
		status, location := r.status, r.location
		r.mu.Unlock()
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) hitCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.hits)
}

// client is the client of the channel with the dial check taken out, so that
// it reaches loopback, and with the certificate of the test server. The rest
// is the safe client: it follows no redirect.
func (r *receiver) client() *http.Client {
	c := webhook.SafeClient()
	tr := c.Transport.(*http.Transport)
	tr.DialContext = nil
	tr.TLSClientConfig = r.srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	return c
}

func send(t *testing.T, w *world, client *http.Client, url string, d notify.Delivery, n engine.Notification) notify.Result {
	t.Helper()
	w.exec(`UPDATE user_webhooks SET url = $2 WHERE user_id = $1`, d.UserID, url)
	return notify.NewWebhook(w.pool, client, nil).Send(t.Context(), d, notify.Message{Notification: n, Count: 1})
}

func webhookWorld(t *testing.T) (*world, notify.Delivery, engine.Notification) {
	t.Helper()
	w := newWorld(t)
	user := w.user()
	w.webhook(user, true)
	d := notify.Delivery{ID: uuid.New(), NotificationID: uuid.New(), UserID: user, Channel: notify.ChannelWebhook, Attempt: 1}
	n := engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonHumanStep, Level: engine.LevelImportant, TaskID: w.task, ProjectID: w.project, TaskNumber: 12,
		Title: "Add a login", OccurredAt: time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC),
	}
	return w, d, n
}

func TestWebhookSendsASignedJSONBody(t *testing.T) {
	t.Parallel()
	w, d, n := webhookWorld(t)
	rcv := newReceiver(t, http.StatusNoContent)

	res := send(t, w, rcv.client(), rcv.srv.URL+"/hook", d, n)
	if !res.OK || res.Retry || res.Gone {
		t.Fatalf("result = %+v", res)
	}
	if rcv.hitCount() != 1 {
		t.Fatalf("hits = %d", rcv.hitCount())
	}
	got := rcv.hits[0]
	if got.path != "/hook" {
		t.Errorf("path = %q", got.path)
	}
	for header, want := range map[string]string{
		"Content-Type": "application/json", "User-Agent": "windkraft-notify", notify.DeliveryHeader: d.ID.String(),
		webhook.SignatureHeader: webhook.Sign([]byte("s"), got.body),
	} {
		if got.header.Get(header) != want {
			t.Errorf("header %s = %q, want %q", header, got.header.Get(header), want)
		}
	}
	if !strings.HasPrefix(got.header.Get(webhook.SignatureHeader), "sha256=") {
		t.Errorf("signature = %q", got.header.Get(webhook.SignatureHeader))
	}

	var body map[string]any
	if err := json.Unmarshal(got.body, &body); err != nil {
		t.Fatalf("body: %v\n%s", err, got.body)
	}
	task, _ := body["task"].(map[string]any)
	want := map[string]any{
		"id": d.NotificationID.String(), "event": "task.needs_person", "reason": "human_step", "level": "important", "occurred_at": "2026-12-21T12:30:00Z",
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, body[k], v)
		}
	}
	if task["id"] != w.task.String() || task["number"] != float64(12) || task["project_id"] != w.project.String() || task["title"] != "Add a login" {
		t.Errorf("task = %v", task)
	}
	if secret, ok := body["secret"]; !ok || secret != nil {
		t.Errorf("secret = %v, want null", secret)
	}
	if o, ok := body["orchestrator"]; !ok || o != nil {
		t.Errorf("orchestrator = %v, want null", o)
	}
	if len(body) != len(want)+3 {
		t.Errorf("body has other keys: %s", got.body)
	}
}

func TestWebhookBodyOfADoneTask(t *testing.T) {
	t.Parallel()
	w, d, n := webhookWorld(t)
	n.Kind, n.Reason, n.Level = engine.NotifyDone, "", ""
	rcv := newReceiver(t, http.StatusOK)
	if res := send(t, w, rcv.client(), rcv.srv.URL, d, n); !res.OK {
		t.Fatalf("result = %+v", res)
	}
	var body struct {
		Event  string  `json:"event"`
		Reason *string `json:"reason"`
	}
	if err := json.Unmarshal(rcv.hits[0].body, &body); err != nil || body.Event != "task.done" || body.Reason != nil {
		t.Errorf("body = %+v, %v\n%s", body, err, rcv.hits[0].body)
	}
	for _, field := range []string{`"reason":null`, `"level":null`} {
		if !strings.Contains(string(rcv.hits[0].body), field) {
			t.Errorf("the body has no %s: %s", field, rcv.hits[0].body)
		}
	}
}

func TestWebhookStatusMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status int
		want   notify.Result
	}{
		{http.StatusOK, notify.Result{OK: true}},
		{http.StatusAccepted, notify.Result{OK: true}},
		{http.StatusServiceUnavailable, notify.Result{Retry: true, Detail: "status 503"}},
		{http.StatusInternalServerError, notify.Result{Retry: true, Detail: "status 500"}},
		{http.StatusTooManyRequests, notify.Result{Retry: true, Detail: "status 429"}},
		{http.StatusBadRequest, notify.Result{Detail: "status 400"}},
		{http.StatusNotFound, notify.Result{Detail: "status 404"}},
		{http.StatusGone, notify.Result{Detail: "status 410"}},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			t.Parallel()
			w, d, n := webhookWorld(t)
			rcv := newReceiver(t, tt.status)
			if got := send(t, w, rcv.client(), rcv.srv.URL, d, n); got != tt.want {
				t.Errorf("result = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWebhookDoesNotFollowARedirect(t *testing.T) {
	t.Parallel()
	w, d, n := webhookWorld(t)
	target := newReceiver(t, http.StatusOK)
	rcv := newReceiver(t, http.StatusFound)
	rcv.location = target.srv.URL + "/elsewhere"
	res := send(t, w, rcv.client(), rcv.srv.URL, d, n)
	if res.OK || res.Retry || res.Detail != "status 302" {
		t.Errorf("result = %+v", res)
	}
	if target.hitCount() != 0 {
		t.Error("the redirect was followed")
	}
}

func TestWebhookRefusesAPrivateAddress(t *testing.T) {
	t.Parallel()
	w, d, n := webhookWorld(t)
	rcv := newReceiver(t, http.StatusOK)
	// The default client dials only public addresses, and the server is on loopback.
	res := send(t, w, nil, rcv.srv.URL, d, n)
	if res.OK || !res.Retry || res.Detail != "the request failed" {
		t.Errorf("result = %+v", res)
	}
	if strings.Contains(res.Detail, rcv.srv.URL) {
		t.Error("the detail names the URL")
	}
	if rcv.hitCount() != 0 {
		t.Error("the receiver on a private address was called")
	}
}

func TestWebhookOfAUserWithoutOneIsGone(t *testing.T) {
	t.Parallel()
	w, d, n := webhookWorld(t)
	ch := notify.NewWebhook(w.pool, nil, nil)
	w.exec(`UPDATE user_webhooks SET enabled = false`)
	if res := ch.Send(t.Context(), d, notify.Message{Notification: n, Count: 1}); !res.Gone {
		t.Errorf("disabled: result = %+v", res)
	}
	w.exec(`DELETE FROM user_webhooks`)
	if res := ch.Send(t.Context(), d, notify.Message{Notification: n, Count: 1}); !res.Gone {
		t.Errorf("deleted: result = %+v", res)
	}
}

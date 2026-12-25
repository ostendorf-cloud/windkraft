// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// pushService is a stand-in for the push service of a browser vendor.
type pushService struct {
	mu       sync.Mutex
	status   int
	requests int
	urgency  string
	// authorization is the VAPID header of the last request.
	authorization string
	srv           *httptest.Server
}

func newPushService(t *testing.T, status int) *pushService {
	t.Helper()
	p := &pushService{status: status}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.urgency = r.Header.Get("Urgency")
		p.authorization = r.Header.Get("Authorization")
		p.requests++
		p.mu.Unlock()
		w.WriteHeader(p.status)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

type fixture struct {
	pool    *pgxpool.Pool
	service *Service
	push    *pushService
	logs    *bytes.Buffer
	subID   uuid.UUID
}

func newFixture(t *testing.T, status int) *fixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	f := &fixture{pool: pool, push: newPushService(t, status), logs: &bytes.Buffer{}}
	f.service = New(Options{
		Pool: pool, PublicKey: public, PrivateKey: private, Subject: "mailto:ops@example.com",
		Logger: slog.New(slog.NewTextHandler(f.logs, nil)), Client: f.push.srv.Client(),
	})

	var user uuid.UUID
	if err := pool.QueryRow(t.Context(), `INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 1, 'tester', 'https://example.com/a.png', now(), now()) RETURNING id`).Scan(&user); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	if err := pool.QueryRow(t.Context(), `INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, locale) VALUES ($1, $2, $3, $4, 'de-DE') RETURNING id`,
		user, f.push.srv.URL+"/endpoint", base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(secret)).Scan(&f.subID); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	return f
}

func (f *fixture) delivery() notify.Delivery {
	id := f.subID
	return notify.Delivery{ID: uuid.New(), NotificationID: uuid.New(), Channel: notify.ChannelPush, PushSubscriptionID: &id, Attempt: 1}
}

func (f *fixture) subscriptions(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM push_subscriptions`).Scan(&n); err != nil {
		t.Fatalf("count subscriptions: %v", err)
	}
	return n
}

var task = engine.Notification{Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonHumanStep, TaskID: uuid.New(), TaskNumber: 3, Title: "A task"}

func message(n engine.Notification) notify.Message {
	return notify.Message{Notification: n, Count: 1}
}

func TestSendSetsTheUrgency(t *testing.T) {
	t.Parallel()
	for level, want := range map[engine.Level]string{engine.LevelUrgent: "high", engine.LevelImportant: "normal", "": "normal"} {
		f := newFixture(t, http.StatusCreated)
		n := task
		n.Level = level
		if got := f.service.Send(t.Context(), f.delivery(), message(n)); !got.OK {
			t.Fatalf("result = %+v", got)
		}
		if f.push.urgency != want {
			t.Errorf("level %q: urgency = %q, want %q", level, f.push.urgency, want)
		}
	}
}

func TestSendSignsTheSubject(t *testing.T) {
	t.Parallel()
	for _, subject := range []string{"mailto:ops@example.com", "https://example.com/contact"} {
		t.Run(subject, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, http.StatusCreated)
			f.service.subject = subject
			if got := f.service.Send(t.Context(), f.delivery(), message(task)); !got.OK {
				t.Fatalf("result = %+v", got)
			}
			// The header is "vapid t=<token>, k=<public key>".
			token, _, _ := strings.Cut(strings.TrimPrefix(f.push.authorization, "vapid t="), ",")
			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatalf("the token has %d parts, want 3", len(parts))
			}
			payload, err := base64.RawURLEncoding.DecodeString(parts[1])
			if err != nil {
				t.Fatalf("decode the claims: %v", err)
			}
			var claims struct {
				Sub string `json:"sub"`
			}
			if err := json.Unmarshal(payload, &claims); err != nil {
				t.Fatalf("read the claims: %v", err)
			}
			if claims.Sub != subject {
				t.Errorf("sub = %q, want %q", claims.Sub, subject)
			}
		})
	}
}

func TestGroupedPayload(t *testing.T) {
	t.Parallel()
	n := engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonHumanStep, Level: engine.LevelImportant,
		TaskID: uuid.New(), TaskNumber: 3, Title: "A task",
	}
	got, err := json.Marshal(payloadOf(notify.Message{Notification: n, Count: 3}, "de"))
	if err != nil {
		t.Fatal(err)
	}
	// It stands for several items, so it names no task to open.
	const want = `{"title":"A task","reason":"grouped","locale":"de","level":"important","count":3}`
	var g, w map[string]any
	if json.Unmarshal(got, &g) != nil || json.Unmarshal([]byte(want), &w) != nil || !reflect.DeepEqual(g, w) {
		t.Errorf("payload = %s, want %s", got, want)
	}
}

func TestSend(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		status       int
		want         notify.Result
		keepsSub     bool
		wantRequests int
	}{
		{"created", http.StatusCreated, notify.Result{OK: true}, true, 1},
		{"gone", http.StatusGone, notify.Result{Gone: true, Detail: "status 410"}, false, 1},
		{"not found", http.StatusNotFound, notify.Result{Gone: true, Detail: "status 404"}, false, 1},
		{"unavailable", http.StatusServiceUnavailable, notify.Result{Retry: true, Detail: "status 503"}, true, 1},
		{"too many requests", http.StatusTooManyRequests, notify.Result{Retry: true, Detail: "status 429"}, true, 1},
		{"refused", http.StatusBadRequest, notify.Result{Detail: "status 400"}, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, tt.status)
			got := f.service.Send(t.Context(), f.delivery(), message(task))
			if got != tt.want {
				t.Errorf("result = %+v, want %+v", got, tt.want)
			}
			if f.push.requests != tt.wantRequests {
				t.Errorf("requests = %d, want %d", f.push.requests, tt.wantRequests)
			}
			if kept := f.subscriptions(t) == 1; kept != tt.keepsSub {
				t.Errorf("subscription kept = %v, want %v", kept, tt.keepsSub)
			}
			if strings.Contains(f.logs.String(), f.push.srv.URL) {
				t.Errorf("the endpoint is in the log:\n%s", f.logs.String())
			}
		})
	}
}

func TestSendWithoutASubscriptionIsGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, http.StatusCreated)
	d := f.delivery()
	if _, err := f.pool.Exec(t.Context(), `DELETE FROM push_subscriptions`); err != nil {
		t.Fatal(err)
	}
	if got := f.service.Send(t.Context(), d, message(task)); !got.Gone {
		t.Errorf("deleted subscription: result = %+v", got)
	}
	d.PushSubscriptionID = nil
	if got := f.service.Send(t.Context(), d, message(task)); !got.Gone {
		t.Errorf("no subscription ID: result = %+v", got)
	}
	if f.push.requests != 0 {
		t.Errorf("requests = %d", f.push.requests)
	}
}

func TestSendWhilePushIsOffIsGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, http.StatusCreated)
	off := New(Options{Pool: f.pool, Logger: slog.New(slog.DiscardHandler)})
	if got := off.Send(t.Context(), f.delivery(), message(task)); !got.Gone || f.push.requests != 0 {
		t.Errorf("result = %+v, requests = %d", got, f.push.requests)
	}
}

func TestReasonOfTheMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		n    engine.Notification
		want gen.NotificationReason
	}{
		{engine.Notification{Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonHumanStep}, gen.NotificationReasonHumanStep},
		{engine.Notification{Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonNeedsAttention}, gen.NotificationReasonNeedsAttention},
		{engine.Notification{Kind: engine.NotifyDone}, gen.NotificationReasonDone},
		{engine.Notification{Kind: engine.NotifyRunnerNotReady, Reason: "login"}, gen.NotificationReasonRunnerNotReady},
		{engine.Notification{Kind: engine.NotifyUsageReview}, gen.NotificationReasonUsageReview},
		{engine.Notification{Kind: engine.NotifyRunnerDisconnected}, gen.NotificationReasonRunnerDisconnected},
	}
	for _, tt := range tests {
		if got := reasonOf(tt.n); got != tt.want {
			t.Errorf("reasonOf(%+v) = %s, want %s", tt.n, got, tt.want)
		}
	}
}

func TestTitleIsCut(t *testing.T) {
	t.Parallel()
	if got := title(strings.Repeat("ä", 300)); len([]rune(got)) != 200 {
		t.Errorf("title has %d characters", len([]rune(got)))
	}
	if got := title("short"); got != "short" {
		t.Errorf("title = %q", got)
	}
}

func TestPayload(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("01920000-0000-7000-8000-000000000001")
	tests := []struct {
		name string
		n    engine.Notification
		want string
	}{
		{
			"a task",
			engine.Notification{Kind: engine.NotifyDone, TaskID: id, TaskNumber: 3, Title: "A task"},
			`{"locale":"de","reason":"done","task_id":"01920000-0000-7000-8000-000000000001","task_number":3,"title":"A task"}`,
		},
		{
			"a runner that is not connected",
			engine.Notification{Kind: engine.NotifyRunnerDisconnected, RunnerID: id, Title: "box", Since: new(time.Date(2026, 12, 25, 1, 30, 0, 0, time.UTC))},
			`{"locale":"de","reason":"runner_disconnected","runner_id":"01920000-0000-7000-8000-000000000001","since":"2026-12-25T01:30:00Z","title":"box"}`,
		},
		{
			"a runner",
			engine.Notification{Kind: engine.NotifyRunnerNotReady, Reason: "host_key", RunnerID: id, Title: "box"},
			`{"cause":"host_key","locale":"de","reason":"runner_not_ready","runner_id":"01920000-0000-7000-8000-000000000001","title":"box"}`,
		},
	}
	for _, tt := range tests {
		got, err := json.Marshal(payloadOf(message(tt.n), "de"))
		if err != nil {
			t.Fatal(err)
		}
		var g, w map[string]any
		if json.Unmarshal(got, &g) != nil || json.Unmarshal([]byte(tt.want), &w) != nil || !reflect.DeepEqual(g, w) {
			t.Errorf("%s: payload = %s, want %s", tt.name, got, tt.want)
		}
	}
}

// The push about a silent orchestrator is sent also with many long titles: it
// names the held items by number only.
func TestSendForASilentOrchestratorFits(t *testing.T) {
	t.Parallel()
	f := newFixture(t, http.StatusCreated)
	held := make([]engine.HeldItem, 10)
	for i := range held {
		held[i] = engine.HeldItem{Number: int64(1000 + i), Title: strings.Repeat("風", 200)}
	}
	n := engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonOrchestratorNotReacting, Level: engine.LevelImportant,
		Orchestrator: &engine.NotReacting{Cause: gen.CauseNoCall, Since: time.Now(), Moved: 3, HeldTotal: 11, Held: held},
	}
	if got := f.service.Send(t.Context(), f.delivery(), message(n)); !got.OK {
		t.Fatalf("result = %+v", got)
	}
	o := payloadOf(message(n), "de-DE").Orchestrator
	if o.Moved != 3 || o.HeldTotal != 11 || len(o.Held) != 10 || o.Held[9].Number != 1009 || o.Held[9].Title != "" {
		t.Errorf("payload = %+v", o)
	}
}

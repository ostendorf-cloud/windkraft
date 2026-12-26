// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// refuseAll is a session check that accepts nobody.
type refuseAll struct{}

func (refuseAll) CheckSession(context.Context, string) error {
	return auth.ErrUnauthenticated
}

func (refuseAll) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
}

func (refuseAll) SessionCookieName() string { return "__Host-session" }

// stream connects to the event stream and returns its lines on a channel.
func stream(ctx context.Context, t *testing.T, url string, cancel context.CancelFunc) (*http.Response, <-chan string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/events", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Host = testHost
	resp, err := newClient(t).Do(req)
	if err != nil {
		cancel()
		t.Fatalf("connect: %v", err)
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return resp, lines
}

func nextLine(t *testing.T, lines <-chan string) (string, bool) {
	t.Helper()
	select {
	case l, ok := <-lines:
		return l, ok
	case <-time.After(waitLimit):
		t.Fatal("timed out waiting for a line of the stream")
		return "", false
	}
}

// untilClosed reads the lines until the stream ends, but not for longer than waitLimit.
func untilClosed(t *testing.T, lines <-chan string) {
	t.Helper()
	deadline := time.After(waitLimit)
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the stream did not end")
		}
	}
}

func TestEventStream(t *testing.T) {
	t.Parallel()
	bus := events.NewMemory()
	lc := httpserver.NewLifecycle()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Events, o.EventsKeepAlive, o.Lifecycle = bus, 50*time.Millisecond, lc
	})
	svc, err := httpserver.Listen(t.Context(), httpserver.NewServer("127.0.0.1:0", h))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	runCtx, stop := context.WithCancel(t.Context())
	runDone := make(chan error, 1)
	go func() { runDone <- httpserver.Run(runCtx, nopLogger(), 5*time.Second, 0, lc, svc) }()
	url := "http://" + svc.Listener.Addr().String()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resp, lines := stream(ctx, t, url, cancel)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("response = %d %v", resp.StatusCode, resp.Header)
	}

	t.Run("a comment line keeps the stream open", func(t *testing.T) {
		if l, _ := nextLine(t, lines); l != ": keep-alive" {
			t.Errorf("first line = %q", l)
		}
	})
	t.Run("an event is named and carries its data", func(t *testing.T) {
		id, task, project := uuid.New(), uuid.New(), uuid.New()
		bus.Publish(events.Event{Kind: events.KindTask, ID: id, TaskID: &task, ProjectID: &project})
		var name, data string
		for name == "" || data == "" {
			l, ok := nextLine(t, lines)
			if !ok {
				t.Fatal("the stream ended")
			}
			switch {
			case strings.HasPrefix(l, "event: "):
				name = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: "):
				data = strings.TrimPrefix(l, "data: ")
			}
		}
		var got struct {
			ID        uuid.UUID  `json:"id"`
			TaskID    *uuid.UUID `json:"task_id"`
			ProjectID *uuid.UUID `json:"project_id"`
		}
		if err := json.Unmarshal([]byte(data), &got); err != nil || name != "task" || got.ID != id || *got.TaskID != task || *got.ProjectID != project {
			t.Errorf("event = %q %q: %v", name, data, err)
		}
	})
	t.Run("the shutdown ends the stream", func(t *testing.T) {
		stop()
		untilClosed(t, lines)
		if err := recv(t, runDone, "Run to return"); err != nil {
			t.Errorf("Run = %v", err)
		}
	})
}

// subscribeSpy records what the response looked like when the handler subscribed.
// Its subscription is closed, so the handler ends by itself.
type subscribeSpy struct {
	recorder *httptest.ResponseRecorder
	calls    int
	flushed  bool
}

func (*subscribeSpy) Publish(events.Event) {}

func (s *subscribeSpy) Subscribe(context.Context) <-chan events.Event {
	s.calls++
	s.flushed = s.recorder.Flushed
	ch := make(chan events.Event)
	close(ch)
	return ch
}

// A client that sees the stream open must not miss an event after that.
func TestEventStreamSubscribesBeforeItOpens(t *testing.T) {
	t.Parallel()
	spy := &subscribeSpy{recorder: httptest.NewRecorder()}
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Events = spy })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/events", nil)
	req.Host = testHost

	h.ServeHTTP(spy.recorder, req)

	if spy.calls != 1 || spy.flushed {
		t.Errorf("Subscribe calls = %d, flushed before it = %t; want 1 call before the first flush", spy.calls, spy.flushed)
	}
}

func TestEventStreamNeedsASession(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Events, o.Sessions = events.NewMemory(), refuseAll{}
	})
	rec := do(h, http.MethodGet, "/v1/events", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestEventStreamEndsWhenTheClientGoes(t *testing.T) {
	t.Parallel()
	bus := events.NewMemory()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Events = bus })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(t.Context())

	resp, lines := stream(ctx, t, srv.URL, cancel)
	defer func() { _ = resp.Body.Close() }()
	cancel()
	untilClosed(t, lines)
}

// asUser accepts every session as this user.
type asUser struct{ id uuid.UUID }

func (asUser) CheckSession(context.Context, string) error { return nil }

func (a asUser) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{ID: a.id}, uuid.Nil, nil
}

func (asUser) SessionCookieName() string { return "__Host-session" }

// sent is a bus that has these events for a subscriber and then closes.
type sent []events.Event

func (sent) Publish(events.Event) {}

func (s sent) Subscribe(context.Context) <-chan events.Event {
	ch := make(chan events.Event, len(s))
	for _, e := range s {
		ch <- e
	}
	close(ch)
	return ch
}

// An event of one person, for example about their incoming item, reaches no
// other. An event without a person reaches everyone.
func TestEventStreamKeepsTheEventsOfAPersonToThem(t *testing.T) {
	t.Parallel()
	owner, other := uuid.New(), uuid.New()
	mine, everyones := uuid.New(), uuid.New()
	bus := sent{{Kind: events.KindIncoming, ID: mine, UserID: &owner}, {Kind: events.KindTask, ID: everyones}}
	for _, tt := range []struct {
		name string
		user uuid.UUID
		mine bool
	}{{"the owner", owner, true}, {"another user", other, false}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Events, o.Sessions = bus, asUser{id: tt.user} })
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/events", nil)
			req.Host = testHost
			req.Header.Set("Cookie", "__Host-session=x")
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			got := rec.Body.String()
			if strings.Contains(got, mine.String()) != tt.mine || !strings.Contains(got, everyones.String()) {
				t.Errorf("status %d, stream = %q", rec.Code, got)
			}
			if strings.Contains(got, "user_id") || strings.Contains(got, owner.String()) {
				t.Errorf("the event names the owner: %q", got)
			}
		})
	}
}

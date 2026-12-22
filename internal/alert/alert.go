// SPDX-License-Identifier: Elastic-2.0

// Package alert sends the alarms for an operator to one webhook. The URL, the
// secret and the threshold come from the environment. The sender is off when
// no URL is set.
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
)

// SignatureHeader carries "sha256=" and the hex HMAC-SHA256 of the body.
const SignatureHeader = webhook.SignatureHeader

// Delivery constants.
const (
	// queueSize bounds the alerts that wait for the worker.
	queueSize = 256
	// requestTimeout bounds one POST.
	requestTimeout = 10 * time.Second
	// attempts is how many times one alert is sent at most.
	attempts = 3
)

// Options are the inputs of a Sender.
type Options struct {
	// URL is the webhook. Empty means off. It is a secret: it is never logged.
	URL string
	// Secret signs the body when set.
	Secret string
	Logger *slog.Logger
	// Client sends the requests. The default does not follow redirects.
	Client *http.Client
	// Backoff is the wait before the second and the third attempt. The
	// default is 1 s and 5 s. Tests shorten it.
	Backoff []time.Duration
}

// Sender queues alerts and posts them from one worker, so a caller never
// waits for the receiver.
type Sender struct {
	url     string
	secret  []byte
	target  string // scheme and host of the URL, for the log
	logger  *slog.Logger
	client  *http.Client
	backoff []time.Duration

	queue    chan engine.Alert
	startMu  sync.Once
	closed   chan struct{}
	done     chan struct{}
	dropMu   sync.Mutex
	dropping bool
}

// New returns a sender. A sender without a URL does nothing.
func New(o Options) *Sender {
	s := &Sender{
		url: o.URL, secret: []byte(o.Secret), logger: o.Logger, client: o.Client, backoff: o.Backoff,
		queue: make(chan engine.Alert, queueSize), closed: make(chan struct{}), done: make(chan struct{}),
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.client == nil {
		s.client = &http.Client{
			// Closing the idle connections of the shared transport, as
			// httptest.Server.Close does, can break a post of this sender.
			Transport:     http.DefaultTransport.(*http.Transport).Clone(),
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if s.backoff == nil {
		s.backoff = []time.Duration{time.Second, 5 * time.Second}
	}
	if u, err := url.Parse(o.URL); err == nil {
		s.target = u.Scheme + "://" + u.Host
	}
	return s
}

// Enabled reports whether alerts are sent.
func (s *Sender) Enabled() bool { return s.url != "" }

// Alert queues an alert. It never waits. A full queue drops the alert and
// logs one warning for each burst of drops.
func (s *Sender) Alert(ctx context.Context, a engine.Alert) {
	if !s.Enabled() {
		return
	}
	select {
	case <-s.closed:
		return
	default:
	}
	s.startMu.Do(func() { go s.work() }) //nolint:contextcheck // The worker belongs to the sender, not to the caller.
	select {
	case <-s.closed:
	case s.queue <- a:
		// A burst of drops ends when the queue has drained, not when the worker
		// frees one slot that the next call fills at once.
		if len(s.queue) == 0 {
			s.dropMu.Lock()
			s.dropping = false
			s.dropMu.Unlock()
		}
	default:
		s.dropMu.Lock()
		first := !s.dropping
		s.dropping = true
		s.dropMu.Unlock()
		if first {
			s.logger.WarnContext(ctx, "alert: the queue is full, alerts are dropped", "queue_size", queueSize, "target", s.target)
		}
	}
}

// Close stops the worker after the alerts that wait were sent, or after the
// context ends. Nothing is queued after it.
func (s *Sender) Close(ctx context.Context) {
	select {
	case <-s.closed:
		return
	default:
		close(s.closed)
	}
	s.startMu.Do(func() { close(s.done) }) // No worker ever ran.
	select {
	case <-s.done:
	case <-ctx.Done():
	}
}

func (s *Sender) work() {
	defer close(s.done)
	for {
		select {
		case a := <-s.queue:
			s.deliver(a)
		case <-s.closed:
			// Drain what waits, bounded by the callers' close deadline.
			for {
				select {
				case a := <-s.queue:
					s.deliver(a)
				default:
					return
				}
			}
		}
	}
}

// payload is the JSON body of an alert.
type payload struct {
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	Severity   string    `json:"severity"`
	Message    string    `json:"message"`
	Task       *taskRef  `json:"task,omitempty"`
	Run        *idRef    `json:"run,omitempty"`
	Runner     *idRef    `json:"runner,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

type idRef struct {
	ID string `json:"id"`
}

type taskRef struct {
	ID        string `json:"id"`
	Number    int64  `json:"number"`
	ProjectID string `json:"project_id,omitempty"`
}

// Body encodes an alert as the JSON body of the webhook.
func Body(a engine.Alert) ([]byte, error) {
	p := payload{
		Event: a.Event, Status: a.Status, Severity: a.Severity, Message: a.Message, Reason: a.Reason,
		OccurredAt: a.OccurredAt.UTC().Truncate(time.Second),
	}
	if a.TaskID != nil {
		p.Task = &taskRef{ID: a.TaskID.String(), Number: a.TaskNumber}
		if a.ProjectID != nil {
			p.Task.ProjectID = a.ProjectID.String()
		}
	}
	if a.RunID != nil {
		p.Run = &idRef{ID: a.RunID.String()}
	}
	if a.RunnerID != nil {
		p.Runner = &idRef{ID: a.RunnerID.String()}
	}
	return json.Marshal(p)
}

// Sign returns the value of the signature header for a body.
func Sign(secret, body []byte) string { return webhook.Sign(secret, body) }

// deliver posts one alert with up to three attempts.
func (s *Sender) deliver(a engine.Alert) {
	body, err := Body(a)
	if err != nil {
		s.logger.Error("alert: encode", "event", a.Event, "error", err)
		return
	}
	var last string
	for i := range attempts {
		if i > 0 {
			wait := s.backoff[min(i-1, len(s.backoff)-1)]
			select {
			case <-time.After(wait):
			case <-s.closed:
				// Closing: no more waits, one quick retry is not worth it.
				s.logger.Warn("alert: not delivered, the server is closing", "event", a.Event, "target", s.target)
				return
			}
		}
		retry, detail := s.post(body)
		if detail == "" {
			return
		}
		last = detail
		if !retry {
			break
		}
	}
	s.logger.Warn("alert: not delivered", "event", a.Event, "target", s.target, "error", last)
}

// post sends the body once. It returns an empty detail on success, and
// whether a failure is worth a retry.
func (s *Sender) post(body []byte) (retry bool, detail string) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return false, "build the request" // The error can quote the URL.
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "windkraft-alert")
	if len(s.secret) > 0 {
		req.Header.Set(SignatureHeader, Sign(s.secret, body))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// The error of the client quotes the URL: keep only that it failed.
		return true, "the request failed"
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return false, ""
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return true, fmt.Sprintf("status %d", resp.StatusCode)
	default:
		return false, fmt.Sprintf("status %d", resp.StatusCode)
	}
}

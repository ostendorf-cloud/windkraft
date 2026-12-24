// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeServer welcomes each connection and hands it to then, as a WebSocket and as the pipe below it.
// It reports the time of each welcome.
func fakeServer(t *testing.T, then func(context.Context, *websocket.Conn, net.Conn)) (client *http.Client, welcomes <-chan time.Time) {
	t.Helper()
	p := pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
	at := make(chan time.Time, 100)
	raw := make(chan net.Conn, 1)
	srv := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		if _, _, err := ws.Read(r.Context()); err != nil {
			return
		}
		data, err := wire.Marshal(hostwire.Welcome{Type: wire.TypeWelcome, HeartbeatSeconds: 15})
		if err != nil {
			t.Error(err)
		}
		if err := ws.Write(r.Context(), websocket.MessageText, data); err != nil {
			return
		}
		at <- time.Now()
		then(r.Context(), ws, <-raw)
	})}
	go func() { _ = srv.Serve(p) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		p.conns <- b
		raw <- b
		return a, nil
	}}}, at
}

func TestTheServiceLeavesASilentServer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, welcomes := fakeServer(t, func(_ context.Context, _ *websocket.Conn, pipe net.Conn) {
			// It takes the bytes and answers nothing, as a lost NAT entry looks to the service.
			_, _ = io.Copy(io.Discard, pipe)
		})
		ctx, cancel := context.WithCancel(t.Context())
		s := &Service{Server: "http://localhost", Version: "1.2.3", Log: slog.New(slog.DiscardHandler), client: client}
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		first := <-welcomes
		select {
		case second := <-welcomes:
			if took := second.Sub(first); took > 30*time.Second {
				t.Errorf("the second connection came after %s", took)
			}
		case <-time.After(10 * time.Minute):
			t.Error("the service still holds the connection to a silent server")
		}
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// An update runs in the loop that reads, so the service sees no answer to a ping while it runs.
func TestALongUpdateKeepsTheConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		said := make(chan string, 1)
		client, _ := fakeServer(t, func(ctx context.Context, ws *websocket.Conn, _ net.Conn) {
			data, err := wire.Marshal(hostwire.HostServiceUpdate{Type: hostwire.TypeHostServiceUpdate, Version: "1.2.4"})
			if err != nil {
				t.Error(err)
			}
			if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
				return
			}
			beats := 0
			for {
				_, data, err := ws.Read(ctx)
				if err != nil {
					said <- "the connection ended: " + err.Error()
					return
				}
				frame, err := hostwire.ParseHostFrame(data)
				if err != nil {
					t.Error(err)
				}
				switch f := frame.(type) {
				case *hostwire.Heartbeat:
					beats++
				case *hostwire.HostFinished:
					if beats < 10 {
						t.Errorf("%d heartbeats during the update", beats)
					}
					said <- f.Error
					return
				}
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		s := &Service{
			Server: "http://localhost", Version: "1.2.3", Log: slog.New(slog.DiscardHandler), client: client,
			Updater: &Updater{
				Dir:    t.TempDir(),
				Cosign: ops.Cosign{URL: map[string]string{runtime.GOARCH: "http://localhost/cosign"}, SHA256: map[string]string{runtime.GOARCH: "0"}},
				Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
					time.Sleep(3 * time.Minute)
					return nil, errors.New("the download failed")
				})},
			},
		}
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		if got := <-said; !strings.Contains(got, "the download failed") {
			t.Errorf("the server got %q", got)
		}
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestTheServiceTriesAgainWithAGrowingPause(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var tries []time.Time
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			if tries = append(tries, time.Now()); len(tries) == 9 {
				cancel()
			}
			return nil, errors.New("no route")
		})}
		s := &Service{Server: "https://windkraft.example.com", Version: "1.2.3", Log: slog.New(slog.DiscardHandler), client: client}
		if err := s.Run(ctx); err != nil {
			t.Fatal(err)
		}
		for i, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
			want *= time.Second
			if got := tries[i+1].Sub(tries[i]); got < want/2 || got > want {
				t.Errorf("pause %d = %s, want between %s and %s", i+1, got, want/2, want)
			}
		}
	})
}

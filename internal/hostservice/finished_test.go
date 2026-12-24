// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// stuckRemote blocks each command until the test lets one fail or the connection ends.
type stuckRemote struct{ fail chan struct{} }

func (r stuckRemote) Run(ctx context.Context, _ string, _ []byte) (ops.Result, error) {
	select {
	case <-r.fail:
		return ops.Result{}, errors.New("the test ends this command")
	case <-ctx.Done():
		return ops.Result{}, ctx.Err()
	}
}

func (r stuckRemote) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return r.Run(ctx, command, stdin)
}
func (stuckRemote) Root() bool   { return true }
func (stuckRemote) Close() error { return nil }

// pipeListener accepts the one connection of the test.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l pipeListener) Close() error { close(l.done); return nil }
func (pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// socketPair returns both ends of a WebSocket over net.Pipe: a write waits until the other end reads.
func socketPair(t *testing.T) (service, server *websocket.Conn) {
	t.Helper()
	l := pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
	accepted := make(chan *websocket.Conn, 1)
	srv := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
		}
		accepted <- ws
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	client := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		l.conns <- b
		return a, nil
	}}}
	service, resp, err := websocket.Dial(t.Context(), "ws://windkraft.example.com", &websocket.DialOptions{HTTPClient: client})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	server = <-accepted
	t.Cleanup(func() { _ = service.CloseNow(); _ = server.CloseNow() })
	return service, server
}

func TestAFinishedOperationKeepsTheNextOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		service, server := socketPair(t)
		ctx, cancel := context.WithCancel(t.Context())
		remote := stuckRemote{fail: make(chan struct{})}
		c := &session{s: &Service{Server: "https://windkraft.example.com", Version: "1.2.3", Remote: remote}, ws: service, ctx: ctx}
		defer func() {
			cancel()
			c.wg.Wait()
		}()
		// read reads frames until the step os, the first one with a command, has the state in the operation.
		read := func(op uuid.UUID, state gen.HostStepState) {
			t.Helper()
			for {
				var f hostwire.HostSteps
				_, data, err := server.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, &f); err != nil {
					t.Fatal(err)
				}
				for _, step := range f.Steps {
					if f.ID == op && step.Key == "os" && step.State == state {
						return
					}
				}
			}
		}
		first, second := uuid.New(), uuid.New()
		c.start(&hostwire.HostOperation{ID: first, Kind: "check"})
		read(first, gen.HostStepStateRunning)
		remote.fail <- struct{}{}
		read(first, gen.HostStepStateFailed)
		// The first operation is free, and its HostFinished waits until the server reads it.
		synctest.Wait()
		c.start(&hostwire.HostOperation{ID: second, Kind: "check"})
		read(second, gen.HostStepStateRunning)
		// The first operation has returned, and the second one waits for its command.
		synctest.Wait()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.running == nil || c.running.op != second {
			t.Errorf("running = %+v, want the second operation: its replies are dropped", c.running)
		}
	})
}

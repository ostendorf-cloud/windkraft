// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
)

// dbProxy stands between the server and its database, so a test can cut the connection.
type dbProxy struct {
	url string

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	down  bool
	// cutAt ends the connection once, before a statement with this text reaches the database.
	cutAt string
}

func newDBProxy(t *testing.T, databaseURL string) *dbProxy {
	t.Helper()
	config, err := pgconn.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	network, address := pgconn.NetworkAddress(config.Host, config.Port)
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // The listener ends with the test.
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Del("host")
	q.Del("port")
	u.Host, u.RawQuery = l.Addr().String(), q.Encode()
	p := &dbProxy{url: u.String(), conns: map[net.Conn]struct{}{}}
	t.Cleanup(func() { _ = l.Close(); p.setDown(true) })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial(network, address) //nolint:noctx // The proxy closes it.
			if err != nil {
				_ = client.Close()
				continue
			}
			if !p.add(client, server) {
				continue
			}
			go p.copy(server, client, true)
			go p.copy(client, server, false)
		}
	}()
	return p
}

// add keeps the pair, or closes it while the database is down.
func (p *dbProxy) add(pair ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range pair {
		if p.down {
			_ = c.Close()
			continue
		}
		p.conns[c] = struct{}{}
	}
	return !p.down
}

func (p *dbProxy) copy(to, from net.Conn, statements bool) {
	defer func() { _ = to.Close(); _ = from.Close() }()
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if statements && p.cut(buf[:n]) {
			return
		}
		if _, werr := to.Write(buf[:n]); err != nil || werr != nil {
			return
		}
	}
}

func (p *dbProxy) cut(data []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cutAt == "" || !bytes.Contains(data, []byte(p.cutAt)) {
		return false
	}
	p.cutAt = ""
	return true
}

func (p *dbProxy) setCutAt(statement string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cutAt = statement
}

// setDown ends every connection and refuses new ones until the database is up again.
func (p *dbProxy) setDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	if down {
		for c := range p.conns {
			_ = c.Close()
			delete(p.conns, c)
		}
	}
}

func TestAnOperationEndsWhenTheDatabaseIsBack(t *testing.T) {
	t.Parallel()
	proxy := newDBProxy(t, dbtest.NewMigrated(t))
	e := newCommandEnvOn(t, proxy.url)
	created, token := e.commandHost()
	p := e.hello(created.Id, token, "1.2.3")
	started := e.check(created.Id)
	op := next[*hostwire.HostOperation](p)
	p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op.ID, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateSucceeded}}})
	e.until(created.Id, "at the step os", func(h gen.Host) bool {
		return h.LastOperation != nil && len(h.LastOperation.Steps) == 3
	})

	proxy.setDown(true)
	p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op.ID, OK: true})
	for deadline := time.Now().Add(15 * time.Second); !strings.Contains(e.logs.String(), "save the end of a host operation"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no write failed")
		}
	}
	proxy.setDown(false)
	// The pool still holds connections that the cut ended.
	e.pool.Reset()

	if done := e.waitOperation(created.Id, started.Id); done.State != gen.HostOperationStateSucceeded || done.EndedAt == nil {
		t.Errorf("operation = %+v", done)
	}
	e.check(created.Id)
	next[*hostwire.HostOperation](p)
}

func TestAMessageTheDatabaseRefusesDoesNotBlockTheHost(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, token := e.commandHost()
	p := e.hello(created.Id, token, "1.2.3")
	started := e.check(created.Id)
	op := next[*hostwire.HostOperation](p)
	p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op.ID, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateFailed, Message: "a\x00b"}}})
	p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op.ID})
	done := e.waitOperation(created.Id, started.Id)
	if last := done.Steps[len(done.Steps)-1]; done.State != gen.HostOperationStateFailed || last.Message != "a\uFFFDb" {
		t.Errorf("operation = %+v", done)
	}
}

// Go reads a time with the offset +24:00 from JSON and cannot write it, so the frame is raw JSON.
func TestATimeThatCannotBeSavedDoesNotBlockTheHost(t *testing.T) {
	t.Parallel()
	for name, finished := range map[string]bool{"the machine ends the operation": true, "the connection breaks": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCommandEnv(t)
			created, token := e.commandHost()
			p := e.hello(created.Id, token, "1.2.3")
			started := e.check(created.Id)
			op := next[*hostwire.HostOperation](p)
			frame := fmt.Sprintf(`{"type":%q,"id":%q,"steps":[{"key":"os","state":"failed","message":"no",`+
				`"started_at":"2026-01-01T00:00:00+24:00","ended_at":"2026-01-01T00:00:00-24:00"}]}`, hostwire.TypeHostSteps, op.ID)
			if err := p.ws.Write(t.Context(), websocket.MessageText, []byte(frame)); err != nil {
				t.Fatal(err)
			}
			if finished {
				p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op.ID})
			} else {
				e.until(created.Id, "at the step os", func(h gen.Host) bool {
					return h.LastOperation != nil && len(h.LastOperation.Steps) == 3
				})
				_ = p.ws.CloseNow()
			}
			done := e.waitOperation(created.Id, started.Id)
			if done.State != gen.HostOperationStateFailed || len(done.Steps) != 3 {
				t.Fatalf("operation = %+v", done)
			}
			want := "no"
			if !finished {
				want = connectionLost
			}
			if last := done.Steps[2]; last.Key != "os" || last.Message != want || last.StartedAt != nil {
				t.Errorf("step = %+v", last)
			}
			again := e.hello(created.Id, token, "1.2.3")
			e.check(created.Id)
			next[*hostwire.HostOperation](again)
		})
	}
}

func TestAStartThatLosesTheDatabaseDoesNotBlockTheHost(t *testing.T) {
	t.Parallel()
	proxy := newDBProxy(t, dbtest.NewMigrated(t))
	e := newCommandEnvOn(t, proxy.url)
	created, token := e.commandHost()
	p := e.hello(created.Id, token, "1.2.3")
	// The first statement after the one that creates the operation.
	proxy.setCutAt("name: GetHostOperation ")
	path := "/hosts/" + created.Id.String() + "/operations"
	if res := e.do(http.MethodPost, path, map[string]any{"kind": "check"}); res.Code != http.StatusAccepted {
		t.Logf("the first start answers %d", res.Code)
		if again := e.do(http.MethodPost, path, map[string]any{"kind": "check"}); again.Code != http.StatusAccepted {
			t.Fatalf("the host takes no operation: %d %s", again.Code, again.Body)
		}
	}
	next[*hostwire.HostOperation](p)
}

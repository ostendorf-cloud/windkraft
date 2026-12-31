// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// peer is one side of a connection that the test drives frame by frame.
type peer struct {
	t  *testing.T
	ws *websocket.Conn
}

func (e *commandEnv) dial(token string) *peer {
	e.t.Helper()
	ws, resp, err := websocket.Dial(e.t.Context(), "ws"+strings.TrimPrefix(e.url, "http")+"/v1/runner/connect",
		&websocket.DialOptions{HTTPClient: e.client, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		e.t.Fatalf("dial: %v", err)
	}
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	return &peer{t: e.t, ws: ws}
}

func (p *peer) send(frame any) {
	p.t.Helper()
	data, err := wire.Marshal(frame)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.ws.Write(p.t.Context(), websocket.MessageText, data); err != nil {
		p.t.Fatalf("write: %v", err)
	}
}

func (p *peer) read() ([]byte, error) {
	ctx, cancel := context.WithTimeout(p.t.Context(), 10*time.Second)
	defer cancel()
	_, data, err := p.ws.Read(ctx)
	return data, err
}

// next reads the next frame of the server to a host and expects it to be a T.
func next[T any](p *peer) T {
	p.t.Helper()
	data, err := p.read()
	if err != nil {
		p.t.Fatalf("read: %v", err)
	}
	frame, err := hostwire.ParseHostFrame(data)
	if err != nil {
		p.t.Fatal(err)
	}
	out, ok := frame.(T)
	if !ok {
		p.t.Fatalf("frame = %s, want %T", data, out)
	}
	return out
}

// closed reads until the server ends the connection and returns the close code.
func (p *peer) closed() websocket.StatusCode {
	p.t.Helper()
	for {
		if _, err := p.read(); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// commandHost adds a host with its command and returns the token of its service.
func (e *commandEnv) commandHost() (gen.Host, string) {
	e.t.Helper()
	created := decode[gen.Host](e.t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "pc"}), http.StatusCreated)
	cfg, err := e.enroll(e.newCommand(created.Id))
	if err != nil {
		e.t.Fatal(err)
	}
	return created, cfg.Token
}

// hello connects as the service of the host in a version and waits for the welcome.
func (e *commandEnv) hello(id uuid.UUID, token, version string) *peer {
	e.t.Helper()
	p := e.dial(token)
	p.send(hostwire.HostHello{Type: wire.TypeHello, Role: hostwire.RoleHost, Version: version})
	next[*hostwire.Welcome](p)
	e.until(id, "connected with "+version, func(h gen.Host) bool {
		return h.Connected && h.ServiceVersion != nil && *h.ServiceVersion == version
	})
	return p
}

func (e *commandEnv) check(id uuid.UUID) gen.HostOperation {
	e.t.Helper()
	return decode[gen.HostOperation](e.t, e.do(http.MethodPost, "/hosts/"+id.String()+"/operations", map[string]any{"kind": "check"}), http.StatusAccepted)
}

func TestAHostCallsOnlyWhatItsOperationNeeds(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, token := e.commandHost()
	p := e.hello(created.Id, token, "1.2.3")
	register := json.RawMessage(`{"register":{"name":"taken-over"}}`)

	// Without an operation no call gets an answer: the next frame is the operation itself.
	p.send(hostwire.HostCall{Type: hostwire.TypeHostCall, ID: uuid.New(), Call: 1, Method: hostwire.CallRegister, Params: register})
	p.send(hostwire.HostCall{Type: hostwire.TypeHostCall, ID: uuid.Nil, Call: 2, Method: hostwire.CallSetHasLogin})
	// The server has read both calls before an operation can listen.
	time.Sleep(200 * time.Millisecond)
	started := e.check(created.Id)
	op := next[*hostwire.HostOperation](p)
	if op.Kind != string(gen.HostOperationKindCheck) || op.Login != nil || op.Plugins != nil {
		t.Fatalf("operation = %+v", op)
	}

	call := func(n int, method string, params json.RawMessage) *hostwire.HostReply {
		p.send(hostwire.HostCall{Type: hostwire.TypeHostCall, ID: op.ID, Call: n, Method: method, Params: params})
		return next[*hostwire.HostReply](p)
	}
	for i, method := range []string{hostwire.CallRegister, hostwire.CallCutOff, hostwire.CallLoginSent, hostwire.CallConnection, "exec"} {
		if reply := call(10+i, method, register); reply.Call != 10+i || !strings.Contains(reply.Error, "may not call") {
			t.Errorf("%s during a check = %+v", method, reply)
		}
	}
	if reply := call(20, hostwire.CallSetHasLogin, json.RawMessage(`{"has":false}`)); reply.Error != "" {
		t.Errorf("set_has_login during a check = %+v", reply)
	}
	var runners int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM runners`).Scan(&runners); err != nil || runners != 0 {
		t.Errorf("runners = %d, %v", runners, err)
	}
	p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op.ID, Error: "done with the test"})
	e.waitOperation(created.Id, started.Id)
}

func TestNeitherSideUsesTheFramesOfTheOther(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, token := e.commandHost()
	for name, frame := range map[string]any{
		"a run that started": map[string]any{"type": wire.TypeStarted, "run_id": uuid.New()},
		"a finished run":     map[string]any{"type": wire.TypeFinished, "run_id": uuid.New()},
		"a second hello":     hostwire.HostHello{Type: wire.TypeHello, Role: hostwire.RoleHost, Version: "1.2.3"},
	} {
		p := e.hello(created.Id, token, "1.2.3")
		p.send(frame)
		if code := p.closed(); code != websocket.StatusProtocolError {
			t.Errorf("%s from a host: close code %d", name, code)
		}
	}

	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{"name": "build", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}), http.StatusCreated)
	for name, frame := range map[string]any{
		"a call":   hostwire.HostCall{Type: hostwire.TypeHostCall, ID: uuid.New(), Call: 1, Method: hostwire.CallRegister},
		"steps":    hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: uuid.New()},
		"finished": hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: uuid.New(), OK: true},
	} {
		p := e.dial(runner.Token)
		p.send(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "1.2.3"})
		if _, err := p.read(); err != nil {
			t.Fatalf("welcome: %v", err)
		}
		p.send(frame)
		if code := p.closed(); code != websocket.StatusProtocolError {
			t.Errorf("%s from a runner: close code %d", name, code)
		}
	}
}

func TestAnOlderServiceUpdatesBeforeTheOperation(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, token := e.commandHost()

	old := e.hello(created.Id, token, "1.0.0")
	started := e.check(created.Id)
	if update := next[*hostwire.HostServiceUpdate](old); update.Version != "1.2.3" {
		t.Fatalf("update = %+v", update)
	}
	// The service restarts: the old connection ends and the new one says the new version.
	_ = old.ws.Close(websocket.StatusNormalClosure, "updated")
	current := e.hello(created.Id, token, "1.2.3")
	op := next[*hostwire.HostOperation](current)
	current.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op.ID, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateSucceeded}}})
	current.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op.ID, OK: true})
	done := e.waitOperation(created.Id, started.Id)
	if done.State != gen.HostOperationStateSucceeded || len(done.Steps) != 3 || done.Steps[1].Key != "host-service" || done.Steps[1].State != gen.HostStepStateSucceeded {
		logSteps(t, done)
		t.Fatalf("check = %s", done.State)
	}

	_ = current.ws.Close(websocket.StatusNormalClosure, "restart")
	e.until(created.Id, "gone", func(h gen.Host) bool { return !h.Connected })
	old = e.hello(created.Id, token, "1.0.0")
	started = e.check(created.Id)
	next[*hostwire.HostServiceUpdate](old)
	old.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, Error: "the signature is not the one of the release workflow"})
	failed := e.waitOperation(created.Id, started.Id)
	if failed.State != gen.HostOperationStateFailed || len(failed.Steps) < 2 || failed.Steps[1].State != gen.HostStepStateFailed ||
		!strings.Contains(failed.Steps[1].Message, "the signature is not the one of the release workflow") {
		logSteps(t, failed)
		t.Fatalf("check = %s", failed.State)
	}
}

// A token can be withdrawn between the sign-in of a connection and its registration.
func TestAConnectionWithAWithdrawnTokenIsClosed(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, _ := e.commandHost()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		e.api.Hosts().ServeHost(r.Context(), created.Id, []byte("the token before"), ws)
	}))
	t.Cleanup(server.Close)
	ws, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"),
		&websocket.DialOptions{HTTPClient: server.Client()})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	p := &peer{t: t, ws: ws}
	p.send(hostwire.HostHello{Type: wire.TypeHello, Role: hostwire.RoleHost, Version: "1.2.3"})
	if code := p.closed(); code != hostwire.CloseDeleted {
		t.Errorf("close code %d, want %d", code, hostwire.CloseDeleted)
	}
	if e.host(created.Id).Connected {
		t.Error("the host counts as connected")
	}
}

const connectionLost = "The connection to the machine was lost. Start the operation again."

// The step list is what a person reads in the web app, so every break says there what happened.
func TestALostConnectionIsSaidInTheStepList(t *testing.T) {
	t.Parallel()
	for name, last := range map[string]gen.HostStepState{
		"while a step runs":   gen.HostStepStateRunning,
		"after the last step": gen.HostStepStateSucceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCommandEnv(t)
			created, token := e.commandHost()
			p := e.hello(created.Id, token, "1.2.3")
			started := e.check(created.Id)
			op := next[*hostwire.HostOperation](p)
			p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op.ID, Steps: []gen.HostStep{{Key: "os", State: last}}})
			e.until(created.Id, "at the step os", func(h gen.Host) bool {
				return h.LastOperation != nil && len(h.LastOperation.Steps) == 3
			})

			_ = p.ws.CloseNow()
			done := e.waitOperation(created.Id, started.Id)
			if step := done.Steps[len(done.Steps)-1]; done.State != gen.HostOperationStateFailed || step.State != gen.HostStepStateFailed || step.Message != connectionLost {
				logSteps(t, done)
				t.Errorf("check = %s", done.State)
			}
		})
	}
}

// The service that lost the connection during its update comes back as it was.
func TestAConnectionLostDuringAnUpdateEndsTheOperation(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created, token := e.commandHost()
	old := e.hello(created.Id, token, "1.0.0")
	started := e.check(created.Id)
	next[*hostwire.HostServiceUpdate](old)

	_ = old.ws.CloseNow()
	e.hello(created.Id, token, "1.0.0")
	done := e.waitOperation(created.Id, started.Id)
	if done.State != gen.HostOperationStateFailed || len(done.Steps) < 2 || done.Steps[1].State != gen.HostStepStateFailed ||
		!strings.Contains(done.Steps[1].Message, connectionLost) {
		logSteps(t, done)
		t.Errorf("check = %s", done.State)
	}
}

func TestManagedPluginFrames(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	ctx := t.Context()
	entries := []gen.HostSetupPlugin{{Marketplace: "acme/skills", Plugin: "one@skills"}}
	decode[gen.RunnerLogin](t, e.do(http.MethodPatch, "/runner-login", gen.RunnerLoginUpdate{GitName: new("Example"), GitEmail: new("example@example.org"), GhToken: new("synthetic-login"), Plugins: &entries}), http.StatusOK)
	stored, err := e.api.RunnerLogin().Load(ctx)
	if err != nil || stored.Version == 0 {
		t.Fatal("missing stored login", err)
	}
	host, token := e.commandHost()
	reg := e.api.Hosts().Registrar()
	registration, err := reg.Register(ctx, host.Id, ops.RegisterParams{Name: "test", Capacity: []ops.Capacity{{AgentType: gen.Claude, Slots: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude-a", "claude-b"} {
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(name, "anthropic", "subscription", 20)), http.StatusCreated)
		decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/"+name+"/runners/"+registration.RunnerID.String(), nil), http.StatusOK)
	}
	if err := reg.SetLoginPlugins(ctx, host.Id, []string{"old@skills"}); err != nil {
		t.Fatal(err)
	}
	p := e.hello(host.Id, token, "1.2.3")
	finish := func(id, operationID uuid.UUID) {
		t.Helper()
		p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: id, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateSucceeded}}})
		p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: id, OK: true})
		if e.waitOperation(host.Id, operationID).State != gen.HostOperationStateSucceeded {
			t.Fatal("operation failed")
		}
	}
	startedSetup := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+host.Id.String()+"/operations", map[string]any{"kind": "setup", "setup": setupBody()}), http.StatusAccepted)
	setupFrame := next[*hostwire.HostOperation](p)
	finish(setupFrame.ID, startedSetup.Id)
	for _, state := range []gen.HostLoginState{gen.HostLoginStateNone, gen.HostLoginStateOutdated, gen.HostLoginStateCurrent} {
		switch state {
		case gen.HostLoginStateNone:
		case gen.HostLoginStateOutdated:
			err = reg.LoginStarting(ctx, host.Id)
		case gen.HostLoginStateCurrent:
			err = reg.LoginSent(ctx, host.Id, stored.Version)
		}
		if err != nil || e.host(host.Id).LoginState != state {
			t.Fatal(state, err)
		}
		for _, kind := range []string{"check", "update"} {
			started := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+host.Id.String()+"/operations", map[string]any{"kind": kind}), http.StatusAccepted)
			op := next[*hostwire.HostOperation](p)
			plan := op.Plugins
			if op.Setup != nil || op.Kind != kind || plan == nil || len(plan.Accounts) != 1 || plan.Accounts[0].Login != "claude-b" {
				t.Fatal(state, kind, "unexpected assignment or setup")
			}
			if (op.Login != nil) != (kind == "update" && state == gen.HostLoginStateOutdated) {
				t.Fatal(state, kind, "unexpected login delivery")
			}
			if op.Login != nil && (op.Login.Login.GhToken.Value != "synthetic-login" || op.Login.Login.GitName.Value != "Example" || len(op.Login.Login.Plugins)+len(op.Login.Installed) != 0) {
				t.Fatal("wrong login fields")
			}
			if kind == "check" {
				if len(plan.Entries)+len(plan.Installed) != 0 || len(plan.Required) != 1 || plan.Required[0] != "one@skills" {
					t.Fatal("check needs only IDs")
				}
			} else if len(plan.Entries) != 1 || plan.Entries[0].Marketplace != "acme/skills" || len(plan.Installed) != 1 || plan.Installed[0] != "old@skills" {
				t.Fatal("missing update inventory")
			}
			finish(op.ID, started.Id)
		}
	}
}

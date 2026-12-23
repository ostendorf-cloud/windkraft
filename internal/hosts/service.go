// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// The connection of a service on a host.
const (
	serviceHeartbeat    = 15 * time.Second
	serviceSilence      = 45 * time.Second
	serviceHelloTimeout = 60 * time.Second
	serviceWriteTimeout = 10 * time.Second
	// serviceUpdateTimeout is how long a service may take to come back with the new version.
	serviceUpdateTimeout = 10 * time.Minute
)

// The messages of an operation on a host with a service.
const (
	msgNotConnected  = "The machine is not connected"
	msgConnectionEnd = "The connection to the machine ended. Run the operation again."
)

// serviceConn is the live connection of the service of one host.
type serviceConn struct {
	hostID  uuid.UUID
	version string
	ws      *websocket.Conn
	// ctx ends with the connection.
	ctx    context.Context
	cancel context.CancelFunc
	writeM sync.Mutex

	mu sync.Mutex
	// op takes the frames of the operation that runs on the connection, nil when none runs.
	op chan any
}

// send writes one frame. A frame can hold logins: nothing here logs it.
//
//nolint:contextcheck // A write ends with the connection, not with a caller.
func (c *serviceConn) send(frame any) error {
	data, err := wire.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode the frame: %w", err)
	}
	c.writeM.Lock()
	defer c.writeM.Unlock()
	ctx, cancel := context.WithTimeout(c.ctx, serviceWriteTimeout)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		c.cancel()
		return errors.New(msgConnectionEnd) //nolint:staticcheck // A sentence for the person, shown as the message of a step.
	}
	return nil
}

func (c *serviceConn) close(code websocket.StatusCode, reason string) {
	// The close frame goes out before the context ends, because a read that is cut by its context
	// closes the socket without a code.
	_ = c.ws.Close(code, reason)
	c.cancel()
}

// listen makes the frames of an operation arrive on the returned channel until stop is called.
func (c *serviceConn) listen() (frames <-chan any, stop func()) {
	ch := make(chan any, 16)
	c.mu.Lock()
	c.op = ch
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		if c.op == ch {
			c.op = nil
		}
		c.mu.Unlock()
	}
}

// deliver hands a frame to the running operation. Without one the frame is dropped.
func (c *serviceConn) deliver(frame any) {
	c.mu.Lock()
	ch := c.op
	c.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- frame:
	case <-c.ctx.Done():
	}
}

// services are the live connections by host.
type services struct {
	mu    sync.Mutex
	conns map[uuid.UUID]*serviceConn
	// changed is closed and replaced when a connection comes or goes.
	changed chan struct{}
}

func (s *services) get(id uuid.UUID) (*serviceConn, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.conns[id], s.changed
}

func (s *services) set(id uuid.UUID, c *serviceConn) (old *serviceConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns == nil {
		s.conns = map[uuid.UUID]*serviceConn{}
	}
	old = s.conns[id]
	s.conns[id] = c
	s.notify()
	return old
}

// remove forgets the connection and reports whether it was the current one of the host.
func (s *services) remove(c *serviceConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[c.hostID] != c {
		return false
	}
	delete(s.conns, c.hostID)
	s.notify()
	return true
}

func (s *services) notify() {
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
}

// Connected reports whether the service of the host is connected.
func (h *Handlers) Connected(hostID uuid.UUID) bool {
	c, _ := h.services.get(hostID)
	return c != nil
}

// dropService ends the connection of a host whose token no longer counts: the service stops.
func (h *Handlers) dropService(hostID uuid.UUID, reason string) {
	if c, _ := h.services.get(hostID); c != nil {
		h.services.remove(c)
		c.close(websocket.StatusCode(hostwire.CloseDeleted), reason)
	}
}

// ServeHost serves the connection of the service of a host until it ends. The hub calls it for a
// connection whose token is the one of a host.
func (h *Handlers) ServeHost(ctx context.Context, hostID uuid.UUID, tokenHash []byte, ws *websocket.Conn) {
	ws.SetReadLimit(wire.MaxTextFrame)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &serviceConn{hostID: hostID, ws: ws, ctx: ctx, cancel: cancel}
	defer func() { _ = ws.CloseNow() }()

	hctx, hcancel := context.WithTimeout(ctx, serviceHelloTimeout)
	typ, data, err := ws.Read(hctx)
	hcancel()
	if err != nil {
		return
	}
	frame, err := hostwire.ParseHostFrame(data)
	hello, ok := frame.(*hostwire.HostHello)
	if typ != websocket.MessageText || err != nil || !ok || hello.Role != hostwire.RoleHost || len(hello.Version) > 60 {
		_ = ws.Close(websocket.StatusProtocolError, "the first frame must be the hello of a host")
		return
	}
	c.version = strings.TrimPrefix(hello.Version, "v")

	q := sqlcgen.New(h.pool)
	before, err := q.GetHostService(ctx, hostID)
	if err != nil {
		h.logger.Error("read a host", slog.String("host_id", hostID.String()), slog.Any("error", err))
		return
	}
	if err := q.TouchHostService(ctx, sqlcgen.TouchHostServiceParams{ID: hostID, ServiceVersion: &c.version, SeenAt: h.now().UTC()}); err != nil {
		h.logger.Error("store the hello of a host", slog.String("host_id", hostID.String()), slog.Any("error", err))
		return
	}
	welcome := hostwire.Welcome{Type: wire.TypeWelcome, HeartbeatSeconds: int(serviceHeartbeat / time.Second), Runs: []wire.RunOffset{}}
	if err := c.send(welcome); err != nil {
		return
	}
	if old := h.services.set(hostID, c); old != nil {
		old.close(websocket.StatusCode(wire.CloseReplaced), "replaced by a newer connection")
	}
	// The token may have been withdrawn since the sign-in. From here on a withdrawal finds this
	// connection, so one look now closes the gap.
	if now, err := q.GetHostService(ctx, hostID); db.IsNoRows(err) || err == nil && !bytes.Equal(now.ServiceTokenHash, tokenHash) {
		h.services.remove(c)
		c.close(websocket.StatusCode(hostwire.CloseDeleted), "the token no longer counts")
		return
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	defer func() {
		cancel()
		if !h.services.remove(c) {
			return
		}
		wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer wcancel()
		if err := q.SeenHostService(wctx, sqlcgen.SeenHostServiceParams{ID: hostID, SeenAt: h.now().UTC()}); err != nil {
			h.logger.Warn("update of the last seen time of a host failed", slog.String("host_id", hostID.String()), slog.Any("error", err))
		}
		h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	}()

	// An SSH host whose service connects for the first time moves by itself.
	if before.Connection == string(gen.HostConnectionSsh) && before.LastSeenAt == nil {
		if _, err := h.start(context.WithoutCancel(ctx), hostID, gen.HostOperationKindMove, nil); err != nil {
			h.logger.Warn("move a host to the command", slog.String("host_id", hostID.String()), slog.Any("error", err))
		}
	}

	for {
		silence := time.AfterFunc(serviceSilence, func() { _ = ws.CloseNow() })
		typ, data, err := ws.Read(ctx)
		silence.Stop()
		if err != nil {
			return
		}
		frame, err := hostwire.ParseHostFrame(data)
		if typ != websocket.MessageText || err != nil {
			_ = ws.Close(websocket.StatusProtocolError, "the frame is not valid")
			return
		}
		switch f := frame.(type) {
		case *hostwire.Heartbeat:
		case *hostwire.HostSteps, *hostwire.HostFinished, *hostwire.HostCall:
			c.deliver(f)
		default:
			_ = ws.Close(websocket.StatusProtocolError, "a frame a host does not send")
			return
		}
	}
}

// callsOf are the calls each operation may make.
var callsOf = map[gen.HostOperationKind][]string{
	gen.HostOperationKindCheck: {hostwire.CallSetHasLogin},
	gen.HostOperationKindSetup: {
		hostwire.CallHasRunner, hostwire.CallRegister, hostwire.CallSetHasLogin,
		hostwire.CallLoginStarting, hostwire.CallLoginSent, hostwire.CallSetLoginPlugins,
	},
	gen.HostOperationKindUpdate: {
		hostwire.CallHasRunner, hostwire.CallEnabled, hostwire.CallSetEnabled, hostwire.CallLiveRuns, hostwire.CallRunnerOwnsToken,
		hostwire.CallSetHasLogin, hostwire.CallLoginStarting, hostwire.CallLoginSent, hostwire.CallSetLoginPlugins,
	},
	gen.HostOperationKindLogins: {
		hostwire.CallHasRunner, hostwire.CallSetHasLogin, hostwire.CallLoginStarting, hostwire.CallLoginSent, hostwire.CallSetLoginPlugins,
	},
	gen.HostOperationKindRemove: {
		hostwire.CallHasRunner, hostwire.CallEnabled, hostwire.CallSetEnabled, hostwire.CallLiveRuns, hostwire.CallRunnerOwnsToken,
		hostwire.CallTaskNumbers, hostwire.CallCutOff, hostwire.CallLoginRemoved,
	},
	gen.HostOperationKindMove: {hostwire.CallHasRunner, hostwire.CallRunnerOwnsToken},
}

// call answers one call of the service. The host is the one of the connection.
func (h *Handlers) call(ctx context.Context, hostID uuid.UUID, kind gen.HostOperationKind, f *hostwire.HostCall) (json.RawMessage, error) {
	if !slices.Contains(callsOf[kind], f.Method) {
		return nil, fmt.Errorf("the operation %s may not call %q", kind, f.Method)
	}
	var p struct {
		Register *RegisterParams `json:"register"`
		Enabled  bool            `json:"enabled"`
		Hash     []byte          `json:"hash"`
		IDs      []uuid.UUID     `json:"ids"`
		Version  int64           `json:"version"`
		Plugins  []string        `json:"plugins"`
		Has      bool            `json:"has"`
	}
	if len(f.Params) > 0 {
		if err := json.Unmarshal(f.Params, &p); err != nil {
			return nil, errors.New("the parameters of the call cannot be read")
		}
	}
	reg := h.Registrar()
	var out any
	var err error
	switch f.Method {
	case hostwire.CallHasRunner:
		out, err = reg.HasRunner(ctx, hostID)
	case hostwire.CallRegister:
		if p.Register == nil {
			return nil, errors.New("the registration has no parameters")
		}
		out, err = reg.Register(ctx, hostID, *p.Register)
	case hostwire.CallEnabled:
		out, err = reg.Enabled(ctx, hostID)
	case hostwire.CallSetEnabled:
		out, err = reg.SetEnabled(ctx, hostID, p.Enabled)
	case hostwire.CallLiveRuns:
		out, err = reg.LiveRuns(ctx, hostID)
	case hostwire.CallCutOff:
		err = reg.CutOff(ctx, hostID)
	case hostwire.CallRunnerOwnsToken:
		out, err = reg.RunnerOwnsToken(ctx, hostID, p.Hash)
	case hostwire.CallTaskNumbers:
		out, err = reg.TaskNumbers(ctx, p.IDs)
	case hostwire.CallLoginStarting:
		err = reg.LoginStarting(ctx, hostID)
	case hostwire.CallLoginSent:
		err = reg.LoginSent(ctx, hostID, p.Version)
	case hostwire.CallSetLoginPlugins:
		err = reg.SetLoginPlugins(ctx, hostID, p.Plugins)
	case hostwire.CallSetHasLogin:
		err = reg.SetHasLogin(ctx, hostID, p.Has)
	case hostwire.CallLoginRemoved:
		err = reg.LoginRemoved(ctx, hostID)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// serviceSteps are the steps the server makes before the ones of the machine: the connection, and
// the service at the version of the server. The second one can replace the connection, so the
// operation reads it from conn afterwards.
func (h *Handlers) serviceSteps(hostID uuid.UUID, conn **serviceConn) []Step {
	want := strings.TrimPrefix(h.version, "v")
	return []Step{
		{Key: "connect", Check: func(context.Context, *Session) (bool, string, error) {
			c, _ := h.services.get(hostID)
			if c == nil {
				return false, msgNotConnected + ".", nil
			}
			*conn = c
			return true, "The machine is connected.", nil
		}},
		{
			Key: "host-service",
			Check: func(context.Context, *Session) (bool, string, error) {
				v := (*conn).version
				if v == want {
					return true, "The service on the machine has the version " + v + " (already done).", nil
				}
				return false, fmt.Sprintf("The service on the machine has the version %s and the server %s.", v, want), nil
			},
			Apply: func(ctx context.Context, _ *Session) error {
				c, err := h.updateService(ctx, *conn, want)
				if err != nil {
					return err
				}
				*conn = c
				return nil
			},
		},
	}
}

// updateService tells the service to bring itself to a version and waits for its new connection.
func (h *Handlers) updateService(ctx context.Context, c *serviceConn, want string) (*serviceConn, error) {
	ctx, cancel := context.WithTimeout(ctx, serviceUpdateTimeout)
	defer cancel()
	frames, stop := c.listen()
	defer stop()
	if err := c.send(hostwire.HostServiceUpdate{Type: hostwire.TypeHostServiceUpdate, Version: want}); err != nil {
		return nil, err
	}
	for {
		next, changed := h.services.get(c.hostID)
		if next != nil && next != c && next.version == want {
			return next, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("the service did not come back with the version " + want + ". Run the command of the host on the machine again")
		case <-changed:
		case f := <-frames:
			// The service says why it cannot update.
			if done, ok := f.(*hostwire.HostFinished); ok && !done.OK {
				return nil, errors.New(done.Error)
			}
		}
	}
}

// serviceOperation is one operation on a host with a service.
type serviceOperation struct {
	hostID uuid.UUID
	kind   gen.HostOperationKind
	frame  hostwire.HostOperation
}

// runOnService runs the steps of the server and then the ones of the machine. save keeps the list.
func (h *Handlers) runOnService(ctx context.Context, op serviceOperation, save func([]gen.HostStep)) bool {
	var conn *serviceConn
	var list []gen.HostStep
	if !Run(ctx, h.serviceSteps(op.hostID, &conn), &Session{}, h.now, func(l []gen.HostStep) {
		list = slices.Clone(l)
		save(list)
	}) {
		return false
	}
	frames, stop := conn.listen()
	defer stop()
	local := list
	var remote []gen.HostStep
	// fail ends the list when the machine cannot say how the operation ended.
	fail := func(message string) bool {
		if len(remote) == 0 {
			remote = []gen.HostStep{{Key: string(op.kind), State: gen.HostStepStatePending}}
		}
		all := append(slices.Clone(local), remote...)
		data, err := json.Marshal(all)
		if err != nil {
			return false
		}
		steps, err := interruptedSteps(data, string(op.kind))
		if err != nil {
			return false
		}
		for i := range steps {
			if steps[i].State == gen.HostStepStateFailed {
				steps[i].Message = message
				if op.kind == gen.HostOperationKindUpdate && runnerMayBeDisabled(all) {
					steps[i].Message += " " + RunnerStaysDisabled
				}
				break
			}
		}
		save(steps)
		return false
	}
	op.frame.Type, op.frame.ID = hostwire.TypeHostOperation, uuid.New()
	if err := conn.send(op.frame); err != nil {
		return fail(err.Error())
	}
	for {
		select {
		case <-ctx.Done():
			// The machine must not go on with an operation the server gave up.
			conn.close(websocket.StatusGoingAway, "the operation ended")
			return fail("The operation did not end in time or the server stopped. Run the operation again.")
		case <-conn.ctx.Done():
			return fail(msgConnectionEnd)
		case f := <-frames:
			switch f := f.(type) {
			case *hostwire.HostSteps:
				if f.ID != op.frame.ID || !validSteps(f.Steps) {
					continue
				}
				remote = f.Steps
				save(append(slices.Clone(local), remote...))
			case *hostwire.HostCall:
				if f.ID != op.frame.ID {
					continue
				}
				reply := hostwire.HostReply{Type: hostwire.TypeHostReply, ID: f.ID, Call: f.Call}
				result, err := h.call(ctx, op.hostID, op.kind, f)
				if err != nil {
					h.logger.Warn("call of a host", slog.String("host_id", op.hostID.String()), slog.String("method", f.Method), slog.Any("error", err))
					reply.Error = err.Error()
				}
				reply.Result = result
				if err := conn.send(reply); err != nil {
					return fail(err.Error())
				}
			case *hostwire.HostFinished:
				if f.ID != op.frame.ID {
					continue
				}
				if !f.OK && len(remote) == 0 {
					return fail(f.Error)
				}
				return f.OK && len(remote) > 0
			}
		}
	}
}

// maxSteps bounds the list a service reports.
const maxSteps = 100

func validSteps(steps []gen.HostStep) bool {
	if len(steps) > maxSteps {
		return false
	}
	for _, s := range steps {
		if !s.State.Valid() || s.Key == "" || len(s.Key) > 60 || len(s.Message) > 16<<10 {
			return false
		}
	}
	return true
}

// finishMove ends a move after the steps of the machine. When the machine is not the one of the
// runner, its token is withdrawn. Else the SSH data of the host is deleted.
func (h *Handlers) finishMove(ctx context.Context, hostID uuid.UUID, ok bool, list []gen.HostStep, save func([]gen.HostStep)) bool {
	if !ok {
		for _, s := range list {
			if s.Key == "guard" && s.State == gen.HostStepStateFailed {
				if err := sqlcgen.New(h.pool).WithdrawHostServiceToken(context.WithoutCancel(ctx), hostID); err != nil {
					h.logger.Error("withdraw the token of a host", slog.String("host_id", hostID.String()), slog.Any("error", err))
				}
				h.dropService(hostID, "this machine does not hold the runner of the host")
			}
		}
		return false
	}
	start := h.now().UTC()
	step := gen.HostStep{Key: "ssh-data", State: gen.HostStepStateSucceeded, StartedAt: &start}
	err := db.InTx(context.WithoutCancel(ctx), h.pool, func(q *sqlcgen.Queries) error {
		n, err := q.MoveHostToCommand(ctx, hostID)
		if err != nil {
			return fmt.Errorf("delete the SSH data: %w", err)
		}
		if n == 0 {
			return errors.New("the host is no SSH host any more")
		}
		if err := q.ClearConnectMessages(ctx, hostID); err != nil {
			return fmt.Errorf("clear the messages of the earlier operations: %w", err)
		}
		return nil
	})
	end := h.now().UTC()
	step.EndedAt = &end
	step.Message = "The SSH address, user, key and host key of this host are deleted. windkraft reaches it through its service now."
	if err != nil {
		h.logger.Error("move a host", slog.String("host_id", hostID.String()), slog.Any("error", err))
		step.State, step.Message = gen.HostStepStateFailed, "The SSH data could not be deleted. Run the move again."
	}
	save(append(slices.Clone(list), step))
	return err == nil
}

// onService reports whether an operation goes to the service of a host.
func onService(connection string, kind gen.HostOperationKind) bool {
	return connection == string(gen.HostConnectionCommand) || kind == gen.HostOperationKindMove
}

// checkOnService refuses an operation the service of a host cannot take.
func (h *Handlers) checkOnService(connection string, hostID uuid.UUID, kind gen.HostOperationKind) error {
	if kind == gen.HostOperationKindMove && connection != string(gen.HostConnectionSsh) {
		return problem.Conflict("This host has no SSH data any more")
	}
	if !h.Connected(hostID) {
		return problem.Conflict(msgNotConnected)
	}
	return nil
}

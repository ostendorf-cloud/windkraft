// SPDX-License-Identifier: Elastic-2.0

// Package hosts keeps the Linux hosts, takes the connection of the service on each machine and runs
// its operations as steps with a result each.
package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/link"
)

// operationTimeout is how long a check may run. A setup has setupTimeout.
const operationTimeout = 15 * time.Minute

// Handlers implements the host operations of the contract and runs the operations.
type Handlers struct {
	pool   *pgxpool.Pool
	bus    events.Bus
	logger *slog.Logger
	// masterKey is nil while the feature is off.
	masterKey []byte
	now       func() time.Time
	// ctx ends the operations at shutdown.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// setup builds the steps of a setup. It is nil while the setup is off.
	setup SetupSteps
	// hub ends the connection of a runner that was cut off. It may be nil.
	hub Hub
	// deleter deletes the runner of a host that is removed.
	deleter Deleter
	// logins is the stored login. It may be nil.
	logins LoginStore
	// services are the connections of the services on the hosts.
	services services
	// version and publicURL are what a command installs and where it connects to.
	version, publicURL string
}

// NewHandlers returns the handlers. A nil masterKey turns the feature off: every operation answers 409.
func NewHandlers(pool *pgxpool.Pool, bus events.Bus, logger *slog.Logger, masterKey []byte) *Handlers {
	if bus == nil {
		bus = events.Discard{}
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Handlers{pool: pool, bus: bus, logger: logger, masterKey: masterKey, now: time.Now, ctx: ctx, cancel: cancel}
}

// SetMasterKey turns the feature on. Call it before the handlers serve.
func (h *Handlers) SetMasterKey(key []byte) { h.masterKey = key }

// Close stops the running operations and waits for them.
func (h *Handlers) Close() {
	h.cancel()
	h.wg.Wait()
}

// Recover marks the operations a restart interrupted as failed. The step that
// ran fails with a message and the steps after it are skipped. Call it once at start.
func (h *Handlers) Recover(ctx context.Context) error {
	q := sqlcgen.New(h.pool)
	rows, err := q.ListRunningHostOperations(ctx)
	if err != nil {
		return fmt.Errorf("list running host operations: %w", err)
	}
	for _, r := range rows {
		steps := []gen.HostStep{}
		if err := json.Unmarshal(r.Steps, &steps); err != nil {
			return fmt.Errorf("read steps: %w", err)
		}
		steps = interruptedSteps(steps, h.pausedNote(ctx, r.HostID, gen.HostOperationKind(r.Kind), steps))
		data, err := json.Marshal(steps)
		if err != nil {
			return fmt.Errorf("encode steps: %w", err)
		}
		end := h.now().UTC()
		if err := q.UpdateHostOperation(ctx, sqlcgen.UpdateHostOperationParams{ID: r.ID, State: "failed", Steps: data, EndedAt: &end}); err != nil {
			return fmt.Errorf("fail host operation: %w", err)
		}
		h.bus.Publish(events.Event{Kind: events.KindHost, ID: r.HostID})
	}
	return nil
}

// interruptedSteps fails the running step, or the first waiting one when none
// runs, and skips the steps after it. note ends the message of the failed step.
func interruptedSteps(steps []gen.HostStep, note string) []gen.HostStep {
	steps = slices.Clone(steps)
	failed := false
	for i := range steps {
		switch steps[i].State {
		case gen.HostStepStateRunning:
			steps[i].State, steps[i].Message, failed = gen.HostStepStateFailed, "The server stopped during this step. Run the operation again."+note, true
		case gen.HostStepStatePending:
			if failed {
				steps[i].State = gen.HostStepStateSkipped
				continue
			}
			steps[i].State, steps[i].Message, failed = gen.HostStepStateFailed, "The server stopped before this step. Run the operation again."+note, true
		case gen.HostStepStateSucceeded, gen.HostStepStateFailed, gen.HostStepStateSkipped:
		}
	}
	return steps
}

// pausedNote returns the note that the runner stays paused, with a space before it, when an
// interrupted operation may have left it so. Only the machine knows whether the operation or a
// person paused the runner, so the server leaves the pause to a person.
func (h *Handlers) pausedNote(ctx context.Context, hostID uuid.UUID, kind gen.HostOperationKind, steps []gen.HostStep) string {
	const note = " " + RunnerStaysDisabled
	if kind == gen.HostOperationKindUpdate && runnerMayBeDisabled(steps) {
		return note
	}
	if kind != gen.HostOperationKindSetup || !addingProgram(steps) {
		return ""
	}
	// The step pauses and resumes the runner itself, so its state alone does not say which it was.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	has, err := h.Registrar().HasRunner(ctx, hostID)
	if err == nil && !has {
		return ""
	}
	enabled := false
	if err == nil {
		enabled, err = h.Registrar().Enabled(ctx, hostID)
	}
	if err != nil {
		// The note is the safe answer: a person looks at the runner.
		h.logger.Warn("read whether the runner of a host is paused", slog.String("host_id", hostID.String()), slog.Any("error", err))
		return note
	}
	if enabled {
		return ""
	}
	return note
}

// addingProgram reports whether a setup that adds one program had begun to change the host. Its
// list has the step agents, but not the registration of a full setup.
func addingProgram(steps []gen.HostStep) bool {
	begun := false
	for _, st := range steps {
		switch st.Key {
		case "register":
			return false
		case "agents":
			begun = st.State != gen.HostStepStatePending && st.State != gen.HostStepStateSkipped
		}
	}
	return begun
}

// runnerMayBeDisabled reports whether an update was interrupted after its drain began and before
// it enabled the runner again: the runner may be disabled, and nobody else knows.
func runnerMayBeDisabled(steps []gen.HostStep) bool {
	drained := false
	for _, st := range steps {
		switch st.Key {
		case "drain":
			drained = st.State == gen.HostStepStateRunning || st.State == gen.HostStepStateSucceeded
		case "enable":
			if st.State == gen.HostStepStateSucceeded {
				return false
			}
		}
	}
	return drained
}

func (h *Handlers) enabled() error {
	if h.masterKey == nil {
		return problem.Conflict("Hosts are off: set WINDKRAFT_HOSTS_SECRET or WINDKRAFT_HOSTS_SECRET_FILE to 32 random bytes in base64")
	}
	return nil
}

func (h *Handlers) toHost(r sqlcgen.GetHostRow, last *gen.HostOperation) gen.Host {
	out := gen.Host{
		Id: r.ID, Name: r.Name, Connected: h.Connected(r.ID), ServiceVersion: r.ServiceVersion,
		RunnerId: r.RunnerID, LastOperation: last, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		SetupSucceeded: &r.SetupSucceeded, HasLogin: r.HasLogin, LoginState: gen.HostLoginState(r.LoginState), LastSeenAt: r.LastSeenAt,
	}
	if r.RunnerPlatform != nil {
		out.Platform = new(gen.RunnerPlatform(*r.RunnerPlatform))
	}
	return out
}

func toOperation(r sqlcgen.HostOperation) (gen.HostOperation, error) {
	steps := []gen.HostStep{}
	if err := json.Unmarshal(r.Steps, &steps); err != nil {
		return gen.HostOperation{}, fmt.Errorf("read steps: %w", err)
	}
	op := gen.HostOperation{
		Id: r.ID, HostId: r.HostID, Kind: gen.HostOperationKind(r.Kind), State: gen.HostOperationState(r.State),
		Steps: steps, StartedBy: r.StartedBy, StartedAt: r.StartedAt, EndedAt: r.EndedAt,
	}
	// The commands to sign in are the message of the last step of a setup that succeeded.
	if r.Kind == "setup" && r.State == "succeeded" {
		for _, st := range steps {
			if st.Key == "sign-in" {
				signIn := ops.SignInFromMessage(st.Message)
				op.SignIn = &signIn
			}
		}
	}
	return op, nil
}

// read loads a host with its last operation.
func (h *Handlers) read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Host, error) {
	row, err := q.GetHost(ctx, id)
	if db.IsNoRows(err) {
		return gen.Host{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Host{}, fmt.Errorf("get host: %w", err)
	}
	var last *gen.HostOperation
	op, err := q.LastHostOperation(ctx, id)
	switch {
	case err == nil:
		o, err := toOperation(op)
		if err != nil {
			return gen.Host{}, err
		}
		last = &o
	case !db.IsNoRows(err):
		return gen.Host{}, fmt.Errorf("last host operation: %w", err)
	}
	return h.toHost(row, last), nil
}

func asPg(err error) (*pgconn.PgError, bool) {
	var pg *pgconn.PgError
	return pg, errors.As(err, &pg)
}

func uniqueName(err error) bool {
	pg, ok := asPg(err)
	return ok && pg.Code == "23505" && strings.Contains(pg.ConstraintName, "name")
}

// ListHosts returns a page of hosts ordered by name.
func (h *Handlers) ListHosts(ctx context.Context, req gen.ListHostsRequestObject) (gen.ListHostsResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	q := sqlcgen.New(h.pool)
	rows, err := q.ListHosts(ctx, sqlcgen.ListHostsParams{AfterName: name, AfterID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListHostsRow) page.Cursor { return page.Cursor{Name: r.Name, ID: r.ID} })
	items := make([]gen.Host, 0, len(rows))
	for _, r := range rows {
		host, err := h.read(ctx, q, r.ID)
		if err != nil {
			return nil, err
		}
		items = append(items, host)
	}
	return gen.ListHosts200JSONResponse{Items: items, NextCursor: next}, nil
}

// hostName is the name of a request without the space around it.
func hostName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return "", problem.Invalid(problem.Field("name", gen.InvalidFormat))
	}
	return name, nil
}

// CreateHost adds a host. The command of the host then adds the machine.
func (h *Handlers) CreateHost(ctx context.Context, req gen.CreateHostRequestObject) (gen.CreateHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	name, err := hostName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("make host id: %w", err)
	}
	var out gen.Host
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.CreateHost(ctx, sqlcgen.CreateHostParams{ID: id, Name: name}); err != nil {
			if uniqueName(err) {
				return problem.Invalid(problem.Field("name", gen.NotUnique))
			}
			return fmt.Errorf("create host: %w", err)
		}
		out, err = h.read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: id})
	return gen.CreateHost201JSONResponse(out), nil
}

// GetHost returns one host.
func (h *Handlers) GetHost(ctx context.Context, req gen.GetHostRequestObject) (gen.GetHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	out, err := h.read(ctx, sqlcgen.New(h.pool), req.HostId)
	if err != nil {
		return nil, err
	}
	return gen.GetHost200JSONResponse(out), nil
}

// ReplaceHost renames a host.
func (h *Handlers) ReplaceHost(ctx context.Context, req gen.ReplaceHostRequestObject) (gen.ReplaceHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	name, err := hostName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	var out gen.Host
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.RenameHost(ctx, sqlcgen.RenameHostParams{ID: req.HostId, Name: name}); err != nil {
			if uniqueName(err) {
				return problem.Invalid(problem.Field("name", gen.NotUnique))
			}
			return fmt.Errorf("rename host: %w", err)
		}
		// An unknown host was not renamed and is not found here.
		out, err = h.read(ctx, q, req.HostId)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: out.Id})
	return gen.ReplaceHost200JSONResponse(out), nil
}

// DeleteHost removes the record of a host.
func (h *Handlers) DeleteHost(ctx context.Context, req gen.DeleteHostRequestObject) (gen.DeleteHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.pool)
	if err := refuseRented(ctx, q, req.HostId); err != nil {
		return nil, err
	}
	n, err := q.DeleteHost(ctx, req.HostId)
	if err != nil {
		return nil, fmt.Errorf("delete host: %w", err)
	}
	if n == 0 {
		return nil, problem.ErrNotFound
	}
	h.dropService(req.HostId, "the host was deleted")
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: req.HostId})
	return gen.DeleteHost204Response{}, nil
}

// GetHostOperation returns one operation.
func (h *Handlers) GetHostOperation(ctx context.Context, req gen.GetHostOperationRequestObject) (gen.GetHostOperationResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	row, err := sqlcgen.New(h.pool).GetHostOperation(ctx, sqlcgen.GetHostOperationParams{ID: req.OperationId, HostID: req.HostId})
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get host operation: %w", err)
	}
	out, err := toOperation(row)
	if err != nil {
		return nil, err
	}
	return gen.GetHostOperation200JSONResponse(out), nil
}

// msgNotSetUpHere refuses an update or a remove on a host this server did not set up.
const msgNotSetUpHere = "This host was not set up from Windkraft, so Windkraft does not update or remove anything on it."

// StartHostOperation starts a check, a setup, an update, a login or a remove in the background.
func (h *Handlers) StartHostOperation(ctx context.Context, req gen.StartHostOperationRequestObject) (gen.StartHostOperationResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	kind := req.Body.Kind
	switch {
	case !kind.Valid():
		return nil, problem.Invalid(problem.Field("kind", gen.InvalidFormat))
	case kind == "setup" && req.Body.Setup == nil:
		return nil, problem.Invalid(problem.Field("setup", gen.Required))
	case kind != "setup" && req.Body.Setup != nil:
		return nil, problem.Invalid(problem.Field("setup", gen.InvalidFormat))
	case kind != "check" && h.setup == nil:
		return nil, problem.Conflict("The setup of hosts is off in this build")
	}
	if kind == "setup" {
		if fields := ValidateSetup(req.Body.Setup); len(fields) > 0 {
			return nil, problem.Invalid(fields...)
		}
	}
	if kind == gen.HostOperationKindRemove {
		if err := refuseRented(ctx, sqlcgen.New(h.pool), req.HostId); err != nil {
			return nil, err
		}
	}
	out, err := h.start(ctx, req.HostId, kind, req.Body.Setup, false)
	if err != nil {
		return nil, err
	}
	return gen.StartHostOperation202JSONResponse(out), nil
}

// start starts a checked operation on a host. requireSaved makes a remove the strict one of a rental.
func (h *Handlers) start(ctx context.Context, hostID uuid.UUID, kind gen.HostOperationKind, form *gen.HostSetup, requireSaved bool) (gen.HostOperation, error) {
	var none gen.HostOperation
	q := sqlcgen.New(h.pool)
	row, err := q.GetHost(ctx, hostID)
	if db.IsNoRows(err) {
		return none, problem.ErrNotFound
	}
	if err != nil {
		return none, fmt.Errorf("get host: %w", err)
	}
	if !h.Connected(hostID) {
		return none, problem.Conflict(msgNotConnected)
	}
	var startedBy *uuid.UUID
	if u, ok := auth.UserFrom(ctx); ok && u.ID != uuid.Nil {
		id := u.ID
		startedBy = &id
	}
	adding := kind == gen.HostOperationKindSetup && form.AddAgent != nil
	if adding && row.RunnerID == nil {
		return none, problem.Conflict(msgNotSetUpHere)
	}
	if kind != gen.HostOperationKindCheck && kind != gen.HostOperationKindRemove {
		if err := refuseEnding(ctx, q, hostID); err != nil {
			return none, err
		}
	}
	if adding || kind == "update" || kind == "remove" {
		if err := h.checkSetUpHere(ctx, q, hostID, kind == "remove", requireSaved); err != nil {
			return none, err
		}
	}
	// The form with the logins lives in memory, in the frame, and nowhere else.
	var body *gen.HostSetup
	var login *HostLogin
	switch kind {
	case gen.HostOperationKindSetup:
		copied := *form
		if !adding && copied.RunnerName == nil {
			copied.RunnerName = &row.Name
		}
		body = &copied
	case gen.HostOperationKindLogins:
		if row.LoginState == string(gen.HostLoginStateNone) {
			return none, problem.Conflict("Windkraft has written no login to this host: set it up first")
		}
	case gen.HostOperationKindCheck, gen.HostOperationKindUpdate, gen.HostOperationKindRemove:
	}
	frame := hostwire.HostOperation{Kind: string(kind), Setup: body, RequireSaved: requireSaved}
	managed := kind == gen.HostOperationKindUpdate || (kind == gen.HostOperationKindCheck && row.RunnerID != nil)
	if (kind == gen.HostOperationKindSetup && !adding) || kind == gen.HostOperationKindLogins || managed {
		of, err := h.loginOf(ctx, row)
		if err != nil {
			return none, err
		}
		if managed {
			frame.Plugins, err = pluginPlan(ctx, q, row, of, kind)
			if err != nil {
				return none, err
			}
		}
		if !managed || (kind == gen.HostOperationKindUpdate && row.LoginState == string(gen.HostLoginStateOutdated)) {
			if managed {
				of.Login.Plugins = nil
				of.Installed = nil
			}
			login = &of
		}
	}
	timeout := setupTimeout
	if kind == gen.HostOperationKindCheck || kind == gen.HostOperationKindLogins {
		timeout = operationTimeout
	}
	if login != nil {
		frame.Login = &hostwire.HostLogin{Login: login.Login, Version: login.Version, Installed: login.Installed}
	}
	var conn *serviceConn
	initial, err := json.Marshal(Pending(h.serviceSteps(hostID, &conn)))
	if err != nil {
		return none, fmt.Errorf("encode steps: %w", err)
	}
	// The answer has all of the row, and a client that leaves does not cut it off: a row without its
	// goroutine would keep the host busy until the next start.
	wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer wcancel()
	op, err := q.CreateHostOperation(wctx, sqlcgen.CreateHostOperationParams{HostID: hostID, Kind: string(kind), Steps: initial, StartedBy: startedBy})
	if err != nil {
		if pg, ok := asPg(err); ok && pg.Code == "23505" {
			return none, problem.Conflict("An operation is already running on this host")
		}
		return none, fmt.Errorf("create host operation: %w", err)
	}
	out, err := toOperation(op)
	if err != nil {
		return none, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	run := func(ctx context.Context, save func([]gen.HostStep)) bool {
		return h.runOnService(ctx, serviceOperation{hostID: hostID, kind: kind, frame: frame}, save)
	}
	h.wg.Add(1)
	go h.execute(op.ID, hostID, run, timeout) //nolint:contextcheck // The operation outlives the request and ends with h.ctx.
	return out, nil
}

// checkSetUpHere refuses an update or a remove on a host that this server did not set up. A
// runner_id alone is not enough: a host that Ansible or a person set up has the same paths. A
// remove is also refused while a run is active on the runner. A rented host needs no set-up that
// succeeded: the rental says whose it is, and the guard on the machine checks it.
func (h *Handlers) checkSetUpHere(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID, remove, rented bool) error {
	done, err := q.HasSucceededHostSetup(ctx, hostID)
	if err != nil {
		return fmt.Errorf("check host setup: %w", err)
	}
	if !done && !rented {
		return problem.Conflict(msgNotSetUpHere)
	}
	if !remove {
		return nil
	}
	live, err := h.liveRuns(ctx, q, hostID)
	if err != nil {
		return err
	}
	if live > 0 {
		return problem.Conflict(MsgRunActive)
	}
	// Before anything changes on the machine. The delete at the end checks again.
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return nil
	}
	return engine.CheckNotOnlyRunner(ctx, q, *id)
}

// execute runs the steps of an operation and keeps its row current.
func (h *Handlers) execute(opID, hostID uuid.UUID, run func(context.Context, func([]gen.HostStep)) bool, timeout time.Duration) {
	defer h.wg.Done()
	ctx, cancel := context.WithTimeout(h.ctx, timeout)
	defer cancel()
	q := sqlcgen.New(h.pool)
	save := func(state string, list []gen.HostStep, ended *time.Time) error {
		data, err := json.Marshal(storable(list))
		if err != nil {
			err = fmt.Errorf("encode host steps: %w", err)
			if ended == nil {
				return err
			}
			// The same list never encodes, so the operation ends without it.
			h.logger.Error("end a host operation without its steps", slog.String("host_id", hostID.String()), slog.Any("error", err))
			state, data = "failed", []byte("[]")
		}
		// A write that ends the operation must survive the end of ctx.
		wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer wcancel()
		if err := q.UpdateHostOperation(wctx, sqlcgen.UpdateHostOperationParams{ID: opID, State: state, Steps: data, EndedAt: ended}); err != nil {
			return fmt.Errorf("update host operation: %w", err)
		}
		h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
		return nil
	}
	var last []gen.HostStep
	ok := run(ctx, func(list []gen.HostStep) {
		last = list
		if err := save("running", list, nil); err != nil {
			h.logger.Error("save the steps of a host operation", slog.String("host_id", hostID.String()), slog.Any("error", err))
		}
	})
	end := h.now().UTC()
	state := "succeeded"
	if !ok {
		state = "failed"
	}
	// While the row says running, the host takes no operation. So this write is repeated until it
	// succeeds or the server stops: then Recover ends the row at the next start.
	pause := link.Backoff{Min: time.Second, Max: 30 * time.Second}
	for {
		err := save(state, last, &end)
		if err == nil {
			return
		}
		wait := pause.Next()
		h.logger.Error("save the end of a host operation", slog.String("host_id", hostID.String()), slog.Any("error", err), slog.String("retry_in", wait.String()))
		select {
		case <-h.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// storable returns the steps without what can never be saved: the NUL character, which jsonb refuses,
// and a time that Go reads from JSON and cannot write, such as one with the offset +24:00. The steps
// come from the machine.
func storable(list []gen.HostStep) []gen.HostStep {
	out := slices.Clone(list)
	for i := range out {
		out[i].Key = strings.ReplaceAll(out[i].Key, "\x00", "\uFFFD")
		out[i].Message = strings.ReplaceAll(out[i].Message, "\x00", "\uFFFD")
		out[i].StartedAt, out[i].EndedAt = encodable(out[i].StartedAt), encodable(out[i].EndedAt)
	}
	return out
}

// encodable returns t, or nil when JSON cannot hold it.
func encodable(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	if _, err := t.MarshalJSON(); err != nil {
		return nil
	}
	return t
}

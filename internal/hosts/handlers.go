// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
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
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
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
	hub Dropper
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
		steps, err := interruptedSteps(r.Steps, r.Kind)
		if err != nil {
			return err
		}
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
// runs, and skips the steps after it. An update that had disabled the runner says so.
func interruptedSteps(raw []byte, kind string) ([]gen.HostStep, error) {
	steps := []gen.HostStep{}
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("read steps: %w", err)
	}
	failed := false
	note := ""
	if kind == "update" && runnerMayBeDisabled(steps) {
		note = " " + RunnerStaysDisabled
	}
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
	return steps, nil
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

var (
	userPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	labelRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

func validAddress(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	if s == "" || len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if !labelRe.MatchString(label) {
			return false
		}
	}
	return true
}

type hostFields struct {
	name, address, user string
	port                int
}

func validateFields(name, address, user string, port *int) (hostFields, []gen.FieldError) {
	var fields []gen.FieldError
	f := hostFields{name: strings.TrimSpace(name), address: strings.TrimSpace(address), user: user, port: 22}
	if f.name == "" || len(f.name) > 60 {
		fields = append(fields, problem.Field("name", gen.InvalidFormat))
	}
	if !validAddress(f.address) {
		fields = append(fields, problem.Field("address", gen.InvalidFormat))
	}
	if !userPattern.MatchString(user) {
		fields = append(fields, problem.Field("login_user", gen.InvalidFormat))
	}
	if port != nil {
		if *port < 1 || *port > 65535 {
			fields = append(fields, problem.Field("port", gen.OutOfRange))
		}
		f.port = *port
	}
	return f, fields
}

// newKey makes or reads the key of a request and seals it.
func (h *Handlers) newKey(id uuid.UUID, source gen.HostKeySource, pasted *string) (public string, sealed []byte, field []gen.FieldError, err error) {
	var private []byte
	switch source {
	case "generate":
		if pasted != nil && *pasted != "" {
			return "", nil, []gen.FieldError{problem.Field("private_key", gen.InvalidFormat)}, nil
		}
		private, public, err = GenerateKey()
		if err != nil {
			return "", nil, nil, err
		}
	case "paste":
		if pasted == nil || strings.TrimSpace(*pasted) == "" {
			return "", nil, []gen.FieldError{problem.Field("private_key", gen.Required)}, nil
		}
		var perr error
		private, public, perr = ParseKey(*pasted)
		if perr != nil {
			return "", nil, []gen.FieldError{problem.FieldWithDetail("private_key", gen.InvalidFormat, perr.Error())}, nil
		}
	default:
		return "", nil, []gen.FieldError{problem.Field("key_source", gen.InvalidFormat)}, nil
	}
	sealed, err = Seal(h.masterKey, id, private)
	return public, sealed, nil, err
}

func (h *Handlers) toHost(r sqlcgen.GetHostRow, last *gen.HostOperation) gen.Host {
	out := gen.Host{
		Id: r.ID, Name: r.Name, Connection: gen.HostConnection(r.Connection), Connected: h.Connected(r.ID),
		ServiceVersion: r.ServiceVersion, Address: r.Address, LoginUser: r.LoginUser,
		PublicKey: r.PublicKey, RunnerId: r.RunnerID, LastOperation: last, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		HasLogin: r.HasLogin, LoginState: gen.HostLoginState(r.LoginState), LastSeenAt: r.LastSeenAt,
	}
	if r.Port != nil {
		port := int(*r.Port)
		out.Port = &port
	}
	if r.HostKey != nil {
		if fp := Fingerprint(*r.HostKey); fp != "" {
			out.HostKeyFingerprint = &fp
		}
	}
	if r.PendingHostKey != nil {
		if fp := Fingerprint(*r.PendingHostKey); fp != "" {
			out.PendingHostKeyFingerprint = &fp
		}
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
				signIn := SignInFromMessage(st.Message)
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

// CreateHost adds a host: one with SSH data and a generated or pasted key, or one that gets a
// command.
func (h *Handlers) CreateHost(ctx context.Context, req gen.CreateHostRequestObject) (gen.CreateHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	b := req.Body
	connection := gen.HostConnectionSsh
	if b.Connection != nil {
		connection = *b.Connection
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("make host id: %w", err)
	}
	var create func(q *sqlcgen.Queries) error
	switch connection {
	case gen.HostConnectionCommand:
		name := strings.TrimSpace(b.Name)
		fields := sshFields(b.Address, b.Port, b.LoginUser, b.KeySource, b.PrivateKey)
		if name == "" || len(name) > 60 {
			fields = append(fields, problem.Field("name", gen.InvalidFormat))
		}
		if len(fields) > 0 {
			return nil, problem.Invalid(fields...)
		}
		create = func(q *sqlcgen.Queries) error {
			return q.CreateCommandHost(ctx, sqlcgen.CreateCommandHostParams{ID: id, Name: name})
		}
	case gen.HostConnectionSsh:
		f, fields := validateFields(b.Name, deref(b.Address), deref(b.LoginUser), b.Port)
		var source gen.HostKeySource
		if b.KeySource != nil {
			source = *b.KeySource
		}
		public, sealed, keyFields, err := h.newKey(id, source, b.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("make host key: %w", err)
		}
		if fields = append(fields, keyFields...); len(fields) > 0 {
			return nil, problem.Invalid(fields...)
		}
		create = func(q *sqlcgen.Queries) error {
			port, version := int32(f.port), int32(KeyVersion) //nolint:gosec // Validated to 65535.
			_, err := q.CreateHost(ctx, sqlcgen.CreateHostParams{
				ID: id, Name: f.name, Address: &f.address, Port: &port, LoginUser: &f.user,
				PublicKey: &public, PrivateKeyCiphertext: sealed, KeyVersion: &version,
			})
			return err
		}
	default:
		return nil, problem.Invalid(problem.Field("connection", gen.InvalidFormat))
	}
	var out gen.Host
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := create(q); err != nil {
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

// sshFields refuses the fields of SSH on a host that has none. A port of 22 is the default of the
// contract, which a generated client may send by itself.
func sshFields(address *string, port *int, user *string, source *gen.HostKeySource, key *string) []gen.FieldError {
	var out []gen.FieldError
	for _, f := range []struct {
		name string
		sent bool
	}{
		{"address", address != nil},
		{"port", port != nil && *port != 22},
		{"login_user", user != nil},
		{"key_source", source != nil},
		{"private_key", key != nil},
	} {
		if f.sent {
			out = append(out, problem.Field(f.name, gen.InvalidFormat))
		}
	}
	return out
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

// ReplaceHost changes a host.
func (h *Handlers) ReplaceHost(ctx context.Context, req gen.ReplaceHostRequestObject) (gen.ReplaceHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	b := req.Body
	var out gen.Host
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := q.GetHost(ctx, req.HostId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("get host: %w", err)
		}
		if row.Connection == string(gen.HostConnectionCommand) {
			name := strings.TrimSpace(b.Name)
			fields := sshFields(b.Address, b.Port, b.LoginUser, b.KeySource, b.PrivateKey)
			if name == "" || len(name) > 60 {
				fields = append(fields, problem.Field("name", gen.InvalidFormat))
			}
			if len(fields) > 0 {
				return problem.Invalid(fields...)
			}
			err = q.RenameHost(ctx, sqlcgen.RenameHostParams{ID: req.HostId, Name: name})
		} else {
			err = h.replaceSSH(ctx, q, req.HostId, b)
		}
		var pe *problem.Error
		switch {
		case uniqueName(err):
			return problem.Invalid(problem.Field("name", gen.NotUnique))
		case errors.As(err, &pe):
			return err
		case err != nil:
			return fmt.Errorf("update host: %w", err)
		}
		out, err = h.read(ctx, q, req.HostId)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: out.Id})
	return gen.ReplaceHost200JSONResponse(out), nil
}

// replaceSSH changes the SSH data of a host.
func (h *Handlers) replaceSSH(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, b *gen.HostUpdate) error {
	f, fields := validateFields(b.Name, deref(b.Address), deref(b.LoginUser), b.Port)
	var public string
	var sealed []byte
	if b.KeySource != nil {
		var keyFields []gen.FieldError
		var err error
		public, sealed, keyFields, err = h.newKey(id, *b.KeySource, b.PrivateKey)
		if err != nil {
			return fmt.Errorf("make host key: %w", err)
		}
		fields = append(fields, keyFields...)
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	port, version := int32(f.port), int32(KeyVersion) //nolint:gosec // Validated to 65535.
	if _, err := q.UpdateHost(ctx, sqlcgen.UpdateHostParams{ID: id, Name: f.name, Address: &f.address, Port: &port, LoginUser: &f.user}); err != nil {
		return err
	}
	if sealed == nil {
		return nil
	}
	return q.ReplaceHostKey(ctx, sqlcgen.ReplaceHostKeyParams{ID: id, PublicKey: &public, PrivateKeyCiphertext: sealed, KeyVersion: &version})
}

// DeleteHost removes the record of a host.
func (h *Handlers) DeleteHost(ctx context.Context, req gen.DeleteHostRequestObject) (gen.DeleteHostResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	n, err := sqlcgen.New(h.pool).DeleteHost(ctx, req.HostId)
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

// ConfirmHostKey pins the key the host showed, when the fingerprint is its one.
func (h *Handlers) ConfirmHostKey(ctx context.Context, req gen.ConfirmHostKeyRequestObject) (gen.ConfirmHostKeyResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	var out gen.Host
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := q.GetHost(ctx, req.HostId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get host: %w", err)
		}
		if row.Connection == string(gen.HostConnectionCommand) {
			return problem.InvalidState("A host that was added with its command has no host key")
		}
		if row.PendingHostKey == nil {
			return problem.InvalidState("The host showed no key to confirm: run a check first")
		}
		if Fingerprint(*row.PendingHostKey) != strings.TrimSpace(req.Body.Fingerprint) {
			return problem.Conflict("The fingerprint is not the one of the key the host showed: run the check again")
		}
		// Pin exactly the key whose fingerprint the person confirmed.
		if _, err := q.PinHostKey(ctx, sqlcgen.PinHostKeyParams{ID: req.HostId, PendingHostKey: *row.PendingHostKey}); db.IsNoRows(err) {
			return problem.Conflict("The host showed another key meanwhile: run the check again")
		} else if err != nil {
			return fmt.Errorf("pin host key: %w", err)
		}
		out, err = h.read(ctx, q, req.HostId)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: out.Id})
	return gen.ConfirmHostKey200JSONResponse(out), nil
}

// ForgetHostKey removes the pinned host key.
func (h *Handlers) ForgetHostKey(ctx context.Context, req gen.ForgetHostKeyRequestObject) (gen.ForgetHostKeyResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.pool)
	if row, err := q.GetHost(ctx, req.HostId); err == nil && row.Connection == string(gen.HostConnectionCommand) {
		return nil, problem.InvalidState("A host that was added with its command has no host key")
	}
	if _, err := q.ForgetHostKey(ctx, req.HostId); db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("forget host key: %w", err)
	}
	out, err := h.read(ctx, q, req.HostId)
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: out.Id})
	return gen.ForgetHostKey200JSONResponse(out), nil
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
const msgNotSetUpHere = "This host was not set up from windkraft, so windkraft does not update or remove anything on it."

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
	out, err := h.start(ctx, req.HostId, kind, req.Body.Setup)
	if err != nil {
		return nil, err
	}
	return gen.StartHostOperation202JSONResponse(out), nil
}

// start starts a checked operation on a host.
func (h *Handlers) start(ctx context.Context, hostID uuid.UUID, kind gen.HostOperationKind, form *gen.HostSetup) (gen.HostOperation, error) {
	var none gen.HostOperation
	q := sqlcgen.New(h.pool)
	secret, err := q.GetHostSecret(ctx, hostID)
	if db.IsNoRows(err) {
		return none, problem.ErrNotFound
	}
	if err != nil {
		return none, fmt.Errorf("get host secret: %w", err)
	}
	service := onService(secret.Connection, kind)
	var target Target
	if service {
		if err := h.checkOnService(secret.Connection, hostID, kind); err != nil {
			return none, err
		}
	} else {
		private, err := Open(h.masterKey, hostID, secret.PrivateKeyCiphertext)
		if err != nil {
			h.logger.Error("open host key", slog.String("host_id", hostID.String()), slog.Any("error", err))
			return none, problem.Conflict("The stored key of this host does not open with the master key: replace the key of the host")
		}
		signer, err := Signer(private)
		if err != nil {
			return none, fmt.Errorf("read host key: %w", err)
		}
		target = Target{
			Dial:  DialConfig{Address: deref(secret.Address), Port: int(derefPort(secret.Port)), User: deref(secret.LoginUser), Signer: signer, Pinned: deref(secret.HostKey)},
			Store: offerStore{pool: h.pool, hostID: hostID},
		}
	}
	var startedBy *uuid.UUID
	if u, ok := auth.UserFrom(ctx); ok && u.ID != uuid.Nil {
		id := u.ID
		startedBy = &id
	}
	if kind == "update" || kind == "remove" {
		if err := h.checkSetUpHere(ctx, q, hostID, kind == "remove"); err != nil {
			return none, err
		}
	}
	row, err := q.GetHost(ctx, hostID)
	if err != nil {
		return none, fmt.Errorf("get host: %w", err)
	}
	// The form with the logins lives in memory, in the steps or in the frame, and nowhere else.
	var body *gen.HostSetup
	var login *HostLogin
	switch kind {
	case gen.HostOperationKindSetup:
		copied := *form
		if copied.RunnerName == nil {
			copied.RunnerName = &secret.Name
		}
		body = &copied
	case gen.HostOperationKindLogins:
		if row.LoginState == string(gen.HostLoginStateNone) {
			return none, problem.Conflict("windkraft has written no login to this host: set it up first")
		}
	case gen.HostOperationKindCheck, gen.HostOperationKindUpdate, gen.HostOperationKindRemove, gen.HostOperationKindMove:
	}
	if kind == gen.HostOperationKindSetup || kind == gen.HostOperationKindLogins || (kind == gen.HostOperationKindUpdate && row.LoginState == string(gen.HostLoginStateOutdated)) {
		of, err := h.loginOf(ctx, row)
		if err != nil {
			return none, err
		}
		login = &of
	}
	timeout := setupTimeout
	if kind == gen.HostOperationKindCheck || kind == gen.HostOperationKindLogins {
		timeout = operationTimeout
	}
	var run func(ctx context.Context, save func([]gen.HostStep)) bool
	var pending []gen.HostStep
	if service {
		frame := hostwire.HostOperation{Kind: string(kind), Setup: body}
		if login != nil {
			frame.Login = &hostwire.HostLogin{Login: login.Login, Version: login.Version, Installed: login.Installed}
		}
		if kind == gen.HostOperationKindMove {
			frame.PublicKey = deref(secret.PublicKey)
		}
		var conn *serviceConn
		pending = Pending(h.serviceSteps(hostID, &conn))
		op := serviceOperation{hostID: hostID, kind: kind, frame: frame}
		run = func(ctx context.Context, save func([]gen.HostStep)) bool {
			var last []gen.HostStep
			keep := func(l []gen.HostStep) {
				last = l
				save(l)
			}
			ok := h.runOnService(ctx, op, keep)
			if kind == gen.HostOperationKindMove {
				ok = h.finishMove(ctx, hostID, ok, last, keep)
			}
			return ok
		}
	} else {
		steps, err := h.sshSteps(target, hostID, kind, body, login)
		if err != nil {
			return none, fmt.Errorf("build %s steps: %w", kind, err)
		}
		pending = Pending(steps)
		run = func(ctx context.Context, save func([]gen.HostStep)) bool {
			sess := &Session{}
			defer func() {
				if sess.Remote != nil {
					_ = sess.Remote.Close()
				}
			}()
			return Run(ctx, steps, sess, h.now, save)
		}
	}
	initial, err := json.Marshal(pending)
	if err != nil {
		return none, fmt.Errorf("encode steps: %w", err)
	}
	opID, err := q.CreateHostOperation(ctx, sqlcgen.CreateHostOperationParams{HostID: hostID, Kind: string(kind), Steps: initial, StartedBy: startedBy})
	if err != nil {
		if pg, ok := asPg(err); ok && pg.Code == "23505" {
			return none, problem.Conflict("An operation is already running on this host")
		}
		return none, fmt.Errorf("create host operation: %w", err)
	}
	op, err := q.GetHostOperation(ctx, sqlcgen.GetHostOperationParams{ID: opID, HostID: hostID})
	if err != nil {
		return none, fmt.Errorf("get host operation: %w", err)
	}
	out, err := toOperation(op)
	if err != nil {
		return none, err
	}
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	h.wg.Add(1)
	go h.execute(opID, hostID, run, timeout) //nolint:contextcheck // The operation outlives the request and ends with h.ctx.
	return out, nil
}

// sshSteps builds the steps of an operation over SSH.
func (h *Handlers) sshSteps(t Target, hostID uuid.UUID, kind gen.HostOperationKind, body *gen.HostSetup, login *HostLogin) ([]Step, error) {
	switch kind {
	case gen.HostOperationKindCheck:
		steps := CheckSteps(t)
		if h.setup != nil {
			steps = append(steps, h.setup.LoginCheckStep(hostID))
		}
		return steps, nil
	case gen.HostOperationKindSetup:
		return h.setup.Steps(t.Ops(), hostID, *body, *login)
	case gen.HostOperationKindUpdate:
		return h.setup.UpdateSteps(t.Ops(), hostID, login)
	case gen.HostOperationKindLogins:
		return h.setup.LoginSteps(t.Ops(), hostID, *login)
	case gen.HostOperationKindRemove:
		return h.setup.RemoveSteps(t.Ops(), hostID)
	case gen.HostOperationKindMove:
	}
	return nil, fmt.Errorf("no steps for %s", kind)
}

// checkSetUpHere refuses an update or a remove on a host that this server did not set up. A
// runner_id alone is not enough: a host that Ansible or a person set up has the same paths. A
// remove is also refused while a run is active on the runner.
func (h *Handlers) checkSetUpHere(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID, remove bool) error {
	done, err := q.HasSucceededHostSetup(ctx, hostID)
	if err != nil {
		return fmt.Errorf("check host setup: %w", err)
	}
	if !done {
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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefPort(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

// execute runs the steps of an operation and keeps its row current.
func (h *Handlers) execute(opID, hostID uuid.UUID, run func(context.Context, func([]gen.HostStep)) bool, timeout time.Duration) {
	defer h.wg.Done()
	ctx, cancel := context.WithTimeout(h.ctx, timeout)
	defer cancel()
	q := sqlcgen.New(h.pool)
	save := func(state string, list []gen.HostStep, ended *time.Time) {
		data, err := json.Marshal(list)
		if err != nil {
			h.logger.Error("encode host steps", slog.Any("error", err))
			return
		}
		// A write that ends the operation must survive the end of ctx.
		wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer wcancel()
		if err := q.UpdateHostOperation(wctx, sqlcgen.UpdateHostOperationParams{ID: opID, State: state, Steps: data, EndedAt: ended}); err != nil {
			h.logger.Error("update host operation", slog.String("host_id", hostID.String()), slog.Any("error", err))
			return
		}
		h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	}
	var last []gen.HostStep
	ok := run(ctx, func(list []gen.HostStep) {
		last = list
		save("running", list, nil)
	})
	end := h.now().UTC()
	state := "succeeded"
	if !ok {
		state = "failed"
	}
	save(state, last, &end)
}

// offerStore saves the key a host showed while none was pinned.
type offerStore struct {
	pool   *pgxpool.Pool
	hostID uuid.UUID
}

func (o offerStore) Offer(ctx context.Context, key string) error {
	return sqlcgen.New(o.pool).SetPendingHostKey(ctx, sqlcgen.SetPendingHostKeyParams{ID: o.hostID, PendingHostKey: &key})
}

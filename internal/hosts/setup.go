// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
)

// setupTimeout is how long a setup may run: apt and the downloads take longer than a check.
const setupTimeout = 60 * time.Minute

// Hub knows the live connections of the runners and ends one. The runner hub is one.
type Hub interface {
	Drop(runnerID uuid.UUID)
	Connected() []engine.ConnectedRunner
}

// Deleter deletes the runner of a host. The engine is one. workSaved says that the work of every
// task on the host was proved to be on the remote.
type Deleter interface {
	DeleteHostRunner(ctx context.Context, hostID uuid.UUID, workSaved bool) (*uuid.UUID, error)
}

// SetDeleter sets the engine that deletes runners. Call it before the handlers serve.
func (h *Handlers) SetDeleter(d Deleter) { h.deleter = d }

// SetHub sets the hub that knows which runners are connected and ends the connection of one that
// was cut off. Call it before the handlers serve. Without a hub no runner is connected and nothing
// is dropped.
func (h *Handlers) SetHub(d Hub) { h.hub = d }

// SetupSteps is what the server needs of the setup. The package setup implements it: it imports this
// package, so the handlers get it by a setter.
type SetupSteps interface {
	// Release says what the script of a command installs: cosign, where a release is downloaded
	// from and who signs it.
	Release() (cosign Cosign, base, identity, issuer string)
}

// SetSetup turns the setup on. Call it before the handlers serve. Without it a setup answers 409.
func (h *Handlers) SetSetup(s SetupSteps) { h.setup = s }

// Registrar returns the registrar of the handlers.
func (h *Handlers) Registrar() Registrar { return registrar{h} }

type registrar struct{ h *Handlers }

// HasRunner reports whether hosts.runner_id is set.
func (r registrar) HasRunner(ctx context.Context, hostID uuid.UUID) (bool, error) {
	id, err := sqlcgen.New(r.h.pool).GetHostRunnerID(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	return id != nil, nil
}

// Register creates the runner of the host, or reuses the one the host has and
// rotates its token, in one transaction.
func (r registrar) Register(ctx context.Context, hostID uuid.UUID, p RegisterParams) (Registration, error) {
	var out Registration
	err := db.InTx(ctx, r.h.pool, func(q *sqlcgen.Queries) error {
		existing, err := q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		rental, rented, err := liveRental(ctx, q, hostID)
		if err != nil {
			return err
		}
		var accounts []gen.RunnerCapacity
		if rented {
			// Nobody is signed in on it yet. The runner is not paused, because the hub refuses a
			// paused one and no sign-in could be checked. windkraft rentals sets the slots.
			p.Capacity = slices.Clone(p.Capacity)
			for i := range p.Capacity {
				p.Capacity[i].Slots = 0
			}
			if err := json.Unmarshal(rental.Slots, &accounts); err != nil {
				return fmt.Errorf("read the slots of a rental: %w", err)
			}
			for i := range accounts {
				accounts[i].Slots = 0
			}
		}
		if existing != nil {
			// Before the runner row is written, as in runners.Register: AddCapacities needs this lock.
			if err := q.LockProviderAccounts(ctx); err != nil {
				return fmt.Errorf("lock provider accounts: %w", err)
			}
			tok, err := runners.RotateToken(ctx, q, *existing, nil)
			switch {
			case err == nil:
				if err := runners.AddAccounts(ctx, q, *existing, accounts); err != nil {
					return err
				}
				// A newly chosen program gets its capacity. Slots and accounts that exist stay.
				if err := runners.AddCapacities(ctx, q, *existing, capacityOf(p.Capacity)); err != nil {
					return err
				}
				out = Registration{RunnerID: *existing, Token: tok}
				return nil
			case !isNotFound(err):
				return err
			}
		}
		params := runners.RegisterParams{Name: p.Name, Enabled: true, ReadAccess: true, Capacity: capacityOf(p.Capacity), StoreOff: true}
		if rented {
			priority := int(rental.Priority)
			params.Priority, params.Capacity = &priority, nil
		}
		id, tok, err := runners.Register(ctx, q, params)
		if err != nil {
			return err
		}
		if rented {
			if err := runners.AddAccounts(ctx, q, id, accounts); err != nil {
				return err
			}
			if err := runners.AddCapacities(ctx, q, id, capacityOf(p.Capacity)); err != nil {
				return err
			}
		}
		if err := q.SetHostRunner(ctx, sqlcgen.SetHostRunnerParams{ID: hostID, RunnerID: &id}); err != nil {
			return fmt.Errorf("set host runner: %w", err)
		}
		out = Registration{RunnerID: id, Token: tok, Created: true}
		return nil
	})
	if err != nil {
		return Registration{}, err
	}
	r.h.bus.Publish(events.Event{Kind: events.KindRunner, ID: out.RunnerID})
	r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	return out, nil
}

func capacityOf(list []Capacity) []gen.RunnerCapacity {
	out := make([]gen.RunnerCapacity, len(list))
	for i, c := range list {
		out[i] = gen.RunnerCapacity{AgentType: c.AgentType, Slots: c.Slots}
	}
	return out
}

// Enabled reports whether the runner of the host is enabled.
func (r registrar) Enabled(ctx context.Context, hostID uuid.UUID) (bool, error) {
	q := sqlcgen.New(r.h.pool)
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return false, nil
	}
	on, err := q.GetRunnerEnabled(ctx, *id)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get runner: %w", err)
	}
	return on, nil
}

// Connection reports whether the hub holds a connection of the runner of the host, whether that
// runner is outside its hours, and why it is not ready, when it says so.
func (r registrar) Connection(ctx context.Context, hostID uuid.UUID) (RunnerConnection, error) {
	q := sqlcgen.New(r.h.pool)
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return RunnerConnection{}, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return RunnerConnection{}, nil
	}
	out := RunnerConnection{RunnerID: *id}
	if r.h.hub == nil {
		return out, nil
	}
	connected := r.h.hub.Connected()
	i := slices.IndexFunc(connected, func(c engine.ConnectedRunner) bool { return c.ID == *id })
	if i < 0 {
		return out, nil
	}
	out.AgentTypes = connected[i].AgentTypes
	out.ConnectionID = connected[i].ConnectionID
	row, err := q.GetRunner(ctx, *id)
	if db.IsNoRows(err) {
		return RunnerConnection{}, nil
	}
	if err != nil {
		return RunnerConnection{}, fmt.Errorf("get runner: %w", err)
	}
	out.Connected = true
	out.OutsideHours = row.OutsideHoursUntil != nil
	if row.NotReadyReason != nil {
		out.NotReady = *row.NotReadyReason
	}
	return out, nil
}

// SetEnabled sets runners.enabled of the runner of the host, in one transaction.
func (r registrar) SetEnabled(ctx context.Context, hostID uuid.UUID, enabled bool) (bool, error) {
	var was bool
	var runnerID *uuid.UUID
	err := db.InTx(ctx, r.h.pool, func(q *sqlcgen.Queries) error {
		id, err := q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		if id == nil {
			return nil
		}
		was, err = q.GetRunnerEnabled(ctx, *id)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get runner: %w", err)
		}
		if _, err := q.SetRunnerEnabled(ctx, sqlcgen.SetRunnerEnabledParams{ID: *id, Enabled: enabled}); err != nil {
			return fmt.Errorf("set runner enabled: %w", err)
		}
		runnerID = id
		return nil
	})
	if err != nil {
		return false, err
	}
	if runnerID != nil {
		r.h.bus.Publish(events.Event{Kind: events.KindRunner, ID: *runnerID})
		r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	}
	return was, nil
}

// LiveRuns counts the live runs of the runner of the host.
func (r registrar) LiveRuns(ctx context.Context, hostID uuid.UUID) (int, error) {
	return r.h.liveRuns(ctx, sqlcgen.New(r.h.pool), hostID)
}

// liveRuns counts the live runs of the runner of a host. A host without a runner has none.
func (h *Handlers) liveRuns(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID) (int, error) {
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return 0, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return 0, nil
	}
	runs, err := q.ListLiveRunsOfRunner(ctx, *id)
	if err != nil {
		return 0, fmt.Errorf("list live runs: %w", err)
	}
	return len(runs), nil
}

// CutOff deletes the runner of the host and takes it from the host, then ends its
// connection. The history keeps its name.
func (r registrar) CutOff(ctx context.Context, hostID uuid.UUID) error {
	// Every removal of a rented host is a strict one, so its cut-off comes after the proof.
	_, rented, err := liveRental(ctx, sqlcgen.New(r.h.pool), hostID)
	if err != nil {
		return err
	}
	return r.h.cutOff(ctx, hostID, rented)
}

func (h *Handlers) cutOff(ctx context.Context, hostID uuid.UUID, workSaved bool) error {
	runnerID, err := h.deleter.DeleteHostRunner(ctx, hostID, workSaved)
	if err != nil || runnerID == nil {
		return err
	}
	if h.hub != nil {
		h.hub.Drop(*runnerID)
	}
	return nil
}

// RunnerOwnsToken reports whether the runner that has this token hash is the runner of the host.
func (r registrar) RunnerOwnsToken(ctx context.Context, hostID uuid.UUID, tokenHash []byte) (bool, error) {
	q := sqlcgen.New(r.h.pool)
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return false, nil
	}
	owner, err := q.GetRunnerByTokenHash(ctx, tokenHash)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get runner by token: %w", err)
	}
	return owner.ID == *id, nil
}

// TaskNumbers returns the numbers of the tasks of the ids that exist.
func (r registrar) TaskNumbers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	rows, err := sqlcgen.New(r.h.pool).ListTaskNumbers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list task numbers: %w", err)
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		out[row.ID] = row.Number
	}
	return out, nil
}

func isNotFound(err error) bool {
	pe, ok := err.(*problem.Error) //nolint:errorlint // problem.ErrNotFound is returned as is.
	return ok && pe.Code == problem.ErrNotFound.Code
}

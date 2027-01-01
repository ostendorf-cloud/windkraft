// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// A rented host belongs to its rental until that ends: the rental pauses the runner, proves that
// the work is pushed, removes the runner and deletes the record of the host.

// liveRental returns the rental of a host that did not end.
func liveRental(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID) (sqlcgen.GetLiveRentalOfHostRow, bool, error) {
	row, err := q.GetLiveRentalOfHost(ctx, hostID)
	if db.IsNoRows(err) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("get the rental of a host: %w", err)
	}
	return row, true, nil
}

func refuseRented(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID) error {
	rental, rented, err := liveRental(ctx, q, hostID)
	if err != nil || !rented {
		return err
	}
	return problem.Conflict("This host is rented. End the rental with: windkraft rentals stop " + rental.Name)
}

// msgRentalEnds refuses to change a machine that is about to be deleted.
const msgRentalEnds = "The rental of this host ends, so nothing is set up or updated on it any more"

// refuseEnding refuses an operation that changes a rented host once its rental ends.
func refuseEnding(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID) error {
	rental, rented, err := liveRental(ctx, q, hostID)
	if err != nil {
		return err
	}
	if rented && rental.State == string(gen.RentalEnding) {
		return problem.Conflict(msgRentalEnds)
	}
	return nil
}

// CheckRentable refuses while this server could not add a rented machine: without its master key,
// a release version and a public address.
func (h *Handlers) CheckRentable() error {
	if err := h.enabled(); err != nil {
		return err
	}
	return h.checkRelease()
}

// StartRentalRemoval starts the strict removal of a rented host: it deletes nothing unless the work
// of every task on the host is proved to be pushed. Only the end of a rental calls it.
func (h *Handlers) StartRentalRemoval(ctx context.Context, hostID uuid.UUID) (gen.HostOperation, error) {
	return h.start(ctx, hostID, gen.HostOperationKindRemove, nil, true)
}

// DeleteRentalRunner deletes the runner of a rented host without the machine. workSaved says that no
// work was on it: otherwise the machine is gone and the tasks hear that commits may be lost.
func (h *Handlers) DeleteRentalRunner(ctx context.Context, hostID uuid.UUID, workSaved bool) error {
	return h.cutOff(ctx, hostID, workSaved)
}

// PauseRentalRunner pauses the runner of a rented host, and does nothing when it is paused.
func (h *Handlers) PauseRentalRunner(ctx context.Context, hostID uuid.UUID) error {
	reg := registrar{h}
	on, err := reg.Enabled(ctx, hostID)
	if err != nil || !on {
		return err
	}
	_, err = reg.SetEnabled(ctx, hostID, false)
	return err
}

// DropRentalHost ends the connection of the machine of a rental that ended. Its record is gone.
func (h *Handlers) DropRentalHost(hostID uuid.UUID) { h.dropService(hostID, "the rental ended") }

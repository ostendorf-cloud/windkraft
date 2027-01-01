// SPDX-License-Identifier: Elastic-2.0

// Package rentals keeps the servers that a person rents from the Hetzner Cloud
// for a few hours, and ends them. The command line tool buys a server with the
// credentials of the person. This package deletes it with a token of its own,
// so the end comes also when the computer of the person is off.
//
// The end never trusts what it did before: every pass reads the present state
// of the runner, the machine and the cloud, and does the first step that is
// open. A restart between any two steps therefore loses nothing.
package rentals

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Hosts is what the rentals need of the hosts.
type Hosts interface {
	// CheckRentable refuses while no machine could be added as a host.
	CheckRentable() error
	Connected(hostID uuid.UUID) bool
	StartRentalRemoval(ctx context.Context, hostID uuid.UUID) (gen.HostOperation, error)
	// DeleteRentalRunner deletes the runner without its machine. workSaved says
	// that no work was on it.
	DeleteRentalRunner(ctx context.Context, hostID uuid.UUID, workSaved bool) error
	PauseRentalRunner(ctx context.Context, hostID uuid.UUID) error
	DropRentalHost(hostID uuid.UUID)
}

// Options are the inputs of a Service.
type Options struct {
	Pool   *pgxpool.Pool
	Engine *engine.Service
	Hosts  Hosts
	// Token reads and deletes in the Hetzner project of the rentals. Without it
	// the rentals are off.
	Token config.Secret
	// Endpoint and HTTPClient replace the API of Hetzner in a test.
	Endpoint   string
	HTTPClient *http.Client
	Logger     *slog.Logger
	// Now is the clock. The default is the one of the engine.
	Now func() time.Time
}

// Service implements the rental operations of the contract and the worker that
// ends the rentals.
type Service struct {
	pool   *pgxpool.Pool
	engine *engine.Service
	hosts  Hosts
	// cloud is nil without a token.
	cloud  *cloud
	logger *slog.Logger
	now    func() time.Time
	wake   chan struct{}

	mu sync.Mutex
	// retryAt is when a failed step of a rental is tried again, and lostSince
	// when its machine was first seen without a connection. Both live in memory:
	// a restart tries at once and gives the machine its time to connect.
	retryAt, lostSince map[uuid.UUID]time.Time
	// again are the rentals that somebody asked to try at once.
	again map[uuid.UUID]bool
}

// New returns the service. RunWorker ends the rentals.
func New(o Options) *Service {
	s := &Service{
		pool: o.Pool, engine: o.Engine, hosts: o.Hosts, logger: o.Logger, now: o.Now, wake: make(chan struct{}, 1),
		retryAt: map[uuid.UUID]time.Time{}, lostSince: map[uuid.UUID]time.Time{}, again: map[uuid.UUID]bool{},
	}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = o.Engine.Now
	}
	if o.Token != "" {
		s.cloud = newCloud(o.Token, o.Endpoint, o.HTTPClient)
	}
	return s
}

// enabled refuses every operation except reading while the server has no token.
func (s *Service) enabled() error {
	if s.cloud == nil {
		return problem.Conflict("Rentals are off: set WINDKRAFT_HCLOUD_TOKEN or WINDKRAFT_HCLOUD_TOKEN_FILE to a token of the Hetzner project for rented servers")
	}
	return nil
}

// Wake makes the worker look at once. It never waits.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// changed tells the clients. A rental shows with its host.
func (s *Service) changed(hostID *uuid.UUID) {
	e := events.Event{Kind: events.KindHost}
	if hostID != nil {
		e.ID = *hostID
	}
	s.engine.Bus().Publish(e)
}

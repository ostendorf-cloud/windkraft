// SPDX-License-Identifier: Elastic-2.0

package ops

import (
	"context"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

// MsgRunActive is the refusal while a run is active. The step idle of a remove uses it too.
const MsgRunActive = "A run is active on the runner of this host. Pause the runner on the Runners page, wait until its runs have ended, then remove it."

// RunnerStaysDisabled ends the message of a step of an update or an added program that failed after the runner was disabled.
const RunnerStaysDisabled = "The runner stays paused. Resume it on the Runners page once the host works."

// Capacity is the slots of one agent type of a runner.
type Capacity struct {
	AgentType gen.AgentType
	Slots     int
}

// RegisterParams is what the setup tells the registrar about the runner.
type RegisterParams struct {
	Name     string
	Capacity []Capacity
}

// Registration is the runner of a host with a fresh token.
type Registration struct {
	RunnerID uuid.UUID
	// Token is shown to the setup once. Keep it out of every message.
	Token string
	// Created is false when the runner of the host existed and only its token changed.
	Created bool
}

// RunnerConnection is what the server knows about the connection of a runner.
type RunnerConnection struct {
	RunnerID, ConnectionID uuid.UUID
	AgentTypes             []string
	Connected              bool
	// NotReady is the reason a connected runner gives for taking no work, empty when it gives none.
	NotReady string
	// OutsideHours is set while a connected runner takes no work because of its hours.
	OutsideHours bool
}

// Registrar makes the runner of a host, or rotates the token of the one it has, and controls it.
type Registrar interface {
	// HasRunner reports whether the host still points to a runner. A runner deleted in the app
	// leaves the host without one.
	HasRunner(ctx context.Context, hostID uuid.UUID) (bool, error)
	Register(ctx context.Context, hostID uuid.UUID, p RegisterParams) (Registration, error)
	// Enabled reports whether the runner of the host is enabled. It is false without a runner.
	Enabled(ctx context.Context, hostID uuid.UUID) (bool, error)
	// SetEnabled enables or disables the runner of the host and returns what it was. A host
	// without a runner changes nothing and returns false.
	SetEnabled(ctx context.Context, hostID uuid.UUID, enabled bool) (was bool, err error)
	// Connection reports the connection of the runner of the host. It is empty without a runner.
	Connection(ctx context.Context, hostID uuid.UUID) (RunnerConnection, error)
	// LiveRuns counts the runs that are starting or running on the runner of the host.
	LiveRuns(ctx context.Context, hostID uuid.UUID) (int, error)
	// CutOff deletes the runner of the host, ends its connection and takes it from the host.
	// Without a runner it does nothing.
	CutOff(ctx context.Context, hostID uuid.UUID) error
	// RunnerOwnsToken reports whether the hash is the token hash of the runner of the host.
	RunnerOwnsToken(ctx context.Context, hostID uuid.UUID, tokenHash []byte) (bool, error)
	// TaskNumbers returns the number of each task that exists.
	TaskNumbers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error)
	// LoginStarting is called before the first login file is written: from then on the host
	// holds a login.
	LoginStarting(ctx context.Context, hostID uuid.UUID) error
	// LoginSent keeps the version of the store the host was brought to.
	LoginSent(ctx context.Context, hostID uuid.UUID, version int64) error
	// SetLoginPlugins keeps the plugins installed from the list of the store.
	SetLoginPlugins(ctx context.Context, hostID uuid.UUID, plugins []string) error
	// SetHasLogin keeps whether the runner user has a complete login.
	SetHasLogin(ctx context.Context, hostID uuid.UUID, has bool) error
	// LoginRemoved forgets the login of a host whose runner was removed.
	LoginRemoved(ctx context.Context, hostID uuid.UUID) error
}

// HostLogin is the stored login and what one host has of it, when an operation starts.
type HostLogin struct {
	Login form.Login
	// Version is the version of the store the host was last brought to, nil while no login was
	// written there.
	Version *int64
	// Installed are the plugins that were installed on the host from the list of the store.
	Installed []string
}

// Cosign is the pinned download of cosign, which the script and the service check a release with.
type Cosign struct {
	Version string
	// URL and SHA256 by architecture, amd64 and arm64.
	URL, SHA256 map[string]string
}

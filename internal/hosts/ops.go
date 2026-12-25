// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// The steps and what they need live in the package ops, which the program on a host links too.
type (
	// Step is ops.Step.
	Step = ops.Step
	// Session is ops.Session.
	Session = ops.Session
	// Registrar is ops.Registrar.
	Registrar = ops.Registrar
	// Capacity is ops.Capacity.
	Capacity = ops.Capacity
	// Registration is ops.Registration.
	Registration = ops.Registration
	// RegisterParams is ops.RegisterParams.
	RegisterParams = ops.RegisterParams
	// RunnerConnection is what the server knows about the connection of a runner.
	RunnerConnection = ops.RunnerConnection
	// HostLogin is ops.HostLogin.
	HostLogin = ops.HostLogin
	// Cosign is ops.Cosign.
	Cosign = ops.Cosign
)

// Messages the server and the steps share.
const (
	MsgRunActive        = ops.MsgRunActive
	RunnerStaysDisabled = ops.RunnerStaysDisabled
)

// Run is ops.Run.
func Run(ctx context.Context, steps []Step, s *Session, now func() time.Time, report func([]gen.HostStep)) bool {
	return ops.Run(ctx, steps, s, now, report)
}

// Pending is ops.Pending.
func Pending(steps []Step) []gen.HostStep { return ops.Pending(steps) }

// ValidateSetup is ops.ValidateSetup.
func ValidateSetup(s *gen.HostSetup) []gen.FieldError { return ops.ValidateSetup(s) }

// SPDX-License-Identifier: Elastic-2.0

//go:build !linux

package runner

import (
	"log/slog"

	"github.com/google/uuid"
)

// endLeftovers does nothing here. Windows starts no agent, and macOS has no /proc to find the
// processes by their environment: there the process group stays the only limit.
func (r *Runner) endLeftovers(_ *slog.Logger, _ ...uuid.UUID) {}

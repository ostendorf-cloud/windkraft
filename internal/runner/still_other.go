// SPDX-License-Identifier: Elastic-2.0

//go:build !linux

package runner

import (
	"time"

	"github.com/google/uuid"
)

// processorTime is unknown here: there is no /proc. No run is taken to stand still.
func processorTime(uuid.UUID) (time.Duration, bool) { return 0, false }

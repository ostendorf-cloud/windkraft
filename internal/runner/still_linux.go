// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"os"
	"time"

	"github.com/google/uuid"
)

// processorTime is the processor time the processes of a run used so far, without the shared
// services. It is unknown when no process of the run can be read.
func processorTime(runID uuid.UUID) (time.Duration, bool) {
	var sum time.Duration
	found := false
	for _, p := range markedProcesses([]string{runID.String()}, os.Getpid()) {
		if !isSharedService(p.comm) {
			sum, found = sum+p.cpu, true
		}
	}
	return sum, found
}

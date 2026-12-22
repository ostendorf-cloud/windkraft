// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// checkJob is a check that runs.
type checkJob struct {
	cancel context.CancelFunc
	// since and until frame the wait for the API limit of GitHub that runs
	// now. Both are zero while the check does not wait.
	since, until time.Time
	// waited is the sum of the waits that ended.
	waited time.Duration
}

// checkLimit records that a check started to wait until the given time, or with
// the zero time that its wait ended.
func (r *Runner) checkLimit(id uuid.UUID, until time.Time) {
	r.mu.Lock()
	if job := r.checkJobs[id]; job != nil {
		if until.IsZero() {
			job.waited += time.Since(job.since)
			job.since, job.until = time.Time{}, time.Time{}
		} else {
			job.since, job.until = time.Now(), until
		}
	}
	r.mu.Unlock()
	if until.IsZero() {
		r.log.Info("check goes on after the API limit of GitHub", "check_id", id)
		return
	}
	r.log.Info("check waits for the API limit of GitHub", "check_id", id, "until", until.UTC().Format(time.RFC3339))
}

// checkLimits lists the checks that wait for the API limit of GitHub now.
func (r *Runner) checkLimits() []wire.CheckLimit {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []wire.CheckLimit
	for id, job := range r.checkJobs {
		if job.until.IsZero() {
			continue
		}
		waited := job.waited + job.until.Sub(job.since)
		out = append(out, wire.CheckLimit{CheckID: id, Until: job.until.UTC(), WaitedSeconds: int(math.Ceil(waited.Seconds()))})
	}
	return out
}

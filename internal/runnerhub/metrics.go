// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// runnerSampleInterval is how often a sample of a runner goes into the
// database. The latest sample in memory is replaced with every heartbeat.
const runnerSampleInterval = time.Minute

// RunnerMetrics is the latest sample of the host of a connected runner.
type RunnerMetrics struct {
	RunnerID uuid.UUID
	// Name is the name of the runner at the time it connected.
	Name string
	// At is when the hub took the sample.
	At     time.Time
	Sample usagestore.Sample
}

// RunnerMetrics returns the latest sample of a connected runner. A runner that
// is not connected, or has not sent metrics yet, has none.
func (h *Hub) RunnerMetrics(id uuid.UUID) (RunnerMetrics, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.metrics[id]
	return m, ok
}

// AllRunnerMetrics returns the latest sample of every connected runner that
// has one.
func (h *Hub) AllRunnerMetrics() []RunnerMetrics {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]RunnerMetrics, 0, len(h.metrics))
	for _, m := range h.metrics {
		out = append(out, m)
	}
	return out
}

// refusedCount is the number of runs a runner refused since the process began.
type refusedCount struct {
	name string
	n    float64
}

// countRefused counts an accepted refused frame of a runner.
func (h *Hub) countRefused(id uuid.UUID, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.refused == nil {
		h.refused = map[uuid.UUID]refusedCount{}
	}
	c := h.refused[id]
	c.name = name
	c.n++
	h.refused[id] = c
}

// refusedCounts returns the counts of refused runs, by runner name. Runners of
// one name add up.
func (h *Hub) refusedCounts() map[string]float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]float64, len(h.refused))
	for _, c := range h.refused {
		out[c.name] += c.n
	}
	return out
}

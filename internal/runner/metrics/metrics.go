// SPDX-License-Identifier: Elastic-2.0

// Package metrics takes a sample of the host of the runner: CPU, memory, the
// disk of the workspace directory and the uptime of the runner process.
package metrics

import (
	"log/slog"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Sampler takes samples. It is safe for concurrent use.
type Sampler struct {
	root    string
	started time.Time
	log     *slog.Logger

	mu     sync.Mutex
	warned map[string]bool
}

// New returns a sampler for the volume of root. started is the start of the
// runner process.
func New(root string, started time.Time, log *slog.Logger) *Sampler {
	if log == nil {
		log = slog.Default()
	}
	// The first call sets the point CPU is measured from.
	_, _ = cpu.Percent(0, false)
	return &Sampler{root: root, started: started, log: log, warned: map[string]bool{}}
}

// Sample reads the host. A reader that fails leaves its fields out and is
// logged once at debug level. CPU is measured since the previous call, so the
// first sample has no CPU value on some hosts.
func (s *Sampler) Sample() *wire.Metrics {
	m := &wire.Metrics{}
	if p, err := cpu.Percent(0, false); err != nil {
		s.fail("cpu", err)
	} else if len(p) == 1 {
		v := min(max(p[0], 0), 100)
		m.CPUPercent = &v
	}
	if v, err := mem.VirtualMemory(); err != nil {
		s.fail("memory", err)
	} else {
		total := int64(min(v.Total, 1<<62))
		used := int64(min(v.Total-min(v.Available, v.Total), 1<<62))
		m.MemoryTotalBytes, m.MemoryUsedBytes = &total, &used
	}
	if d, err := disk.Usage(s.root); err != nil {
		s.fail("disk", err)
	} else {
		total, used := int64(min(d.Total, 1<<62)), int64(min(d.Used, 1<<62))
		m.DiskTotalBytes, m.DiskUsedBytes = &total, &used
	}
	up := int64(time.Since(s.started) / time.Second)
	m.UptimeSeconds = &up
	return m
}

func (s *Sampler) fail(reader string, err error) {
	s.mu.Lock()
	first := !s.warned[reader]
	s.warned[reader] = true
	s.mu.Unlock()
	if first {
		s.log.Debug("metrics reader failed", "reader", reader, "error", err)
	}
}

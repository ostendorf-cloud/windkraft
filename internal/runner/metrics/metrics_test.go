// SPDX-License-Identifier: Elastic-2.0

package metrics_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/metrics"
)

func TestSample(t *testing.T) {
	s := metrics.New(t.TempDir(), time.Now().Add(-3*time.Second), nil)
	m := s.Sample()
	if m.MemoryTotalBytes == nil || *m.MemoryTotalBytes <= 0 {
		t.Errorf("memory total = %v, want > 0", m.MemoryTotalBytes)
	}
	if m.DiskTotalBytes == nil || *m.DiskTotalBytes <= 0 {
		t.Errorf("disk total = %v, want > 0", m.DiskTotalBytes)
	}
	if m.DiskUsedBytes == nil || *m.DiskUsedBytes > *m.DiskTotalBytes {
		t.Errorf("disk used = %v, want <= total", m.DiskUsedBytes)
	}
	if m.UptimeSeconds == nil || *m.UptimeSeconds < 3 {
		t.Errorf("uptime = %v, want >= 3", m.UptimeSeconds)
	}
	if m.CPUPercent != nil && (*m.CPUPercent < 0 || *m.CPUPercent > 100) {
		t.Errorf("cpu = %v, want 0..100", *m.CPUPercent)
	}
	time.Sleep(1100 * time.Millisecond)
	if up := *s.Sample().UptimeSeconds; up < *m.UptimeSeconds+1 {
		t.Errorf("uptime did not grow: %d after %d", up, *m.UptimeSeconds)
	}
}

func TestSampleMissingDiskLeavesFieldsOut(t *testing.T) {
	m := metrics.New("/this/path/does/not/exist/at/all", time.Now(), nil).Sample()
	if m.DiskTotalBytes != nil || m.DiskUsedBytes != nil {
		t.Errorf("disk fields set for a missing path: %+v", m)
	}
	if m.UptimeSeconds == nil {
		t.Error("uptime missing")
	}
}

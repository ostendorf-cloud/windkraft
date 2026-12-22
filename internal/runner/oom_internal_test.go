// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadOOMKills(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, self, events string
		want               uint64
		ok                 bool
	}{
		{name: "cgroup v2", self: "0::/system.slice/r.service\n", events: "low 0\noom 3\noom_kill 2\noom_group_kill 7\n", want: 2, ok: true},
		{name: "cgroup v1", self: "4:memory:/r\n", events: "oom_kill 2\n"},
		{name: "no events file", self: "0::/system.slice/r.service\n"},
		{name: "no counter", self: "0::/system.slice/r.service\n", events: "low 0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			self := filepath.Join(dir, "cgroup")
			if err := os.WriteFile(self, []byte(tt.self), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.events != "" {
				group := filepath.Join(dir, "system.slice", "r.service")
				if err := os.MkdirAll(group, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(group, "memory.events"), []byte(tt.events), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, ok := readOOMKills(self, dir); got != tt.want || ok != tt.ok {
				t.Errorf("readOOMKills = %d, %v, want %d, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

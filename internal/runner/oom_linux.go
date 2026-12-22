// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// oomKills is how many processes the kernel killed for lack of memory in the control group of the
// runner and below it. It is false when the count cannot be read: no cgroup v2, or no memory
// controller.
func oomKills() (uint64, bool) { return readOOMKills("/proc/self/cgroup", "/sys/fs/cgroup") }

// readOOMKills reads oom_kill of memory.events in the group that the file self names below root.
func readOOMKills(self, root string) (uint64, bool) {
	data, err := os.ReadFile(self) //nolint:gosec // a fixed path, or one of a test
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		group, ok := strings.CutPrefix(line, "0::")
		if !ok {
			continue // a hierarchy of cgroup v1
		}
		events, err := os.ReadFile(filepath.Join(root, filepath.Clean("/"+group), "memory.events")) //nolint:gosec // the group of this process
		if err != nil {
			return 0, false
		}
		for event := range strings.SplitSeq(string(events), "\n") {
			if v, ok := strings.CutPrefix(event, "oom_kill "); ok {
				n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
				return n, err == nil
			}
		}
	}
	return 0, false
}

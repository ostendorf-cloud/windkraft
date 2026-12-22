// SPDX-License-Identifier: Elastic-2.0

//go:build !linux

package runner

// oomKills cannot be read here, so the runner says nothing about memory.
func oomKills() (uint64, bool) { return 0, false }

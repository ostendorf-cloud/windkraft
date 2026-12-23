// SPDX-License-Identifier: Elastic-2.0

package boundary

// No agent starts on Windows, so there is no process group to end.
func terminateGroup(int) {}

func killGroup(int) {}

// SPDX-License-Identifier: Elastic-2.0

package main

import "os/exec"

// newSession does nothing: Windows has no session to leave, and the runner starts no agent there.
func newSession(*exec.Cmd) {}

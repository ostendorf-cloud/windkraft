// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package setup

// SetReleaseBase makes the setup download the runner from another HTTPS address and returns a
// function that restores the one before. check:host-setup offers the runner of its own tree this way.
// No released program is built with the tag, so none has this function. Call it before a server
// builds or runs a setup.
func SetReleaseBase(base string) (restore func()) {
	before := releaseBase
	releaseBase = base
	return func() { releaseBase = before }
}

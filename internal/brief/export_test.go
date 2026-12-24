// SPDX-License-Identifier: Elastic-2.0

package brief

// LowerTurnLimit sets the limit of the whole input of a turn and returns the
// function that restores it.
func LowerTurnLimit(n int) (restore func()) {
	old := turnLimit
	turnLimit = n
	return func() { turnLimit = old }
}

// SPDX-License-Identifier: Elastic-2.0

package accounts

// Windows has no managed host service. The runner mutex covers preparation.
func lockAccount(string) (func(), error) {
	return func() {}, nil
}

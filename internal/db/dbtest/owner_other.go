// SPDX-License-Identifier: Elastic-2.0

//go:build !unix

package dbtest

import "io/fs"

// ownedBy is false where the owner cannot be read, so no leftover is removed.
func ownedBy(fs.FileInfo, int) bool {
	return false
}

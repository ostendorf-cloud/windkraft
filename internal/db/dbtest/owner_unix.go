// SPDX-License-Identifier: Elastic-2.0

//go:build unix

package dbtest

import (
	"io/fs"
	"syscall"
)

// ownedBy says whether the file belongs to the user uid. A file whose owner
// cannot be read does not.
func ownedBy(info fs.FileInfo, uid int) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == uid
}

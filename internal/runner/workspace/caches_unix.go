// SPDX-License-Identifier: Elastic-2.0

//go:build unix

package workspace

import (
	"os"
	"syscall"
)

const cacheDirFlags = os.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NONBLOCK

// SPDX-License-Identifier: Elastic-2.0

//go:build !unix

package workspace

import "os"

const cacheDirFlags = os.O_RDONLY

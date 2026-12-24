// SPDX-License-Identifier: Elastic-2.0

package host

import "time"

// CodeModeHostText is the problem text for a folder, for a test with folders
// that it cannot create.
var CodeModeHostText = codeModeHostText

func init() { miseRetryPause = time.Millisecond }

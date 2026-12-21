// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// sharedServices are the programs that several runs share. The first run that needs one starts
// it, so it carries the marker of that run, and ending it could break another run. They are
// never signaled. The list is a constant on purpose: a setting would be a new interface.
var sharedServices = []string{"gpg-agent", "keyboxd", "dirmngr", "scdaemon", "ssh-agent"}

// isSharedService tells whether a process of this name is kept alive.
func isSharedService(comm string) bool { return slices.Contains(sharedServices, comm) }

// markerMatch returns the ID of the run whose marker the environment holds. It matches an entry
// that is exactly WK_RUN_ID=<id>, never a prefix and never a substring. The environment is the
// content of /proc/<pid>/environ: entries separated by NUL.
func markerMatch(environ []byte, runIDs []string) (string, bool) {
	prefix := []byte(agent.EnvRunMarker + "=")
	for entry := range bytes.SplitSeq(environ, []byte{0}) {
		value, ok := bytes.CutPrefix(entry, prefix)
		if !ok {
			continue
		}
		for _, id := range runIDs {
			if string(value) == id {
				return id, true
			}
		}
	}
	return "", false
}

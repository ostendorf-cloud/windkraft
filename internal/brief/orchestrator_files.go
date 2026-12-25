// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// maxFileName cuts the name of a file in a line, in bytes.
const maxFileName = 100

// Why the content of a file is gone.
const (
	FileDeleted = "deleted"
	FileExpired = "expired"
)

// File is one file of a message, as the brief names it.
type File struct {
	ID        uuid.UUID
	Name      string
	MediaType string
	Size      int64
	// Removed is FileDeleted or FileExpired when the content is gone.
	Removed string
}

var removedText = map[string]string{
	FileDeleted: ", removed: a person deleted it",
	FileExpired: ", removed: its 90 days ended",
}

// fileLine is the line of one file. byPath says that it lies in the directory of
// the agent.
func fileLine(f File, byPath bool) string {
	ref := f.ID.String()
	if byPath && f.Removed == "" {
		ref = wire.FilePath(f.ID, f.MediaType)
	}
	return fmt.Sprintf("- file %s: %s, %s, %d bytes%s", ref,
		cutBytes(data(oneLine(f.Name)), maxFileName), data(oneLine(f.MediaType)), f.Size, removedText[f.Removed])
}

func fileLines(files []File, byPath bool) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(fileLine(f, byPath) + "\n")
	}
	return b.String()
}

// fileRoom is the most the lines of files can take. The fit of the new input
// counts it, not the lines as they are: a turn that is built again, also after
// a file was removed or on another runner, then takes the same messages.
func fileRoom(files []File) int {
	n := 0
	for _, f := range files {
		f.Removed = ""
		n += len(fileLine(f, true)) + len(removedText[FileDeleted]) + 1
	}
	return n
}

// The ways a turn opens a file.
const (
	readFiles    = "Open a file with `curl -sS -H \"Authorization: Bearer $WINDKRAFT_TOKEN\" -o <path> \"$WINDKRAFT_SERVER_URL/v1/orchestrator/files/<ID>\"`."
	noFiles      = "This turn cannot open %s: this runner gives you no token to read windkraft. Tell the person so when it matters, and do not guess what a file holds."
	localFiles   = "A file of a new message lies under the path its line names, in your working directory. A path that is missing was removed by a person meanwhile. When a file does not open, say so in your message and do not guess what it holds."
	sessionFiles = "Save a file with `windkraft messages file <ID> --to <path>` (tool `message_file`)."
)

// fileHelp says how a turn of the built-in orchestrator opens the files of its
// brief. It is empty when the brief names none.
func fileHelp(in OrchestratorInput, readAccess bool) string {
	fresh, past := false, false
	for _, i := range in.Input {
		fresh = fresh || len(i.Files) > 0
	}
	for _, m := range in.Recent {
		past = past || len(m.Files) > 0
	}
	switch {
	case !fresh && !past:
		return ""
	case in.LocalFiles && readAccess:
		return localFiles + " " + readFiles
	case in.LocalFiles:
		return localFiles + " " + fmt.Sprintf(noFiles, "the files of earlier messages")
	case readAccess:
		return readFiles
	}
	return fmt.Sprintf(noFiles, "the files")
}

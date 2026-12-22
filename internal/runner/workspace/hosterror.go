// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"errors"
	"strings"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// hostTexts are the texts of git and mise that show an error of the host, per
// cause. It is the one place that knows them. git runs with LC_ALL=C.
var hostTexts = []struct {
	cause gen.RunnerNotReadyCause
	texts []string
}{
	// The host key comes first: ssh prints more lines after it.
	{gen.HostKey, []string{"Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED"}},
	{gen.Login, []string{
		"Authentication failed", "could not read Username", "could not read Password", "terminal prompts disabled",
		"Permission denied (publickey",
	}},
	{gen.Network, []string{
		"Could not resolve host", "Could not resolve hostname", "Failed to connect to", "Connection refused",
		"Connection timed out", "Network is unreachable", "No route to host",
	}},
	{gen.Disk, []string{
		"ENOSPC", "EDQUOT", "EROFS", "No space left on device", "Disk quota exceeded", "Read-only file system",
		"Input/output error",
	}},
}

// HostCause returns why an error is one of the host, or "" for an error of the
// task: the disk errors of a file call and the known texts in the error output
// of git.
func HostCause(err error) gen.RunnerNotReadyCause {
	for _, errno := range []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EIO} {
		if errors.Is(err, errno) {
			return gen.Disk
		}
	}
	var failed *gitError
	if errors.As(err, &failed) {
		return HostCauseOfText(failed.stderr)
	}
	return ""
}

// HostCauseOfText returns why the error output of git or mise shows an error of
// the host, or "". Lines that start with "remote:" are not read: the
// repository can write them.
func HostCauseOfText(stderr string) gen.RunnerNotReadyCause {
	var own strings.Builder
	for line := range strings.FieldsFuncSeq(stderr, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if !strings.HasPrefix(strings.TrimSpace(line), "remote:") {
			own.WriteString(line + "\n")
		}
	}
	text := own.String()
	for _, group := range hostTexts {
		for _, known := range group.texts {
			if strings.Contains(text, known) {
				return group.cause
			}
		}
	}
	return ""
}

// errNoAnswer marks a git call in which git gave no answer: it could not
// start, its context ended or a signal ended it.
var errNoAnswer = errors.New("git gave no answer")

// noAnswer adds the mark to an error and keeps its text.
type noAnswer struct{ error }

func (e noAnswer) Unwrap() []error { return []error{errNoAnswer, e.error} }

// NoAnswer reports whether git gave no answer, so the error says nothing about
// the repository or the host.
func NoAnswer(err error) bool { return errors.Is(err, errNoAnswer) }

// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestHostCauseOfText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, stderr string
		want         gen.RunnerNotReadyCause
	}{
		{"rejected login", "remote: Invalid username or password.\nfatal: Authentication failed for 'https://github.com/a/b.git/'", gen.Login},
		{"no credential helper", "fatal: could not read Username for 'https://github.com': terminal prompts disabled", gen.Login},
		{"no password", "fatal: could not read Password for 'https://x@github.com': terminal prompts disabled", gen.Login},
		{"ssh key", "git@github.com: Permission denied (publickey).\r\nfatal: Could not read from remote repository.", gen.Login},
		{"unknown host key", "No ED25519 host key is known for github.com and you have requested strict checking.\r\nHost key verification failed.\r\nfatal: Could not read from remote repository.", gen.HostKey},
		{"changed host key", "@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\nOffending key in known_hosts", gen.HostKey},
		{"dns over https", "fatal: unable to access 'https://github.com/a/b.git/': Could not resolve host: github.com", gen.Network},
		{"dns over ssh", "ssh: Could not resolve hostname github.com: Name or service not known\nfatal: Could not read from remote repository.", gen.Network},
		{"refused", "ssh: connect to host github.com port 22: Connection refused", gen.Network},
		{"no connect", "fatal: unable to access 'https://github.com/a/b.git/': Failed to connect to github.com port 443 after 75000 ms: Couldn't connect to server", gen.Network},
		{"timed out connect", "ssh: connect to host github.com port 22: Connection timed out", gen.Network},
		{"unreachable", "ssh: connect to host github.com port 22: Network is unreachable", gen.Network},
		{"no route", "ssh: connect to host github.com port 22: No route to host", gen.Network},
		{"full disk", "fatal: write error: No space left on device", gen.Disk},
		{"quota", "error: unable to write file: Disk quota exceeded", gen.Disk},
		{"read only", "mise ERROR Read-only file system (os error 30)", gen.Disk},
		{"missing repository", "remote: Repository not found.\nfatal: repository 'https://github.com/a/b.git/' not found", ""},
		{"forbidden", "remote: Permission to a/b.git denied to c.\nfatal: unable to access 'https://github.com/a/b.git/': The requested URL returned error: 403", ""},
		{"server error", "fatal: unable to access 'https://github.com/a/b.git/': The requested URL returned error: 503", ""},
		{"timeout", "error: RPC failed; curl 28 Operation too slow. Less than 1000 bytes/sec transferred the last 60 seconds", ""},
		{"a remote line", "remote: Authentication failed, No space left on device\n! [remote rejected] main -> main (pre-receive hook declined)", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := workspace.HostCauseOfText(tt.stderr); got != tt.want {
				t.Errorf("cause = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHostCauseOfAFileCall(t *testing.T) {
	t.Parallel()
	for _, errno := range []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EIO} {
		err := fmt.Errorf("create run directory: %w", &fs.PathError{Op: "mkdir", Path: "x", Err: errno})
		if got := workspace.HostCause(err); got != gen.Disk {
			t.Errorf("%v: cause = %q", errno, got)
		}
	}
	for _, err := range []error{nil, fs.ErrNotExist, syscall.EACCES, errors.New("Connection refused")} {
		if got := workspace.HostCause(err); got != "" {
			t.Errorf("%v: cause = %q, want none", err, got)
		}
	}
}

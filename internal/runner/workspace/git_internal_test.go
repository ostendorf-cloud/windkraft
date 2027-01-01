// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"errors"
	"strings"
	"testing"
)

func TestSafeGitArg(t *testing.T) {
	t.Parallel()
	tests := []struct {
		arg string
		ok  bool
	}{
		{"fetch", true},
		{"--quiet", true},
		{"--", true},
		{"-b", true},
		{"windkraft/12", true},
		{"refs/remotes/origin/main", true},
		{"git@github.com:example/shop.git", true},
		{"--upload-pack=touch x", false},
		{"-c", false},
		{"--exec=x", false},
		{"--force-with-lease=refs/heads/windkraft/12:0123456789012345678901234567890123456789", true},
		{"--force-with-lease=refs/heads/windkraft/12", false},
		{"--force-with-lease=refs/heads/windkraft/12:main", false},
		{"--gpg-sign=x", false},
		{"--exec", false},
		{"a\nb", false},
		{"a\x00b", false},
	}
	for _, tt := range tests {
		if got := safeGitArg(tt.arg); got != tt.ok {
			t.Errorf("safeGitArg(%q) = %v, want %v", tt.arg, got, tt.ok)
		}
	}
}

func TestGitCutsAtCharacters(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("a", 999)
	got := (&gitError{name: "fetch", err: errors.New("failure"), stderr: prefix + "🌍"}).Error()
	if got != "git fetch: failure: "+prefix+"..." {
		t.Errorf("got %q", got)
	}
}

func TestGitHashSizes(t *testing.T) {
	t.Parallel()
	for _, n := range []int{39, 40, 41, 63, 64, 65} {
		id := strings.Repeat("a", n)
		if gitHash(id) != (n >= 40 && n <= 64) || gitHash("A"+id[1:]) || gitHash("g"+id[1:]) {
			t.Errorf("unexpected Git hash validation for length %d", n)
		}
	}
}

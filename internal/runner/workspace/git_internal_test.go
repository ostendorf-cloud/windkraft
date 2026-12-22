// SPDX-License-Identifier: Elastic-2.0

package workspace

import "testing"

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

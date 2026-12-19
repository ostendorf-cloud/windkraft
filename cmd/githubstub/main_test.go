// SPDX-License-Identifier: Elastic-2.0

package main

import "testing"

func TestVersionNeedsNoConfiguration(t *testing.T) {
	t.Parallel()

	for _, arg := range []string{"version", "--version"} {
		if got := run([]string{arg}); got != 0 {
			t.Errorf("run(%s) = %d, want 0", arg, got)
		}
	}
	if got := versionLine(); got != "githubstub dev (unknown)" {
		t.Errorf("versionLine() = %q", got)
	}
}

func TestCheckRedirectURI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		uri string
		ok  bool
	}{
		{"http://localhost:8080/cb", true},
		{"http://127.0.0.1:8080/cb", true},
		{"http://[::1]:8080/cb", true},
		{"http://api:8080/cb", true},
		{"http://123/cb", false},
		{"http://localhost.evil/cb", false},
		{"https://api.example.com/cb", false},
		{"", false},
		{"nonsense", false},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			t.Parallel()
			if err := checkRedirectURI(tt.uri); (err == nil) != tt.ok {
				t.Errorf("checkRedirectURI(%q) = %v, want ok = %v", tt.uri, err, tt.ok)
			}
		})
	}
}

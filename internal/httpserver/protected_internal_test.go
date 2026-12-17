// SPDX-License-Identifier: Elastic-2.0

package httpserver

import "testing"

func TestProtectedHandlesPatternsWithoutAMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"GET /v1/me", "/v1/me", true},
		{"/v1/me", "/v1/me", true},
		{"/v1/runs/{id}/terminal", "/v1/runs/x/terminal", true},
		{"GET /healthz", "/healthz", false},
		{"/healthz", "/healthz", false},
		{"unmatched", "/v1/anything", true},
		{"unmatched", "/other", false},
	}
	for _, tt := range tests {
		if got := protected(tt.pattern, tt.path); got != tt.want {
			t.Errorf("protected(%q, %q) = %v, want %v", tt.pattern, tt.path, got, tt.want)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package httpserver

import "testing"

func TestProtectedHandlesPatternsWithoutAMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"GET /api/v1/me", "/api/v1/me", true},
		{"/api/v1/me", "/api/v1/me", true},
		{"/api/v1/runs/{id}/terminal", "/api/v1/runs/x/terminal", true},
		{"GET /healthz", "/healthz", false},
		{"/healthz", "/healthz", false},
		{"unmatched", "/api/v1/anything", true},
		{"unmatched", "/other", false},
	}
	for _, tt := range tests {
		if got := protected(tt.pattern, tt.path); got != tt.want {
			t.Errorf("protected(%q, %q) = %v, want %v", tt.pattern, tt.path, got, tt.want)
		}
	}
}

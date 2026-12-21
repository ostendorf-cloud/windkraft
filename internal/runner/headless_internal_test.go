// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

func TestUsageSince(t *testing.T) {
	t.Parallel()
	total := usage.Event{InputTokens: 200, OutputTokens: 30, CacheReadTokens: 100, CacheCreationTokens: 4}
	prior := &workspace.UsageTotal{AgentSession: "t1", InputTokens: 120, OutputTokens: 20, CacheReadTokens: 60, CacheCreationTokens: 4}
	tests := []struct {
		name    string
		thread  string
		resumed bool
		prior   *workspace.UsageTotal
		want    usage.Event
		known   bool
	}{
		{"a fresh session counts in full", "t1", false, nil, total, true},
		{"a fresh session ignores totals of another thread", "t1", false, &workspace.UsageTotal{AgentSession: "t0", InputTokens: 999}, total, true},
		{"a resumed session reports the difference", "t1", true, prior, usage.Event{InputTokens: 80, OutputTokens: 10, CacheReadTokens: 40}, true},
		{"a total below the kept one is a new start", "t1", true, &workspace.UsageTotal{AgentSession: "t1", InputTokens: 500}, total, true},
		{"a resumed session without kept totals reports nothing", "t1", true, nil, usage.Event{}, false},
		{"kept totals of another thread are no base", "t1", true, &workspace.UsageTotal{AgentSession: "t9", InputTokens: 1}, usage.Event{}, false},
		{"nothing new", "t1", true, &workspace.UsageTotal{AgentSession: "t1", InputTokens: 200, OutputTokens: 30, CacheReadTokens: 100, CacheCreationTokens: 4}, usage.Event{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, known := usageSince(total, tt.thread, tt.resumed, tt.prior)
			if known != tt.known || (known && (got.InputTokens != tt.want.InputTokens || got.OutputTokens != tt.want.OutputTokens ||
				got.CacheReadTokens != tt.want.CacheReadTokens || got.CacheCreationTokens != tt.want.CacheCreationTokens)) {
				t.Fatalf("got %+v %v, want %+v %v", got, known, tt.want, tt.known)
			}
		})
	}
}

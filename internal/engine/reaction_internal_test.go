// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"testing"
	"time"
)

// Each thing that shows the session is there starts the 30 minutes again.
func TestNoCall(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	for _, c := range []struct {
		name                string
		start, server       int
		lastCall, tokenMade int // 0: there is none.
		want                bool
	}{
		{"everything is old", 90, 90, 90, 90, true},
		{"never called", 30, 90, 0, 90, true},
		{"the item just began to wait", 29, 90, 90, 90, false},
		{"a call", 90, 90, 29, 90, false},
		{"a new token without a call", 90, 90, 0, 29, false},
		{"the server just started", 90, 29, 90, 90, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			at := func(minutes int) *time.Time {
				if minutes == 0 {
					return nil
				}
				v := ago(minutes)
				return &v
			}
			if got := noCall(now, ago(c.start), ago(c.server), at(c.lastCall), at(c.tokenMade)); got != c.want {
				t.Errorf("noCall = %v, want %v", got, c.want)
			}
		})
	}
}

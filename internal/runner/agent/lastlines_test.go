// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestLastLines(t *testing.T) {
	t.Parallel()
	raw := "\x1b]0;title\x07first\r\n\x1b[1msecond\x1b[22m\r\n\r\n\x1b[2Gthird\x1b[10Gword\r\n\x1b[5;1Hfourth\x1b[6;1Hfifth\r\n"
	for n, want := range map[int]string{
		2:  "fourth\nfifth",
		10: "first\nsecond\n third word\nfourth\nfifth",
	} {
		if got := agent.LastLines([]byte(raw), n); got != want {
			t.Errorf("%d lines: %q, want %q", n, got, want)
		}
	}
}

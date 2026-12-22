// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestAFailedRunNamesALackOfMemory(t *testing.T) {
	const reason = "the kernel killed a process of this runner for lack of memory while the run was active"
	tests := []struct {
		name     string
		brief    string
		stop     bool
		grows    bool
		readable bool
		want     bool
	}{
		{name: "failed run", brief: "mode=exit1\n", grows: true, readable: true, want: true},
		{name: "no kill during the run", brief: "mode=exit1\n", readable: true},
		{name: "unreadable counter", brief: "mode=exit1\n", grows: true},
		{name: "valid result", brief: "mode=ok\n", grows: true, readable: true},
		{name: "stopped run", brief: "mode=hang\n", stop: true, grows: true, readable: true},
		{name: "usage limit", brief: "mode=usage\n", grows: true, readable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reads atomic.Uint64
			g := newRig(t, func(o *runner.Options) {
				o.OOMKills = func() (uint64, bool) {
					n := reads.Add(1)
					if !tt.grows {
						n = 1
					}
					return n, tt.readable
				}
			})
			start := newStart(tt.brief)
			g.start()
			g.srv.send(start)
			if tt.stop {
				g.srv.waitFor("output", func() bool { return strings.Contains(string(g.srv.received[start.RunID]), "cwd=") })
				g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
			}
			fin := g.srv.waitFinished(start.RunID, 1)
			if got := fin.Error != nil && strings.Contains(*fin.Error, reason); got != tt.want {
				msg := "<nil>"
				if fin.Error != nil {
					msg = *fin.Error
				}
				t.Errorf("error %q names the memory: %v, want %v", msg, got, tt.want)
			}
		})
	}
}

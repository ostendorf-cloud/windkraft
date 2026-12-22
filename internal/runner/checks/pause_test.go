// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"testing"
	"time"
)

func TestPauses(t *testing.T) {
	t.Parallel()
	const s = time.Second
	c := &Checker{Opts: DefaultOptions()}
	p := c.pauses()
	// An empty step is a failed look.
	for i, step := range []struct {
		seen string
		want time.Duration
	}{
		{"a", 15 * s},
		{"a", 30 * s},
		{"a", 60 * s},
		{"a", 120 * s},
		{"a", 120 * s},
		{"b", 15 * s},
		{"b", 30 * s},
		{"", 15 * s},
		{"b", 15 * s},
	} {
		got := time.Duration(0)
		if step.seen == "" {
			got = p.failed()
		} else {
			got = p.next(step.seen)
		}
		if got != step.want {
			t.Errorf("step %d: pause %s, want %s", i, got, step.want)
		}
	}
}

func TestPausesWithoutAMaximum(t *testing.T) {
	t.Parallel()
	p := (&Checker{Opts: Options{Poll: time.Second}}).pauses()
	for range 3 {
		if got := p.next("a"); got != time.Second {
			t.Fatalf("pause %s", got)
		}
	}
}

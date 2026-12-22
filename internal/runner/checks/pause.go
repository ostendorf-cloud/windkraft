// SPDX-License-Identifier: Elastic-2.0

package checks

import "time"

// pauses gives the pause between two looks at GitHub. It starts at Poll and
// doubles up to PollMax while a look shows the same as the one before. A PollMax
// of 0 keeps it at Poll.
type pauses struct {
	poll, most, current time.Duration
	last                string
}

func (c *Checker) pauses() *pauses { return &pauses{poll: c.Opts.Poll, most: c.Opts.PollMax} }

// next is the pause after a look that showed seen.
func (p *pauses) next(seen string) time.Duration {
	if p.current > 0 && seen == p.last && p.most > p.poll {
		p.current = min(2*p.current, p.most)
	} else {
		p.current = p.poll
	}
	p.last = seen
	return p.current
}

// failed is the pause after a look that failed.
func (p *pauses) failed() time.Duration {
	p.current = 0
	return p.poll
}

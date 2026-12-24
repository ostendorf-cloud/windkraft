// SPDX-License-Identifier: Elastic-2.0

// Package link keeps the connection of a program on a machine to the server: the growing pause
// between two attempts, and the heartbeat with a ping that notices a server that went silent.
package link

import (
	"context"
	"math/rand/v2"
	"time"
)

// pongTimeout is how long a ping may stay without an answer.
const pongTimeout = 10 * time.Second

// Backoff is the pause between two attempts. It doubles from Min to Max.
type Backoff struct {
	Min, Max time.Duration
	next     time.Duration
}

// Next returns the pause before the next attempt, with jitter.
func (b *Backoff) Next() time.Duration {
	d := max(b.next, b.Min)
	b.next = min(d*2, b.Max)
	return Jitter(d)
}

// Reset starts again at Min, after an attempt that worked.
func (b *Backoff) Reset() { b.next = 0 }

// Jitter returns a duration between half of d and d.
func Jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(rand.Int64N(int64(d/2)+1)) //nolint:gosec // jitter needs no strong randomness
}

// Heartbeat calls beat at every interval and then waits for the answer to a ping. beat bounds its own
// write. Heartbeat returns nil when ctx ends and an error when the server is gone. A ping is answered
// only while somebody reads the connection: while paused returns true no answer is expected. paused
// may be nil.
func Heartbeat(ctx context.Context, interval time.Duration, beat, ping func(context.Context) error, paused func() bool) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		if err := once(ctx, beat, ping, paused); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

func once(ctx context.Context, beat, ping func(context.Context) error, paused func() bool) error {
	if err := beat(ctx); err != nil {
		return err
	}
	if paused != nil && paused() {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, pongTimeout)
	defer cancel()
	err := ping(pctx)
	// The reading may have paused while the ping was on its way.
	if err != nil && paused != nil && paused() {
		return nil
	}
	return err
}

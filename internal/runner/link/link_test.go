// SPDX-License-Identifier: Elastic-2.0

package link

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestBackoffGrowsToItsLimit(t *testing.T) {
	t.Parallel()
	b := Backoff{Min: time.Second, Max: 5 * time.Second}
	for i, want := range []time.Duration{1, 2, 4, 5, 5} {
		want *= time.Second
		if got := b.Next(); got < want/2 || got > want {
			t.Errorf("pause %d = %s, want between %s and %s", i+1, got, want/2, want)
		}
	}
	b.Reset()
	if got := b.Next(); got > time.Second {
		t.Errorf("pause after the reset = %s", got)
	}
}

func TestHeartbeatEndsWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		start := time.Now()
		silent := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		err := Heartbeat(ctx, 15*time.Second, func(context.Context) error { return nil }, silent, nil)
		if took := time.Since(start); err == nil || took != 15*time.Second+pongTimeout {
			t.Errorf("Heartbeat = %v after %s", err, took)
		}
	})
}

func TestHeartbeatGoesOnWhileNobodyReads(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		var paused atomic.Bool
		beats, pings := 0, 0
		beat := func(context.Context) error { beats++; return nil }
		ping := func(ctx context.Context) error {
			pings++
			if pings == 1 {
				// The pause begins while the first ping is on its way.
				paused.Store(true)
			}
			<-ctx.Done()
			return errors.New("no answer")
		}
		go func() { time.Sleep(8 * time.Minute); paused.Store(false) }()
		start := time.Now()
		if err := Heartbeat(ctx, 15*time.Second, beat, ping, paused.Load); err == nil {
			t.Error("a silent server was not noticed after the pause")
		}
		if took := time.Since(start); took < 8*time.Minute || pings != 2 || beats < 30 {
			t.Errorf("ended after %s with %d beats and %d pings", took, beats, pings)
		}
	})
}

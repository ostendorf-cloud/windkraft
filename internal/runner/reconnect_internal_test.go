// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"
)

// attempts is a log handler that keeps the time of each failed connection.
type attempts struct {
	slog.Handler
	seen func()
}

func (a attempts) Enabled(context.Context, slog.Level) bool { return true }
func (a attempts) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "connection to the server ended" {
		a.seen()
	}
	return nil
}

func TestThePauseBetweenConnectionsGrows(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var ends []time.Time
		log := slog.New(attempts{slog.DiscardHandler, func() {
			if ends = append(ends, time.Now()); len(ends) == 9 {
				cancel()
			}
		}})
		// The address has no known scheme, so each attempt fails at once and without a network.
		r := &Runner{log: log, o: Options{ConnectURL: "none://windkraft.example.com", BackoffMin: time.Second, BackoffMax: time.Minute}}
		if err := r.loop(ctx); err != nil {
			t.Fatal(err)
		}
		for i, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
			want *= time.Second
			if got := ends[i+1].Sub(ends[i]); got < want/2 || got > want {
				t.Errorf("pause %d = %s, want between %s and %s", i+1, got, want/2, want)
			}
		}
	})
}

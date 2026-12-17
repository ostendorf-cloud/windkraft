// SPDX-License-Identifier: Elastic-2.0

package events_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/events"
)

func recv(t *testing.T, ch <-chan events.Event) (events.Event, bool) {
	t.Helper()
	select {
	case e, ok := <-ch:
		return e, ok
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
		return events.Event{}, false
	}
}

func TestPublishReachesEverySubscriber(t *testing.T) {
	t.Parallel()
	bus := events.NewMemory()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := bus.Subscribe(ctx), bus.Subscribe(ctx)

	id := uuid.New()
	bus.Publish(events.Event{Kind: events.KindTask, ID: id})
	for _, ch := range []<-chan events.Event{a, b} {
		if e, ok := recv(t, ch); !ok || e.Kind != events.KindTask || e.ID != id {
			t.Errorf("event = %+v, %v", e, ok)
		}
	}
}

func TestSubscriptionClosesWithItsContext(t *testing.T) {
	t.Parallel()
	bus := events.NewMemory()
	ctx, cancel := context.WithCancel(t.Context())
	ch := bus.Subscribe(ctx)
	cancel()
	if _, ok := recv(t, ch); ok {
		t.Error("the channel delivered an event instead of closing")
	}
	// A publish after the close is harmless.
	bus.Publish(events.Event{Kind: events.KindTask})
}

func TestSlowSubscriberGetsOneResync(t *testing.T) {
	t.Parallel()
	bus := events.NewMemory()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := bus.Subscribe(ctx)

	for range 500 {
		bus.Publish(events.Event{Kind: events.KindTask, ID: uuid.New()})
	}
	var resyncs int
	for len(ch) > 0 {
		if e := <-ch; e.Kind == events.KindResync {
			resyncs++
		}
	}
	if resyncs == 0 {
		t.Error("a subscriber that lost events was not told to resync")
	}
	// A subscriber that keeps up sees no resync.
	fast := bus.Subscribe(ctx)
	bus.Publish(events.Event{Kind: events.KindRun})
	if e, _ := recv(t, fast); e.Kind != events.KindRun {
		t.Errorf("event = %+v", e)
	}
}

// SPDX-License-Identifier: Elastic-2.0

// Package events is the bus that tells the web app and the other parts of the
// server that something changed. An event names what changed, not how.
package events

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// Kind is the kind of object that changed.
type Kind string

// The kinds of events. "resync" tells a subscriber that it lost events and
// must reload everything it shows.
const (
	KindTask      Kind = "task"
	KindComment   Kind = "comment"
	KindSession   Kind = "session"
	KindRun       Kind = "run"
	KindRunner    Kind = "runner"
	KindHost      Kind = "host"
	KindScheduler Kind = "scheduler"
	KindInbox     Kind = "inbox"
	KindWorkflow  Kind = "workflow"
	KindProject   Kind = "project"
	KindIncoming  Kind = "incoming"
	// KindOrchestrator: the settings or the log of the orchestrator changed.
	KindOrchestrator Kind = "orchestrator"
	// KindUsageReview: a usage review changed.
	KindUsageReview Kind = "usage_review"
	KindResync      Kind = "resync"
)

// Event says that an object changed.
type Event struct {
	Kind      Kind
	ID        uuid.UUID
	TaskID    *uuid.UUID
	ProjectID *uuid.UUID
	// UserID names the only person who may get the event. Nil is everyone.
	UserID *uuid.UUID
}

// Bus delivers events to subscribers.
type Bus interface {
	// Publish hands the event to every subscriber. It never blocks.
	Publish(Event)
	// Subscribe returns a channel that is closed when ctx ends. A slow
	// subscriber loses events and gets one Event with Kind "resync".
	Subscribe(ctx context.Context) <-chan Event
}

// subscriberBuffer is how many events a slow subscriber may lag behind.
const subscriberBuffer = 64

// Memory is a bus inside one process.
type Memory struct {
	mu   sync.Mutex
	subs map[*subscriber]struct{}
}

type subscriber struct {
	ch chan Event
	// lost is set when an event was dropped and no resync is queued yet.
	lost bool
}

// NewMemory returns an empty bus.
func NewMemory() *Memory {
	return &Memory{subs: map[*subscriber]struct{}{}}
}

// Publish hands the event to every subscriber without waiting. A subscriber
// whose buffer is full loses the event and is told once to resync.
func (m *Memory) Publish(e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for s := range m.subs {
		if s.lost {
			// Try to deliver the resync that tells it about the loss.
			select {
			case s.ch <- Event{Kind: KindResync}:
				s.lost = false
			default:
			}
			continue
		}
		select {
		case s.ch <- e:
		default:
			s.lost = true
			// Make room for the resync by dropping the oldest event.
			select {
			case <-s.ch:
			default:
			}
			select {
			case s.ch <- Event{Kind: KindResync}:
				s.lost = false
			default:
			}
		}
	}
}

// Subscribe returns the channel of a new subscriber. It is closed when ctx ends.
func (m *Memory) Subscribe(ctx context.Context) <-chan Event {
	s := &subscriber{ch: make(chan Event, subscriberBuffer)}
	m.mu.Lock()
	m.subs[s] = struct{}{}
	m.mu.Unlock()

	go func() {
		<-ctx.Done()
		m.mu.Lock()
		delete(m.subs, s)
		close(s.ch)
		m.mu.Unlock()
	}()
	return s.ch
}

// Discard is a bus that drops every event, for tests and for code that does
// not care.
type Discard struct{}

// Publish drops the event.
func (Discard) Publish(Event) {}

// Subscribe returns a channel that closes when ctx ends and carries nothing.
func (Discard) Subscribe(ctx context.Context) <-chan Event {
	ch := make(chan Event)
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch
}

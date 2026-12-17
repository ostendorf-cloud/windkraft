// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"sync"
	"time"
)

// maxLimiterKeys bounds the memory of a Limiter. When it is reached, the
// windows that ended are dropped first.
const maxLimiterKeys = 10000

// Limiter allows a number of requests per key in a fixed window. It lives in
// memory: with several server processes each has its own counters.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]*window
}

type window struct {
	start time.Time
	count int
}

// NewLimiter returns a Limiter that allows limit requests per key in window.
// now is the clock, time.Now when nil.
func NewLimiter(limit int, windowSize time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{limit: limit, window: windowSize, now: now, entries: map[string]*window{}}
}

// Allow counts a request of key. When the key is over its limit it returns
// false and the time until its window ends.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	w, ok := l.entries[key]
	if !ok || !now.Before(w.start.Add(l.window)) {
		if !ok && len(l.entries) >= maxLimiterKeys {
			l.sweep(now)
		}
		w = &window{start: now}
		l.entries[key] = w
	}
	w.count++
	if w.count > l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	return true, 0
}

// sweep drops the windows that ended. When none ended, it drops all: a flood
// of new keys must not grow the memory without bound.
func (l *Limiter) sweep(now time.Time) {
	for k, w := range l.entries {
		if !now.Before(w.start.Add(l.window)) {
			delete(l.entries, k)
		}
	}
	if len(l.entries) >= maxLimiterKeys {
		clear(l.entries)
	}
}

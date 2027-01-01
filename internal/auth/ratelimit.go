// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"container/list"
	"strconv"
	"sync"
	"time"
)

// RetryAfter returns the first whole second beyond the wait, at least one.
func RetryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(wait/time.Second)+1))
}

// maxLimiterKeys bounds the memory of a Limiter. When it is reached, the
// windows that ended go first and then the oldest ones.
const maxLimiterKeys = 10000

// Limiter allows a number of requests per key in a fixed window. It lives in
// memory: with several server processes each has its own counters.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]*list.Element
	// order holds the windows from the oldest to the newest start.
	order *list.List
}

type window struct {
	key   string
	start time.Time
	count int
}

// NewLimiter returns a Limiter that allows limit requests per key in window.
// now is the clock, time.Now when nil.
func NewLimiter(limit int, windowSize time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{limit: limit, window: windowSize, now: now, entries: map[string]*list.Element{}, order: list.New()}
}

// Allow counts a request of key. When the key is over its limit it returns
// false and the time until its window ends.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	var w *window
	if el, ok := l.entries[key]; ok {
		w = el.Value.(*window) //nolint:forcetypeassert,errcheck // The list holds windows only.
		if now.Before(w.start.Add(l.window)) {
			w.count++
			return l.verdict(w, now)
		}
		// The window ended: the key starts a new one at the back.
		l.order.Remove(el)
		delete(l.entries, key)
	}
	for len(l.entries) >= maxLimiterKeys {
		oldest := l.order.Front()
		delete(l.entries, oldest.Value.(*window).key) //nolint:forcetypeassert,errcheck // The list holds windows only.
		l.order.Remove(oldest)
	}
	w = &window{key: key, start: now, count: 1}
	l.entries[key] = l.order.PushBack(w)
	return l.verdict(w, now)
}

// Over reports whether a key is over its limit now, without counting a
// request. It returns the time until its window ends.
func (l *Limiter) Over(key string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	el, ok := l.entries[key]
	if !ok {
		return false, 0
	}
	w := el.Value.(*window) //nolint:forcetypeassert,errcheck // The list holds windows only.
	if !now.Before(w.start.Add(l.window)) || w.count <= l.limit {
		return false, 0
	}
	return true, w.start.Add(l.window).Sub(now)
}

func (l *Limiter) verdict(w *window, now time.Time) (bool, time.Duration) {
	if w.count > l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	return true, 0
}

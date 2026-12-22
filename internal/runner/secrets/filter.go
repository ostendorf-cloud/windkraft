// SPDX-License-Identifier: Elastic-2.0

package secrets

import (
	"cmp"
	"slices"
)

const (
	// MaxHeld is the most bytes a Filter holds back.
	MaxHeld = 16 << 10
	// ShortEnd is the length under which a held end can be released after silence.
	ShortEnd = 8
)

// Filter replaces the secrets of a stream that arrives in pieces. It holds back
// an end that can be the start of a secret. It is not safe for concurrent use.
type Filter struct {
	set *Set
	// buf holds the bytes that are not given out yet, after done bytes that
	// are given out already and may still be the start of a secret.
	buf  []byte
	done int
	// tail is the length of the end that can still be a secret, counted from its
	// start, the released bytes included.
	tail int
	// marked is where the last secret ends that has its marker already. A secret
	// that still grows after its start was released gets no second one.
	marked int
}

// Filter returns a new filter of the set.
func (s *Set) Filter() *Filter { return &Filter{set: s} }

// Held is the number of bytes the filter holds back.
func (f *Filter) Held() int { return len(f.buf) - f.done }

// Releasable reports whether Release would give something out: a held end that
// is short, counted from where the possible secret starts.
func (f *Filter) Releasable() bool { return f.Held() > 0 && f.tail < ShortEnd }

// Write takes the next piece and returns what can be given out, with the
// secrets replaced in it.
func (f *Filter) Write(p []byte) ([]byte, []Match) {
	f.buf = append(f.buf, p...)
	spans, open := f.set.find(f.buf)
	spans = merge(spans)
	cut := max(f.done, open, 0)
	// A secret is replaced as a whole: the cut never goes through one.
	for _, s := range slices.Backward(spans) {
		if s.start < cut && cut < s.end {
			cut = max(f.done, s.start)
		}
	}
	cut = max(cut, len(f.buf)-MaxHeld)
	return f.emit(spans, cut, open)
}

// Release gives out a short held end, so a prompt still shows. The bytes stay
// known: a secret they start is still replaced from the next piece on. At most
// ShortEnd-1 bytes of one possible secret are ever released, however slowly it
// arrives.
func (f *Filter) Release() []byte {
	if !f.Releasable() {
		return nil
	}
	out := slices.Clone(f.buf[f.done:])
	f.done = len(f.buf)
	return out
}

// Flush gives out everything: the stream ended.
func (f *Filter) Flush() ([]byte, []Match) {
	spans, _ := f.set.find(f.buf)
	out, found := f.emit(merge(spans), len(f.buf), len(f.buf))
	f.buf, f.done, f.tail, f.marked = nil, 0, 0, 0
	return out, found
}

// emit gives out buf[done:cut] and forgets the bytes before both the cut and
// the first position that can still become a secret.
func (f *Filter) emit(spans []span, cut, open int) ([]byte, []Match) {
	var out []byte
	var found []Match
	pos := f.done
	for _, s := range spans {
		if s.end <= pos || s.start >= cut {
			continue
		}
		if s.start > pos {
			out = append(out, f.buf[pos:s.start]...)
		}
		if s.start >= f.marked {
			out = append(out, s.match.Marker()...)
		}
		f.marked = s.end
		found = append(found, s.match)
		pos = s.end
	}
	if pos < cut {
		out = append(out, f.buf[pos:cut]...)
		pos = cut
	}
	f.tail = len(f.buf) - min(open, cut)
	drop := min(pos, max(open, len(f.buf)-MaxHeld))
	f.buf = f.buf[:copy(f.buf, f.buf[drop:])]
	f.done = pos - drop
	f.marked = max(f.marked-drop, 0)
	return out, found
}

// merge joins the spans that overlap. A joined span is named after the best
// source in it.
func merge(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(rank[a.match.Source], rank[b.match.Source]), cmp.Compare(b.end, a.end))
	})
	out := spans[:0]
	for _, s := range spans {
		last := len(out) - 1
		if last < 0 || s.start >= out[last].end {
			out = append(out, s)
			continue
		}
		out[last].end = max(out[last].end, s.end)
		if rank[s.match.Source] < rank[out[last].match.Source] {
			out[last].match = s.match
		}
	}
	return out
}

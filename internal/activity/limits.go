// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Limits reports what was left of each limit of the accounts over time, one
// span for each stretch with a known value. A nil account or window does not
// narrow.
func (s *Store) Limits(ctx context.Context, from, to time.Time, account, window *string, now time.Time) (gen.LimitActivity, error) {
	from, to = from.UTC(), to.UTC()
	switch {
	case !from.Before(to):
		return gen.LimitActivity{}, fmt.Errorf("%w: from is not before to", errInvalid)
	case to.Sub(from) > maxRange:
		return gen.LimitActivity{}, fmt.Errorf("%w: the range is longer than %d days", errInvalid, int(maxRange/(24*time.Hour)))
	}
	end := to
	if now.Before(end) {
		end = now.UTC()
	}
	spans, err := s.quotaSpans(ctx, from, end, account, window)
	if err != nil {
		return gen.LimitActivity{}, err
	}
	return gen.LimitActivity{From: from, To: to, Accounts: limitHistory(spans)}, nil
}

// limitHistory groups spans that are ordered by account, window and time.
func limitHistory(spans []quotaSpan) []gen.AccountLimits {
	out := []gen.AccountLimits{}
	for _, q := range spans {
		if len(out) == 0 || out[len(out)-1].Account != q.account {
			out = append(out, gen.AccountLimits{Account: q.account, Windows: []gen.LimitWindow{}})
		}
		a := &out[len(out)-1]
		if len(a.Windows) == 0 || a.Windows[len(a.Windows)-1].Window != q.window {
			a.Windows = append(a.Windows, gen.LimitWindow{Window: q.window, Spans: []gen.LimitSpan{}})
		}
		w := &a.Windows[len(a.Windows)-1]
		w.Spans = append(w.Spans, gen.LimitSpan{From: q.from, To: q.to, LeftPercent: q.left, ResetsAt: q.resetsAt})
	}
	return out
}

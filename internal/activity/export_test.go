// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"time"
)

// FailedOrRepeated is the runs of a range that the statistics count as failed
// or repeated, each once, with their cost.
func FailedOrRepeated(ctx context.Context, s *Store, from, to time.Time, f Filter) (runs, costMicros int64, err error) {
	cases, err := s.cases(ctx, statisticsQuery{from: from, to: to, filter: f})
	if err != nil {
		return 0, 0, err
	}
	for _, c := range cases {
		if c.kind == caseRun && (c.reason != "" || c.repeat != "") {
			runs++
			costMicros += c.cost
		}
	}
	return runs, costMicros, nil
}

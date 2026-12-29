// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"testing"
	"time"
)

func TestWeeklyThresholds(t *testing.T) {
	t.Parallel()
	end := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	m := comparisons{}
	for _, cause := range []string{"step", "brief", "merge", "missing", "task"} {
		key := comparison{cause: cause, provider: "team/claude"}
		for i := range 10 {
			before, after := int64(20000), int64(30000)
			switch cause {
			case "step":
				after = 40000
			case "brief":
				after = 36384
			case "missing":
				after = int64(i % 2)
			case "task":
				if i == 9 {
					continue
				}
			}
			m.record(end, end.Add(-2*week), key, before, true)
			m.record(end, end.Add(-week), key, after, true)
		}
	}
	got := m.notices(end)
	if len(got) != 4 || got[0].Cause != "step" || got[3].Affected != 5 {
		t.Fatalf("notices %+v", got)
	}
}

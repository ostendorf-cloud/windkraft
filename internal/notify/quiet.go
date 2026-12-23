// SPDX-License-Identifier: Elastic-2.0

package notify

import "time"

// quiet reports whether t is in the quiet hours from the minute of the day
// from up to, and without, the minute to, in the time zone. A range with from
// after to runs over midnight. Only the clock of the zone counts, so a change
// of the clock needs no special case.
func quiet(t time.Time, from, to int, zone *time.Location) bool {
	local := t.In(zone)
	minute := local.Hour()*60 + local.Minute()
	if from <= to {
		return minute >= from && minute < to
	}
	return minute >= from || minute < to
}

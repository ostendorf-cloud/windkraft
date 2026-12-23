// SPDX-License-Identifier: Elastic-2.0

package notify

import (
	"testing"
	"time"
)

func TestQuiet(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	const night, morning = 22 * 60, 7 * 60
	at := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, c := range []struct {
		name     string
		at       string
		from, to int
		zone     *time.Location
		want     bool
	}{
		{"before the start", "2026-12-21T21:59:59+01:00", night, morning, berlin, false},
		{"the start is quiet", "2026-12-21T22:00:00+01:00", night, morning, berlin, true},
		{"after midnight", "2026-12-22T00:00:00+01:00", night, morning, berlin, true},
		{"the last minute", "2026-12-22T06:59:59+01:00", night, morning, berlin, true},
		{"the end is not quiet", "2026-12-22T07:00:00+01:00", night, morning, berlin, false},
		{"a range within a day", "2026-12-21T13:00:00+01:00", 12 * 60, 14 * 60, berlin, true},
		{"after a range within a day", "2026-12-21T14:00:00+01:00", 12 * 60, 14 * 60, berlin, false},
		{"the zone counts", "2026-12-21T22:30:00+01:00", night, morning, newYork, false},
		{"the other zone at night", "2026-12-22T05:00:00+01:00", night, morning, newYork, true},
		// 2027-03-28: Berlin jumps from 2:00 to 3:00.
		{"before the clock goes forward", "2027-03-28T00:59:00Z", 2 * 60, 3 * 60, berlin, false},
		{"after the clock went forward", "2027-03-28T01:00:00Z", 2 * 60, 3 * 60, berlin, false},
		{"the end after the clock went forward", "2027-03-28T05:00:00Z", night, morning, berlin, false},
		{"still quiet after the clock went forward", "2027-03-28T04:59:00Z", night, morning, berlin, true},
		// 2026-10-25: Berlin goes back from 3:00 to 2:00, so 2:30 comes twice.
		{"the first half past two", "2026-10-25T00:30:00Z", 2 * 60, 3 * 60, berlin, true},
		{"the second half past two", "2026-10-25T01:30:00Z", 2 * 60, 3 * 60, berlin, true},
		{"the end after the clock went back", "2026-10-25T06:00:00Z", night, morning, berlin, false},
	} {
		if got := quiet(at(c.at), c.from, c.to, c.zone); got != c.want {
			t.Errorf("%s: quiet(%s, %d, %d, %s) = %v", c.name, c.at, c.from, c.to, c.zone, got)
		}
	}
}

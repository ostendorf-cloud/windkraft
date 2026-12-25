// SPDX-License-Identifier: Elastic-2.0

// Package runnerhours is the rule for the hours in which a runner takes work.
package runnerhours

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// MaxWindows is the most windows the hours of a runner may have.
const MaxWindows = 20

// maxClosed is how far ClosedUntil looks for the next open minute. A week is
// the longest gap. A window that lies fully in the hour a clock change skips
// opens a week later.
const maxClosed = 15 * 24 * time.Hour

// days are the names of the weekdays, indexed by time.Weekday.
var days = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Window is one window of the hours. A window whose end is not later than its
// start ends on the next day. It belongs to the day it starts.
type Window struct {
	Days []string `json:"days"`
	From string   `json:"from"`
	To   string   `json:"to"`
}

// Hours are the hours in which a runner takes work.
type Hours struct {
	TimeZone string   `json:"time_zone"`
	Windows  []Window `json:"windows"`
}

// Parse reads stored hours. Nothing stored is no hours.
func Parse(raw []byte) (*Hours, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var h *Hours
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("decode the hours: %w", err)
	}
	return h, nil
}

// Validate returns what is wrong with the hours. The names of the fields start
// with prefix.
func (h Hours) Validate(prefix string) []gen.FieldError {
	var fields []gen.FieldError
	add := func(field string, code gen.FieldErrorCode, detail string) {
		fields = append(fields, problem.FieldWithDetail(prefix+"."+field, code, detail))
	}
	// "Local" is the zone of the server, which is none of the person.
	if _, err := time.LoadLocation(h.TimeZone); err != nil || h.TimeZone == "" || h.TimeZone == "Local" {
		add("time_zone", gen.InvalidFormat, "unknown time zone")
	}
	switch {
	case len(h.Windows) == 0:
		add("windows", gen.TooShort, "name at least one window")
	case len(h.Windows) > MaxWindows:
		add("windows", gen.TooLong, fmt.Sprintf("at most %d windows", MaxWindows))
	}
	for i, w := range h.Windows {
		at := fmt.Sprintf("windows[%d].", i)
		if len(w.Days) == 0 {
			add(at+"days", gen.TooShort, "name at least one weekday")
		}
		seen := map[string]bool{}
		for _, d := range w.Days {
			switch {
			case !slices.Contains(days[:], d):
				add(at+"days", gen.InvalidFormat, fmt.Sprintf("%q is not a weekday", d))
			case seen[d]:
				add(at+"days", gen.NotUnique, fmt.Sprintf("%s stands twice", d))
			}
			seen[d] = true
		}
		if _, ok := minuteOfDay(w.From); !ok {
			add(at+"from", gen.InvalidFormat, "the time must be HH:MM")
		}
		if _, ok := minuteOfDay(w.To); !ok {
			add(at+"to", gen.InvalidFormat, "the time must be HH:MM")
		}
	}
	return fields
}

func minuteOfDay(s string) (int, bool) {
	if len(s) != len("15:04") {
		return 0, false
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Open reports whether the runner takes work at t. Only the clock of the zone
// counts. A zone the server no longer knows keeps the runner open.
func (h Hours) Open(t time.Time) bool {
	zone, err := time.LoadLocation(h.TimeZone)
	if err != nil {
		return true
	}
	return h.openIn(t.In(zone))
}

func (h Hours) openIn(local time.Time) bool {
	minute := local.Hour()*60 + local.Minute()
	today := days[local.Weekday()]
	yesterday := days[(local.Weekday()+6)%7]
	for _, w := range h.Windows {
		from, fromOK := minuteOfDay(w.From)
		to, toOK := minuteOfDay(w.To)
		switch {
		case !fromOK || !toOK:
		case from < to:
			if minute >= from && minute < to && slices.Contains(w.Days, today) {
				return true
			}
		case minute >= from && slices.Contains(w.Days, today), minute < to && slices.Contains(w.Days, yesterday):
			return true
		}
	}
	return false
}

// ClosedUntil is nil while the runner takes work at t, and otherwise the first
// whole minute after t at which it does. It walks minute by minute, so the
// skipped and the repeated hour of a clock change need no case of their own.
// Hours that never open answer with the end of the search.
func (h Hours) ClosedUntil(t time.Time) *time.Time {
	zone, err := time.LoadLocation(h.TimeZone)
	if err != nil || h.openIn(t.In(zone)) {
		return nil
	}
	next := t.Truncate(time.Minute).Add(time.Minute)
	for end := next.Add(maxClosed); next.Before(end) && !h.openIn(next.In(zone)); {
		next = next.Add(time.Minute)
	}
	next = next.UTC()
	return &next
}

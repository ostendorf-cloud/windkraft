// SPDX-License-Identifier: Elastic-2.0

package runnerhours_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runnerhours"
)

func window(from, to string, days ...string) runnerhours.Window {
	return runnerhours.Window{Days: days, From: from, To: to}
}

func utc(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOpenAndClosedUntil(t *testing.T) {
	week := []string{"mon", "tue", "wed", "thu", "fri"}
	// 2026-03-02 is a Monday. Berlin skips 02:00 to 03:00 on Sunday 2026-03-29
	// and repeats it on Sunday 2026-10-25. New York does so on 2026-03-08 and
	// 2026-11-01.
	tests := []struct {
		name    string
		zone    string
		windows []runnerhours.Window
		at      string
		// until is empty while the runner takes work.
		until string
	}{
		{"inside", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-02T20:00:00Z", ""},
		{"first minute", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-02T18:00:00Z", ""},
		{"before the start", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-02T17:59:30Z", "2026-03-02T18:00:00Z"},
		{"last minute", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-02T22:59:59Z", ""},
		{"the end minute no longer counts", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-02T23:00:00Z", "2026-03-03T18:00:00Z"},
		{"over the weekend", "UTC", []runnerhours.Window{window("18:00", "23:00", week...)}, "2026-03-07T12:00:00Z", "2026-03-09T18:00:00Z"},
		{"over midnight, before it", "UTC", []runnerhours.Window{window("18:00", "02:00", "mon")}, "2026-03-02T23:30:00Z", ""},
		{"over midnight, after it", "UTC", []runnerhours.Window{window("18:00", "02:00", "mon")}, "2026-03-03T01:59:00Z", ""},
		{"over midnight, the end", "UTC", []runnerhours.Window{window("18:00", "02:00", "mon")}, "2026-03-03T02:00:00Z", "2026-03-09T18:00:00Z"},
		{"over midnight, not the day before", "UTC", []runnerhours.Window{window("18:00", "02:00", "mon")}, "2026-03-02T01:00:00Z", "2026-03-02T18:00:00Z"},
		{"whole day", "UTC", []runnerhours.Window{window("00:00", "00:00", "sat")}, "2026-03-07T23:59:00Z", ""},
		{"whole day, the next one", "UTC", []runnerhours.Window{window("00:00", "00:00", "sat")}, "2026-03-08T00:00:00Z", "2026-03-14T00:00:00Z"},
		{"equal ends run a full day", "UTC", []runnerhours.Window{window("08:00", "08:00", "mon")}, "2026-03-03T07:59:00Z", ""},
		{"touching windows", "UTC", []runnerhours.Window{window("08:00", "12:00", "mon"), window("12:00", "14:00", "mon")}, "2026-03-02T12:00:00Z", ""},
		{"overlapping windows", "UTC", []runnerhours.Window{window("08:00", "12:00", "mon"), window("11:00", "14:00", "mon")}, "2026-03-02T13:00:00Z", ""},
		{"Sunday to Monday", "UTC", []runnerhours.Window{window("22:00", "06:00", "sun")}, "2026-03-09T05:00:00Z", ""},
		{"in the zone", "Europe/Berlin", []runnerhours.Window{window("18:00", "23:00", "mon")}, "2026-03-02T17:00:00Z", ""},
		{"start in the skipped hour, Berlin", "Europe/Berlin", []runnerhours.Window{window("02:30", "04:00", "sun")}, "2026-03-29T00:00:00Z", "2026-03-29T01:00:00Z"},
		{"start in the skipped hour, New York", "America/New_York", []runnerhours.Window{window("02:30", "04:00", "sun")}, "2026-03-08T06:00:00Z", "2026-03-08T07:00:00Z"},
		{"window in the skipped hour, Berlin", "Europe/Berlin", []runnerhours.Window{window("02:15", "02:45", "sun")}, "2026-03-29T00:00:00Z", "2026-04-05T00:15:00Z"},
		{"window in the skipped hour, New York", "America/New_York", []runnerhours.Window{window("02:15", "02:45", "sun")}, "2026-03-08T06:00:00Z", "2026-03-15T06:15:00Z"},
		{"repeated hour, first time, Berlin", "Europe/Berlin", []runnerhours.Window{window("02:15", "02:45", "sun")}, "2026-10-25T00:30:00Z", ""},
		{"repeated hour, between, Berlin", "Europe/Berlin", []runnerhours.Window{window("02:15", "02:45", "sun")}, "2026-10-25T00:50:00Z", "2026-10-25T01:15:00Z"},
		{"repeated hour, second time, Berlin", "Europe/Berlin", []runnerhours.Window{window("02:15", "02:45", "sun")}, "2026-10-25T01:30:00Z", ""},
		{"repeated hour, between, New York", "America/New_York", []runnerhours.Window{window("01:15", "01:45", "sun")}, "2026-11-01T05:50:00Z", "2026-11-01T06:15:00Z"},
		{"repeated hour, second time, New York", "America/New_York", []runnerhours.Window{window("01:15", "01:45", "sun")}, "2026-11-01T06:30:00Z", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := runnerhours.Hours{TimeZone: tt.zone, Windows: tt.windows}
			at := utc(t, tt.at)
			got := h.ClosedUntil(at)
			if open := h.Open(at); open != (tt.until == "") {
				t.Errorf("open = %v", open)
			}
			switch {
			case tt.until == "" && got != nil:
				t.Errorf("closed until %s, want open", got.Format(time.RFC3339))
			case tt.until != "" && (got == nil || !got.Equal(utc(t, tt.until))):
				t.Errorf("closed until %v, want %s", got, tt.until)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	good := window("18:00", "23:00", "mon")
	many := slices.Repeat([]runnerhours.Window{good}, runnerhours.MaxWindows+1)
	tests := []struct {
		name  string
		hours runnerhours.Hours
		// fields are the fields with an error, as "name code".
		fields []string
	}{
		{"valid", runnerhours.Hours{TimeZone: "Europe/Berlin", Windows: []runnerhours.Window{good}}, nil},
		{"the most windows", runnerhours.Hours{TimeZone: "UTC", Windows: many[1:]}, nil},
		{"no zone", runnerhours.Hours{Windows: []runnerhours.Window{good}}, []string{"hours.time_zone invalid_format"}},
		{"the zone of the server", runnerhours.Hours{TimeZone: "Local", Windows: []runnerhours.Window{good}}, []string{"hours.time_zone invalid_format"}},
		{"unknown zone", runnerhours.Hours{TimeZone: "Europe/Nowhere", Windows: []runnerhours.Window{good}}, []string{"hours.time_zone invalid_format"}},
		{"no window", runnerhours.Hours{TimeZone: "UTC"}, []string{"hours.windows too_short"}},
		{"too many windows", runnerhours.Hours{TimeZone: "UTC", Windows: many}, []string{"hours.windows too_long"}},
		{"no weekday", runnerhours.Hours{TimeZone: "UTC", Windows: []runnerhours.Window{window("18:00", "23:00")}}, []string{"hours.windows[0].days too_short"}},
		{"weekday twice", runnerhours.Hours{TimeZone: "UTC", Windows: []runnerhours.Window{window("18:00", "23:00", "mon", "mon")}}, []string{"hours.windows[0].days not_unique"}},
		{"unknown weekday", runnerhours.Hours{TimeZone: "UTC", Windows: []runnerhours.Window{window("18:00", "23:00", "monday")}}, []string{"hours.windows[0].days invalid_format"}},
		{"bad times", runnerhours.Hours{TimeZone: "UTC", Windows: []runnerhours.Window{good, window("8:00", "24:00", "mon")}}, []string{"hours.windows[1].from invalid_format", "hours.windows[1].to invalid_format"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, f := range tt.hours.Validate("hours") {
				got = append(got, f.Field+" "+string(f.Code))
			}
			if !slices.Equal(got, tt.fields) {
				t.Errorf("fields = %v, want %v", got, tt.fields)
			}
		})
	}
}

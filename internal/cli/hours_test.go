// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestParseAndPrintAWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, out string }{
		{"mon-fri 18:00-23:00", "mon-fri 18:00-23:00"},
		{"sat,sun 00:00-00:00", "sat,sun 00:00-00:00"},
		{"Sun,MON 08:00-09:00", "mon,sun 08:00-09:00"},
		{"fri-mon 22:00-02:00", "mon,fri-sun 22:00-02:00"},
		{"mon,mon-wed 01:00-02:00", "mon-wed 01:00-02:00"},
	} {
		w, err := ParseWindow(tc.in)
		if err != nil || WindowText(w) != tc.out {
			t.Errorf("%q = %q, %v, want %q", tc.in, WindowText(w), err, tc.out)
		}
	}
	for _, bad := range []string{"", "mon", "18:00-23:00", "mon 18:00", "monday 18:00-23:00", "mon- 18:00-23:00", "mon 18:00 - 23:00", "mon -23:00"} {
		if w, err := ParseWindow(bad); err == nil {
			t.Errorf("%q = %v, want an error", bad, w)
		}
	}
}

func TestParseHoursNeedsAZoneAndAWindow(t *testing.T) {
	t.Parallel()
	h, err := ParseHours([]string{"mon 18:00-23:00", "sat 10:00-12:00"}, " Europe/Berlin ")
	if err != nil || HoursText(&h) != "mon 18:00-23:00; sat 10:00-12:00 (Europe/Berlin)" {
		t.Errorf("hours = %q, %v", HoursText(&h), err)
	}
	if _, err := ParseHours([]string{"mon 18:00-23:00"}, ""); err == nil {
		t.Error("hours without a time zone passed")
	}
	if _, err := ParseHours(nil, "UTC"); err == nil {
		t.Error("hours without a window passed")
	}
	if HoursText(nil) != "always" {
		t.Errorf("no hours = %q", HoursText(nil))
	}
}

func TestAChangeKeepsTheHoursAndCanRemoveThem(t *testing.T) {
	t.Parallel()
	r := runnerNamed(1, "workstation")
	r.Hours = &gen.RunnerHours{TimeZone: "UTC", Windows: []gen.RunnerHoursWindow{{Days: []gen.RunnerHoursDay{gen.Mon}, From: "18:00", To: "23:00"}}}
	w := RunnerWrite(r)
	if w.Hours != nil {
		t.Errorf("a write names the hours: %s", w.Hours)
	}
	if err := WriteHours(&w, nil); err != nil || string(w.Hours) != "null" {
		t.Errorf("remove = %s, %v", w.Hours, err)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestRunnersSetTheHours(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "set", "workstation", "--hours", "mon-fri 18:00-23:00", "--hours", "sat,sun 00:00-00:00", "--time-zone", "Europe/Berlin")
	for _, want := range []string{"hours mon-fri 18:00-23:00; sat,sun 00:00-00:00 (Europe/Berlin)", "takes work again 2026-03-09T18:00:00Z"} {
		if res.code != 0 || !strings.Contains(res.out, want) {
			t.Fatalf("set: %d %q %q, want %q", res.code, res.out, res.errOut, want)
		}
	}
	want := `{"time_zone":"Europe/Berlin","windows":[{"days":["mon","tue","wed","thu","fri"],"from":"18:00","to":"23:00"},{"days":["sat","sun"],"from":"00:00","to":"00:00"}]}`
	if got := string(lastWrite(t, f).Hours); got != want {
		t.Errorf("body = %s", got)
	}

	res = run(t, env, "", "runners", "show", "workstation")
	for _, row := range []string{`state\s+outside hours`, `hours\s+mon-fri 18:00-23:00; .* \(Europe/Berlin\)`, `takes work again\s+2026-03-09T18:00:00Z`, `work left\s+\S`} {
		if !regexp.MustCompile(`(?m)^` + row).MatchString(res.out) {
			t.Errorf("show has no row %s:\n%s", row, res.out)
		}
	}
	if res = run(t, env, "", "runners", "list"); !strings.Contains(res.out, "outside hours") {
		t.Errorf("list:\n%s", res.out)
	}

	// A change of something else leaves the hours out, so the server keeps them.
	run(t, env, "", "runners", "disable", "workstation")
	if got := lastWrite(t, f).Hours; got != nil {
		t.Errorf("disable writes hours: %s", got)
	}
	// A pause comes before the hours.
	res = run(t, env, "", "runners", "show", "workstation")
	if !regexp.MustCompile(`(?m)^state\s+disabled`).MatchString(res.out) || strings.Contains(res.out, "takes work again") {
		t.Errorf("show of a paused runner:\n%s", res.out)
	}
	run(t, env, "", "runners", "enable", "workstation")

	res = run(t, env, "", "runners", "set", "workstation", "--no-hours")
	if res.code != 0 || !strings.Contains(res.out, "hours always") || string(lastWrite(t, f).Hours) != "null" {
		t.Errorf("--no-hours: %d %q %q", res.code, res.out, res.errOut)
	}
}

func TestRunnersHoursFlagsThatConflict(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	for _, args := range [][]string{
		{"--hours", "mon 18:00-23:00"},
		{"--time-zone", "UTC"},
		{"--time-zone", ""},
		{"--hours", "monday 18:00-23:00", "--time-zone", "UTC"},
		{"--no-hours", "--hours", "mon 18:00-23:00", "--time-zone", "UTC"},
		{"--no-hours", "--time-zone", "UTC"},
	} {
		res := run(t, env, "", append([]string{"runners", "set", "workstation"}, args...)...)
		if res.code == 0 {
			t.Errorf("%v: no error", args)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 0 {
		t.Errorf("requests = %d, want none", len(f.requests))
	}
}

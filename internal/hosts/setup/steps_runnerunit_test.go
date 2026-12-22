// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const (
	runnerUnit = "/etc/systemd/system/windkraft-runner.service"
	oomPolicy  = "\nOOMPolicy=continue\n"
)

// withOldUnit sets the rig up and puts the unit of an earlier release on the host, next to a
// drop-in and a timer that a person changed.
func withOldUnit(t *testing.T) (r *rig, current string) {
	t.Helper()
	r = newRig(t, "0.7.1")
	r.setUp()
	current = r.fake.Content(runnerUnit)
	if !strings.Contains(current, oomPolicy) {
		t.Fatalf("the unit lacks OOMPolicy=continue:\n%s", current)
	}
	r.fake.SetContent(runnerUnit, strings.Replace(current, oomPolicy, "\n", 1))
	return r, current
}

func update(t *testing.T, r *rig) (steps []gen.HostStep, got []string) {
	t.Helper()
	got = changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	return steps, got
}

func count(list []string, s string) int {
	n := 0
	for _, c := range list {
		if c == s {
			n++
		}
	}
	return n
}

func TestUpdateRewritesTheUnitOfTheRunnerAndRestartsOnce(t *testing.T) {
	r, current := withOldUnit(t)
	const (
		dropIn = runnerUnit + ".d/own.conf"
		timer  = "/etc/systemd/system/windkraft-mise-prune.timer"
	)
	r.fake.SetContent(dropIn, "[Service]\nRestartSec=9\n")
	r.fake.SetContent(timer, "[Timer]\nOnCalendar=weekly\n")

	_, got := update(t, r)
	if r.fake.Content(runnerUnit) != current {
		t.Errorf("the unit was not rewritten:\n%s", r.fake.Content(runnerUnit))
	}
	reload := slices.Index(got, "systemctl daemon-reload")
	restart := slices.Index(got, "systemctl restart windkraft-runner.service")
	if count(got, "systemctl daemon-reload") != 1 || count(got, "systemctl restart windkraft-runner.service") != 1 || reload > restart {
		t.Errorf("want one reload, then one restart: %v", got)
	}
	if r.fake.Content(dropIn) != "[Service]\nRestartSec=9\n" || r.fake.Content(timer) != "[Timer]\nOnCalendar=weekly\n" {
		t.Error("the update changed the drop-in or the timer")
	}

	steps, got := update(t, r)
	if len(got) > 0 {
		t.Errorf("the second update changed the host: %v", got)
	}
	if m := step(steps, "runner-unit").Message; !strings.Contains(m, "already done") {
		t.Errorf("runner-unit on repeat: %q", m)
	}
}

// An update that stopped between the write of the unit and the reload left systemd with the old one.
func TestUpdateReloadsAUnitSystemdHasNotRead(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.NeedReload = true
	_, got := update(t, r)
	want := []string{"systemctl daemon-reload", "systemctl restart windkraft-runner.service"}
	if !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
}

// The guide shows the unit for a host that a person sets up by hand: it needs the same line.
func TestTheUnitOfTheGuideKeepsRunningAfterAKill(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{".", "de"} {
		page := filepath.Join("..", "..", "..", "docs", lang, "02.guides", "3.run-a-runner.md")
		data, err := os.ReadFile(page) //nolint:gosec // a page of this repository
		if err != nil {
			t.Fatal(err)
		}
		_, unit, found := strings.Cut(string(data), "ExecStart=")
		unit, _, closed := strings.Cut(unit, "```")
		if !found || !closed || !strings.Contains(unit, oomPolicy) {
			t.Errorf("the unit in %s lacks OOMPolicy=continue", page)
		}
	}
}

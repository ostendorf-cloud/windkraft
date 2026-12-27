// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// A changed plugin is to reach a host within about an hour. mise prune has no such need.
func TestPluginsUpdateHourlyAndMisePrunesDaily(t *testing.T) {
	t.Parallel()
	const (
		pluginsTimer = "/etc/systemd/system/windkraft-plugins-update.timer"
		pruneTimer   = "/etc/systemd/system/windkraft-mise-prune.timer"
		// The timer of an earlier release.
		dailyPlugins = "[Unit]\nDescription=Update the plugins of the runner user daily\n\n[Timer]\nOnCalendar=daily\nPersistent=true\nRandomizedDelaySec=1h\n\n[Install]\nWantedBy=timers.target\n"
		wantPlugins  = "[Unit]\nDescription=Update the plugins of the runner user hourly\n\n[Timer]\nOnCalendar=hourly\nPersistent=true\nRandomizedDelaySec=5m\n\n[Install]\nWantedBy=timers.target\n"
		wantPrune    = "[Unit]\nDescription=Remove the unused tools of mise daily\n\n[Timer]\nOnCalendar=daily\nPersistent=true\nRandomizedDelaySec=1h\n\n[Install]\nWantedBy=timers.target\n"
	)
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.SetContent(pluginsTimer, dailyPlugins)

	got := changes(t, r, r.setUp)
	if diff := cmp.Diff(wantPlugins, r.fake.Content(pluginsTimer)); diff != "" {
		t.Errorf("timer of the plugins (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantPrune, r.fake.Content(pruneTimer)); diff != "" {
		t.Errorf("timer of mise prune (-want +got):\n%s", diff)
	}
	if !slices.Contains(got, "systemctl daemon-reload") {
		t.Errorf("systemd was not reloaded: %v", got)
	}

	if got := changes(t, r, r.setUp); len(got) > 0 {
		t.Errorf("a further setup changed the host: %v", got)
	}
}

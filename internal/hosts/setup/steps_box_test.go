// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
)

const (
	boxProfile    = "/etc/apparmor.d/windkraft-bwrap"
	runnerConfig  = "/etc/windkraft-runner/config.yaml"
	allowNoBox    = "allow_without_boundary: true\n"
	namespaceFail = "bwrap: setting up uid map: Permission denied"
)

// ubuntu makes the rig an Ubuntu 26.04: AppArmor restricts user namespaces and has a profile for bwrap.
func ubuntu(r *rig) {
	r.fake.UsernsRestricted = true
	r.fake.SetContent(setuptest.StockProfile, "profile bwrap /usr/bin/bwrap {}\n")
	r.fake.Profiles["bwrap"] = true
}

func TestSetupInstallsBubblewrapAndTestsTheBoxBeforeTheService(t *testing.T) {
	r := newRig(t, "0.7.1")
	var activeAtTest []bool
	var boxes []string
	r.fake.Hook = func(c string) {
		if strings.Contains(c, "/usr/bin/bwrap") && strings.Contains(c, "systemd-run") {
			boxes, activeAtTest = append(boxes, c), append(activeAtTest, r.fake.Active)
		}
	}
	steps, ok := r.run(baseBody())
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if !r.fake.HasPackage("bubblewrap") {
		t.Error("bubblewrap is not installed")
	}
	if len(boxes) == 0 || slices.Contains(activeAtTest, true) || !r.fake.Active {
		t.Fatalf("test boxes = %v, service active then = %v", boxes, activeAtTest)
	}
	for _, want := range []string{"User=windkraft", "NoNewPrivileges=true", "PrivateTmp=true", "ProtectSystem=strict", "ReadWritePaths=/var/lib/windkraft", "ProtectControlGroups=true"} {
		if !strings.Contains(boxes[0], want) {
			t.Errorf("the test box lacks %s: %s", want, boxes[0])
		}
	}
	// A host without AppArmor gets no profile.
	if r.fake.Exists(boxProfile) || len(r.fake.Profiles) > 0 {
		t.Error("the setup made an AppArmor profile on a host without the restriction")
	}
}

func TestAHeldBubblewrapCountsAsInstalled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.Hold("bubblewrap")
	installs := 0
	r.fake.Hook = func(c string) {
		if strings.Contains(c, "install") && strings.Contains(c, "bubblewrap") {
			installs++
		}
	}
	steps, ok := r.run(fullBody())
	if !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if installs != 0 {
		t.Errorf("bubblewrap was installed again %d times", installs)
	}
}

func TestUnitOfTheRunnerLetsBubblewrapBuildItsBox(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	unit := r.fake.Content(runnerUnit)
	for _, gone := range []string{"RestrictSUIDSGID", "ProtectKernelTunables"} {
		if strings.Contains(unit, gone) {
			t.Errorf("the unit still has %s", gone)
		}
	}
	for _, stays := range []string{"\nNoNewPrivileges=true\n", "\nProtectSystem=strict\n", "\nReadWritePaths=/var/lib/windkraft\n"} {
		if !strings.Contains(unit, stays) {
			t.Errorf("the unit lacks %q", stays)
		}
	}
}

func TestSetupReplacesTheStockAppArmorProfileOfBubblewrap(t *testing.T) {
	r := newRig(t, "0.7.1")
	ubuntu(r)
	r.setUp()
	profile := r.fake.Content(boxProfile)
	for _, want := range []string{"abi <abi/4.0>,", "include <tunables/global>", "profile windkraft-bwrap /usr/bin/bwrap flags=(unconfined) {", "\n  userns,\n}"} {
		if !strings.Contains(profile, want) {
			t.Errorf("the profile lacks %q:\n%s", want, profile)
		}
	}
	if !r.fake.StockOff || r.fake.Profiles["bwrap"] || !r.fake.Profiles["windkraft-bwrap"] {
		t.Errorf("stock off = %v, profiles = %v", r.fake.StockOff, r.fake.Profiles)
	}
	got := changes(t, r, func() {
		steps, ok := r.run(fullBody())
		if !ok {
			t.Fatalf("repeat failed: %+v", failedStep(steps))
		}
		if m := step(steps, "box").Message; !strings.Contains(m, "already done") {
			t.Errorf("box on repeat: %q", m)
		}
	})
	for _, c := range got {
		if strings.Contains(c, "apparmor") {
			t.Errorf("the repeat changed AppArmor: %s", c)
		}
	}
}

func TestSetupStopsWhenNoBoxCanBeBuilt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(r *rig)
		want    []string
	}{
		{"user namespaces", func(r *rig) { r.fake.BoxFails = namespaceFail }, []string{"blocks user namespaces", "uid map"}},
		{"proc", func(r *rig) { r.fake.BoxFails = "bwrap: Can't mount proc on /newroot/proc" }, []string{"does not let a service build the box", "virtual or physical machine"}},
		{"profile", func(r *rig) { ubuntu(r); r.fake.ProfileLoadFails = true }, []string{"load the AppArmor profile", "apparmor_parser"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			tc.prepare(r)
			steps, ok := r.run(baseBody())
			f := failedStep(steps)
			if ok || f.Key != "box" {
				t.Fatalf("ok = %v, failed = %+v", ok, f)
			}
			for _, want := range append(tc.want, "allow_without_boundary: true", runnerConfig) {
				if !strings.Contains(f.Message, want) {
					t.Errorf("the message lacks %q: %s", want, f.Message)
				}
			}
			if r.fake.Active || r.reg.calls > 0 {
				t.Errorf("active = %v, registrations = %d", r.fake.Active, r.reg.calls)
			}
		})
	}
}

func TestAProfileThatDoesNotLoadLeavesTheStockProfile(t *testing.T) {
	r := newRig(t, "0.7.1")
	ubuntu(r)
	r.fake.ProfileLoadFails = true
	if _, ok := r.run(baseBody()); ok {
		t.Fatal("the setup passed")
	}
	if r.fake.StockOff || !r.fake.Profiles["bwrap"] || r.fake.Exists(boxProfile) {
		t.Errorf("stock off = %v, profiles = %v", r.fake.StockOff, r.fake.Profiles)
	}
}

// A person who allows work without a box wrote that into the configuration: the setup goes on and keeps it.
func TestSetupKeepsAllowWithoutBoundary(t *testing.T) {
	for _, profileFails := range []bool{false, true} {
		r := newRig(t, "0.7.1")
		if profileFails {
			ubuntu(r)
			r.fake.ProfileLoadFails = true
		} else {
			r.fake.BoxFails = namespaceFail
		}
		r.fake.SetContent(runnerConfig, allowNoBox)
		steps, ok := r.run(baseBody())
		if !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		if m := step(steps, "box").Message; !strings.Contains(m, "allows work without one") {
			t.Errorf("box = %q", m)
		}
		if c := r.fake.Content(runnerConfig); !strings.Contains(c, allowNoBox) || !strings.Contains(c, "server: ") {
			t.Errorf("config = %q", c)
		}
		if steps, ok = r.run(baseBody()); !ok || !strings.Contains(step(steps, "register").Message, "already done") {
			t.Errorf("repeat: %+v", step(steps, "register"))
		}
	}
}

// hostBeforeTheBox is a host that an earlier release set up: no bubblewrap, the old unit and a running runner.
func hostBeforeTheBox(t *testing.T) *rig {
	t.Helper()
	r, _ := withOldUnit(t)
	r.fake.RemovePackage("bubblewrap")
	ubuntu(r)
	r.reg.enabled, r.reg.setEnabled = true, nil
	return r
}

func TestUpdateStopsBeforeTheDrainWhenNoBoxCanBeBuilt(t *testing.T) {
	r := hostBeforeTheBox(t)
	r.fake.BoxFails = namespaceFail
	unit := r.fake.Content(runnerUnit)
	var steps []gen.HostStep
	var ok bool
	got := changes(t, r, func() { steps, ok = r.update(t.Context()) })
	f := failedStep(steps)
	if ok || f.Key != "box" || !strings.Contains(f.Message, "allow_without_boundary") {
		t.Fatalf("ok = %v, failed = %+v", ok, f)
	}
	if len(r.reg.setEnabled) > 0 || !r.reg.enabled || !r.fake.Active || r.fake.Content(runnerUnit) != unit {
		t.Errorf("set = %v, active = %v: the old runner does not keep working", r.reg.setEnabled, r.fake.Active)
	}
	for _, c := range got {
		if strings.Contains(c, "daemon-reload") || strings.Contains(c, "restart") {
			t.Errorf("the update changed the runner: %s", c)
		}
	}
}

func TestUpdateBuildsATestBoxBeforeTheDrain(t *testing.T) {
	r := hostBeforeTheBox(t)
	var drainedAtTest []bool
	r.fake.Hook = func(c string) {
		if strings.Contains(c, "/usr/bin/bwrap") && strings.Contains(c, "systemd-run") {
			drainedAtTest = append(drainedAtTest, len(r.reg.setEnabled) > 0)
		}
	}
	steps, _ := update(t, r)
	if len(drainedAtTest) == 0 || slices.Contains(drainedAtTest, true) {
		t.Errorf("drained at the test box = %v", drainedAtTest)
	}
	if !r.fake.HasPackage("bubblewrap") || !r.fake.Profiles["windkraft-bwrap"] {
		t.Error("bubblewrap or its profile is missing")
	}
	keys := make([]string, len(steps))
	for i, s := range steps {
		keys[i] = s.Key
	}
	if box := slices.Index(keys, "box"); box < 0 || box > slices.Index(keys, "drain") {
		t.Errorf("steps = %v", keys)
	}
}

func TestUpdateGoesOnWithoutABoxWhenTheConfigurationAllowsIt(t *testing.T) {
	r := hostBeforeTheBox(t)
	r.fake.BoxFails = namespaceFail
	r.fake.SetContent(runnerConfig, r.fake.Content(runnerConfig)+allowNoBox)
	steps, _ := update(t, r)
	if m := step(steps, "box").Message; !strings.Contains(m, "allows work without one") {
		t.Errorf("box = %q", m)
	}
}

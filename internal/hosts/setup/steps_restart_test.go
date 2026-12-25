// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
)

const (
	systemdProgram = "/usr/lib/systemd/systemd-executor"
	newRunner      = "/opt/windkraft-runner/0.8.0/windkraft-runner"
)

// rigBeforeUpdate is a host with the release 0.7.1 and a Setup of 0.8.0.
func rigBeforeUpdate(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, "0.7.1")
	r.setUp()
	newer, err := newSetup(r, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	r.setup = newer
	r.reg.enabled = true
	return r
}

func TestUpdateWaitsUntilTheServiceRunsTheNewRunner(t *testing.T) {
	r := rigBeforeUpdate(t)
	// The first look comes before systemd has executed the runner.
	r.fake.Restarted = func(read int) setuptest.MainProcess {
		if read == 0 {
			return setuptest.MainProcess{PID: 200, Exe: systemdProgram}
		}
		return setuptest.MainProcess{PID: 200, Exe: newRunner}
	}
	var steps []gen.HostStep
	got := changes(t, r, func() {
		var ok bool
		if steps, ok = r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	restarts := slices.DeleteFunc(got, func(c string) bool { return c != "systemctl restart windkraft-runner.service" })
	if len(restarts) != 1 {
		t.Errorf("restarts = %d, want 1", len(restarts))
	}
	if !r.reg.enabled || !slices.Equal(r.reg.setEnabled, []bool{false, true}) {
		t.Errorf("the runner was set to %v, enabled = %v", r.reg.setEnabled, r.reg.enabled)
	}
}

func TestUpdateReportsAServiceThatDoesNotKeepRunning(t *testing.T) {
	const running = "ActiveState=active, SubState=running, Result=success, ExecMainStatus=0, NRestarts=0"
	for _, c := range []struct {
		name  string
		main  func(read int) setuptest.MainProcess
		state string
	}{
		{
			name:  "another program",
			main:  func(int) setuptest.MainProcess { return setuptest.MainProcess{PID: 200, Exe: systemdProgram} },
			state: running,
		},
		{
			name:  "waits for the next start",
			main:  func(int) setuptest.MainProcess { return setuptest.MainProcess{} },
			state: "ActiveState=activating, SubState=auto-restart, Result=exit-code, ExecMainStatus=1, NRestarts=3",
		},
		{
			name:  "a new process at every look",
			main:  func(read int) setuptest.MainProcess { return setuptest.MainProcess{PID: 200 + read, Exe: newRunner} },
			state: running,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rigBeforeUpdate(t)
			r.setup.SetRestart(time.Millisecond, time.Millisecond, 50*time.Millisecond)
			r.fake.Restarted = c.main
			steps, ok := r.update(t.Context())
			if ok {
				t.Fatal("the update succeeded")
			}
			f := failedStep(steps)
			if f.Key != "restart" || !strings.Contains(f.Message, c.state) || !strings.Contains(f.Message, hosts.RunnerStaysDisabled) {
				t.Errorf("failed step = %+v", f)
			}
			if r.reg.enabled || !slices.Equal(r.reg.setEnabled, []bool{false}) {
				t.Errorf("the runner was set to %v, enabled = %v", r.reg.setEnabled, r.reg.enabled)
			}
		})
	}
}

const restartRunner = "systemctl restart windkraft-runner.service"

// restarts counts the restarts of the runner among the commands.
func restarts(commands []string) int {
	n := 0
	for _, c := range commands {
		if c == restartRunner {
			n++
		}
	}
	return n
}

// watchRestarts notes for each restart of an operation whether the runner was enabled by then.
func watchRestarts(r *rig) *[]bool {
	var at []bool
	r.fake.Hook = func(command string) {
		if strings.Contains(command, restartRunner) {
			at = append(at, r.reg.enabled)
		}
	}
	return &at
}

func TestUpdateRestartsARunnerThatDoesNotConnectAfterTheResume(t *testing.T) {
	r := rigBeforeUpdate(t)
	at := watchRestarts(r)
	// As on a real host: the server turned the paused runner away, and only a new start connects it.
	r.reg.away = true
	r.reg.comes = func() bool { return slices.Contains(*at, true) }
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if !slices.Equal(r.reg.setEnabled, []bool{false, true}) || !slices.Equal(*at, []bool{false, true}) {
		t.Errorf("the runner was set to %v, enabled at each restart = %v", r.reg.setEnabled, *at)
	}
	if s := step(steps, "connected"); s.State != gen.HostStepStateSucceeded || s.Message != "The runner is connected and may take work." {
		t.Errorf("connected = %+v", s)
	}
}

func TestUpdateLeavesAConnectedOrPausedRunnerRunning(t *testing.T) {
	for _, c := range []struct {
		name     string
		prepare  func(r *rig)
		message  string
		disabled bool
	}{
		{name: "connected", prepare: func(*rig) {}, message: "The runner is connected and may take work."},
		{
			name:    "not ready",
			prepare: func(r *rig) { r.reg.notReady = "the disk is full" },
			message: "The runner is connected, but it is not ready: the disk is full",
		},
		{
			name:    "outside its hours",
			prepare: func(r *rig) { r.reg.outsideHours = true },
			message: "The runner is connected, but it is outside its hours, so it takes no work until they begin.",
		},
		{
			name:    "not ready outside its hours",
			prepare: func(r *rig) { r.reg.notReady, r.reg.outsideHours = "the disk is full", true },
			message: "The runner is connected, but it is not ready: the disk is full. It is also outside its hours.",
		},
		{
			name:     "paused before",
			prepare:  func(r *rig) { r.reg.enabled, r.reg.away = false, true },
			message:  "The runner is paused, so it takes no work.",
			disabled: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rigBeforeUpdate(t)
			c.prepare(r)
			var steps []gen.HostStep
			got := changes(t, r, func() {
				var ok bool
				if steps, ok = r.update(t.Context()); !ok {
					t.Fatalf("update failed: %+v", failedStep(steps))
				}
			})
			// The one of the step restart.
			if n := restarts(got); n != 1 {
				t.Errorf("restarts = %d, want 1", n)
			}
			if m := step(steps, "connected").Message; !strings.HasPrefix(m, c.message) {
				t.Errorf("connected = %q", m)
			}
			if r.reg.enabled == c.disabled {
				t.Errorf("enabled = %v, set to %v", r.reg.enabled, r.reg.setEnabled)
			}
		})
	}
}

func TestUpdateSaysThatARunnerWasPausedDuringTheWait(t *testing.T) {
	r := rigBeforeUpdate(t)
	r.reg.away = true
	// The pause comes while the step waits: at the first look after its restart.
	looks := 0
	r.reg.comes = func() bool {
		if looks++; looks == 3 {
			r.reg.enabled = false
		}
		return false
	}
	r.setup.SetConnect(time.Millisecond, 20*time.Millisecond)
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if m := step(steps, "connected").Message; !strings.HasPrefix(m, "The runner is paused") {
		t.Errorf("connected = %q", m)
	}
}

func TestUpdateFailsWhenTheRunnerNeverConnects(t *testing.T) {
	r := rigBeforeUpdate(t)
	r.reg.away = true
	r.setup.SetConnect(time.Millisecond, 20*time.Millisecond)
	steps, ok := r.update(t.Context())
	if ok {
		t.Fatal("the update succeeded")
	}
	f := failedStep(steps)
	for _, want := range []string{"not paused", "did not connect to this server within 20ms", "ActiveState=active", "journalctl -u windkraft-runner"} {
		if f.Key != "connected" || !strings.Contains(f.Message, want) {
			t.Errorf("the failed step lacks %q: %+v", want, f)
		}
	}
	if strings.Contains(f.Message, hosts.RunnerStaysDisabled) || !r.reg.enabled {
		t.Errorf("enabled = %v, message = %q", r.reg.enabled, f.Message)
	}
	if s := step(steps, "smoke-run"); s.State != gen.HostStepStateSkipped {
		t.Errorf("smoke-run is %s", s.State)
	}
}

func TestSetupWaitsForTheRunnerAndNeverRestartsIt(t *testing.T) {
	t.Run("connects late", func(t *testing.T) {
		r := newRig(t, "0.7.1")
		looks := 0
		r.reg.away = true
		r.reg.comes = func() bool { looks++; return looks > 3 }
		steps, ok := r.run(baseBody())
		if !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		if s := step(steps, "connected"); s.Message != "The runner is connected and may take work." {
			t.Errorf("connected = %+v", s)
		}
		if n := restarts(r.fake.History()); n != 0 {
			t.Errorf("restarts = %d", n)
		}
	})
	t.Run("never connects", func(t *testing.T) {
		r := newRig(t, "0.7.1")
		r.reg.away = true
		r.setup.SetConnect(time.Millisecond, 20*time.Millisecond)
		steps, ok := r.run(baseBody())
		if f := failedStep(steps); ok || f.Key != "connected" || !strings.Contains(f.Message, "did not connect") {
			t.Errorf("failed step = %+v", f)
		}
		if n := restarts(r.fake.History()); n != 0 {
			t.Errorf("restarts = %d", n)
		}
	})
	t.Run("paused", func(t *testing.T) {
		r := newRig(t, "0.7.1")
		r.setUp()
		r.reg.enabled = false
		// The form of the first setup, so the host keeps its registration.
		steps, ok := r.run(fullBody())
		if !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		if m := step(steps, "connected").Message; !strings.HasPrefix(m, "The runner is paused") || r.reg.enabled {
			t.Errorf("connected = %q, enabled = %v", m, r.reg.enabled)
		}
	})
}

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

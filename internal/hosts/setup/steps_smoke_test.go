// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

const (
	smokeAllFine = "Each agent program passed its smoke run."
	smokeAdvice  = `The service keeps running. Fix the cause, then run "windkraft-runner check --run" as the user windkraft, or run Update.`
)

func smokeNotTried(names string) string {
	return "Not tried, because not signed in: " + names + `. Sign in, then run Update, or "windkraft-runner check --run" on the host as the user windkraft.`
}

// smokeCommands keeps the commands that start a smoke run.
func smokeCommands(r *rig) *[]string {
	var got []string
	r.fake.Hook = func(command string) {
		if strings.Contains(command, "check --run") {
			got = append(got, command)
		}
	}
	return &got
}

// bothOps runs a setup and then an update and hands the smoke step of each to check.
func bothOps(t *testing.T, r *rig, check func(t *testing.T, s gen.HostStep)) {
	t.Helper()
	steps, ok := r.run(fullBody())
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if last := steps[len(steps)-1]; last.Key != "smoke-run" {
		t.Errorf("the last step of the setup is %s", last.Key)
	}
	t.Run("setup", func(t *testing.T) { check(t, step(steps, "smoke-run")) })
	steps, ok = r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if last := steps[len(steps)-1]; last.Key != "smoke-run" {
		t.Errorf("the last step of the update is %s", last.Key)
	}
	t.Run("update", func(t *testing.T) { check(t, step(steps, "smoke-run")) })
}

func TestSmokeRunRunsLikeTheService(t *testing.T) {
	r := newRig(t, "0.7.1")
	commands := smokeCommands(r)
	r.fake.SmokeOutput = "smoke run of claude passed\nsmoke run of codex passed\nsmoke run of antigravity passed\nthe host is ready\n"
	bothOps(t, r, func(t *testing.T, s gen.HostStep) {
		if s.State != gen.HostStepStateSucceeded || s.Message != smokeAllFine {
			t.Errorf("smoke-run is %s: %q", s.State, s.Message)
		}
	})
	if len(*commands) != 2 {
		t.Fatalf("the smoke run started %d times", len(*commands))
	}
	unit := r.fake.Content("/etc/systemd/system/windkraft-runner.service")
	for _, command := range *commands {
		// The command is quoted once more for the shell.
		command = strings.ReplaceAll(command, `'\''`, "'")
		for _, want := range []string{
			"systemd-run --quiet --collect --wait --pipe ",
			"--property='User=windkraft'",
			"--property='EnvironmentFile=/etc/windkraft-runner/claude.env'",
			"--property='EnvironmentFile=/etc/windkraft-runner/mise.env'",
			// Three programs.
			"--property='RuntimeMaxSec=600' --property='TimeoutStopSec=30' ",
			"/opt/windkraft-runner/current/windkraft-runner check --run --signed-in-only --config /etc/windkraft-runner/config.yaml",
		} {
			if !strings.Contains(command, want) {
				t.Errorf("the command lacks %q: %s", want, command)
			}
		}
		// Every line of the unit that says how a run sees the host is one of the command.
		for line := range strings.SplitSeq(unit, "\n") {
			for _, key := range []string{"User=", "Environment", "NoNewPrivileges=", "PrivateTmp=", "Protect", "ReadWritePaths=", "Restrict"} {
				if strings.HasPrefix(line, key) && !strings.Contains(command, "--property='"+line+"'") {
					t.Errorf("the command lacks the line %q of the unit", line)
				}
			}
		}
	}
}

// The unit must not change with the smoke run, or every host gets a restart.
func TestRunnerUnitIsUnchanged(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	const want = `[Unit]
Description=windkraft runner
After=network-online.target
Wants=network-online.target

[Service]
User=windkraft
EnvironmentFile=/etc/windkraft-runner/claude.env
EnvironmentFile=/etc/windkraft-runner/mise.env
Environment=PATH=/var/lib/windkraft/.local/share/mise/shims:/usr/local/bin:/usr/bin:/bin
Environment=MISE_TRUSTED_CONFIG_PATHS=/var/lib/windkraft/work/tasks
ExecStart=/opt/windkraft-runner/current/windkraft-runner run --config /etc/windkraft-runner/config.yaml
Restart=on-failure
RestartSec=5
OOMPolicy=continue
TimeoutStopSec=60
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=/var/lib/windkraft
ProtectControlGroups=true

[Install]
WantedBy=multi-user.target
`
	if got := r.fake.Content("/etc/systemd/system/windkraft-runner.service"); got != want {
		t.Errorf("the unit of the runner:\n%s", got)
	}
}

func TestSmokeRunTimeForOneProgram(t *testing.T) {
	r := newRig(t, "0.7.1")
	commands := smokeCommands(r)
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if len(*commands) != 1 || !strings.Contains((*commands)[0], "RuntimeMaxSec=240") {
		t.Errorf("commands = %q", *commands)
	}
}

// screenOf is the output of a failed program with 40 screen lines.
func screenOf(program string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "problem: smoke run of %s failed: the agent wrote no result file\n", program)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "  %s line %02d %s\n", program, i, strings.Repeat("ä", 100))
	}
	return b.String()
}

func TestFailedSmokeRunOnlyWarns(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.SmokeExit = 1
	r.fake.SmokeOutput = screenOf("claude") + screenOf("codex") + "warning: something else\n"
	bothOps(t, r, func(t *testing.T, s gen.HostStep) {
		if s.State != gen.HostStepStateSucceeded {
			t.Fatalf("smoke-run is %s: %s", s.State, s.Message)
		}
		lines := strings.Split(s.Message, "\n")
		// Two problems with five screen lines each, and the advice.
		if len(lines) != 13 || lines[12] != smokeAdvice {
			t.Fatalf("message:\n%s", s.Message)
		}
		for i, program := range []string{"claude", "codex"} {
			block := lines[i*6 : i*6+6]
			if block[0] != "warning: smoke run of "+program+" failed: the agent wrote no result file" {
				t.Errorf("problem line = %q", block[0])
			}
			// Cut to 80 characters, without breaking one.
			want := "  " + program + " line 36 "
			want += strings.Repeat("ä", 80-len(want)+2)
			if block[1] != want || !strings.HasPrefix(block[5], "  "+program+" line 40 ") {
				t.Errorf("screen lines of %s: %q", program, block[1:])
			}
		}
		if strings.Contains(s.Message, "something else") {
			t.Errorf("a warning of the plain check is in the message: %s", s.Message)
		}
	})
	if !r.fake.Active || !r.reg.enabled {
		t.Errorf("active = %v, enabled = %v", r.fake.Active, r.reg.enabled)
	}
}

func TestSmokeRunNamesWhatIsNotSignedIn(t *testing.T) {
	leftOut := func(p string) string { return "smoke run of " + p + " left out: it is not signed in\n" }
	for _, tc := range []struct {
		name, out string
		exit      int
		want      string
	}{
		{
			name: "one of two", out: leftOut("claude") + "smoke run of codex started, it can take 3 minutes\nsmoke run of codex passed\n",
			want: "The other agent programs passed their smoke run.\n" + smokeNotTried("claude"),
		},
		{name: "all", out: leftOut("claude") + leftOut("codex"), want: smokeNotTried("claude, codex")},
		{
			name: "one while the other fails", out: leftOut("claude") + "problem: smoke run of codex failed: no\n", exit: 1,
			want: "warning: smoke run of codex failed: no\n" + smokeNotTried("claude") + "\n" + smokeAdvice,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.SmokeOutput, r.fake.SmokeExit = tc.out, tc.exit
			steps, ok := r.run(fullBody())
			if s := step(steps, "smoke-run"); !ok || s.Message != tc.want {
				t.Errorf("ok = %v, message:\n%s\nwant:\n%s", ok, s.Message, tc.want)
			}
		})
	}
}

func TestSmokeRunWithARunnerWithoutTheFlag(t *testing.T) {
	for _, flag := range []string{"--run", "--signed-in-only"} {
		t.Run(flag, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.SmokeExit, r.fake.SmokeError = 2, "error: unknown flag: "+flag+"\n"
			steps, ok := r.run(fullBody())
			if s := step(steps, "smoke-run"); !ok || s.Message != "The installed runner has no smoke run yet, so none ran." {
				t.Errorf("ok = %v, message = %q", ok, s.Message)
			}
		})
	}
}

func TestSmokeRunThatEndsWithoutAVerdictWarns(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.SmokeExit, r.fake.SmokeError = 1, "Failed to start transient service unit: no\n"
	steps, ok := r.run(fullBody())
	want := "warning: the smoke run could not run: Failed to start transient service unit: no\n" + smokeAdvice
	if s := step(steps, "smoke-run"); !ok || s.Message != want {
		t.Errorf("ok = %v, message = %q", ok, s.Message)
	}
}

func TestSmokeRunPastItsTimeLimitWarns(t *testing.T) {
	r := newRig(t, "0.7.1")
	now := time.Now()
	r.setup.SetSmokeClock(func() time.Time { return now })
	r.fake.Hook = func(command string) {
		if strings.Contains(command, "check --run") {
			now = now.Add(10 * time.Minute)
		}
	}
	// What the runner prints when systemd ends it.
	r.fake.SmokeExit, r.fake.SmokeOutput = 1, "smoke run of claude passed\nproblem: smoke run of codex failed: interrupted\n"
	steps, ok := r.run(fullBody())
	want := "warning: the smoke run took longer than 10 minutes\nwarning: smoke run of codex failed: interrupted\n" + smokeAdvice
	if s := step(steps, "smoke-run"); !ok || s.Message != want {
		t.Errorf("ok = %v, message = %q", ok, s.Message)
	}
}

// lostRemote loses the connection when the smoke run starts.
type lostRemote struct{ ops.Remote }

func (r lostRemote) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	if strings.Contains(command, "check --run") {
		return ops.Result{}, errors.New("run command: connection lost")
	}
	return r.Remote.Sudo(ctx, command, stdin)
}

func TestLostSmokeRunWarns(t *testing.T) {
	r := newRig(t, "0.7.1")
	steps, ok := r.runOp(t.Context(), func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
		list, err := r.setup.Steps(target, id, fullBody(), r.hostLogin())
		if err != nil {
			return nil, err
		}
		last := &list[len(list)-1]
		apply := last.Apply
		last.Apply = func(ctx context.Context, s *ops.Session) error {
			s.Remote = lostRemote{s.Remote}
			return apply(ctx, s)
		}
		return list, nil
	})
	want := "warning: the smoke run could not run: run command: connection lost\n" + smokeAdvice
	if s := step(steps, "smoke-run"); !ok || s.Message != want {
		t.Errorf("ok = %v, message = %q", ok, s.Message)
	}
}

func TestSmokeRunFailsWhenTheOperationEnds(t *testing.T) {
	r := newRig(t, "0.7.1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.fake.Hook = func(command string) {
		if strings.Contains(command, "check --run") {
			cancel()
		}
	}
	steps, ok := r.runOp(ctx, func(target ops.Target, id uuid.UUID) ([]ops.Step, error) {
		return r.setup.Steps(target, id, fullBody(), r.hostLogin())
	})
	if s := step(steps, "smoke-run"); ok || s.State != gen.HostStepStateFailed || !strings.Contains(s.Message, "the smoke run was stopped") {
		t.Errorf("ok = %v, smoke-run is %s: %q", ok, s.State, s.Message)
	}
}

func TestSmokeRunOfAnUpdateRunsAfterTheRunnerIsEnabled(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.reg.enabled = true
	var enabled []bool
	r.fake.Hook = func(command string) {
		if strings.Contains(command, "check --run") {
			enabled = append(enabled, r.reg.enabled)
		}
	}
	r.fake.SmokeExit, r.fake.SmokeOutput = 1, "problem: smoke run of codex failed: no\n"
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if len(enabled) != 1 || !enabled[0] || !r.reg.enabled {
		t.Errorf("enabled when the smoke run started: %v, after it: %v", enabled, r.reg.enabled)
	}
	if m := step(steps, "smoke-run").Message; !strings.HasPrefix(m, "warning: ") || strings.Contains(m, "stays paused") {
		t.Errorf("message = %q", m)
	}
}

func TestFailedRunnerCheckStartsNoSmokeRun(t *testing.T) {
	r := newRig(t, "0.7.1")
	commands := smokeCommands(r)
	r.fake.CheckFails = "problem: gh is not logged in"
	steps, ok := r.run(fullBody())
	if ok || failedStep(steps).Key != "runner-check" || step(steps, "smoke-run").State != gen.HostStepStateSkipped || len(*commands) != 0 {
		t.Errorf("ok = %v, steps = %+v, commands = %q", ok, steps, *commands)
	}
}

func TestSmokeRunHidesALogin(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := fullBody()
	body.GhToken = ptr("ghp_SMOKE_CANARY_1234567890")
	r.fake.SmokeExit, r.fake.SmokeOutput = 1, "problem: smoke run of codex failed: no\n  token "+*body.GhToken+"\n"
	steps, ok := r.run(body)
	m := step(steps, "smoke-run").Message
	if !ok || strings.Contains(m, "CANARY") || !strings.Contains(m, "token [hidden]") {
		t.Errorf("ok = %v, message = %q", ok, m)
	}
}

// checkCommands records the commands of the check of the runner.
func checkCommands(r *rig) *[]string {
	var commands []string
	r.fake.Hook = func(command string) {
		if strings.Contains(command, "windkraft-runner check --config ") {
			commands = append(commands, command)
		}
	}
	return &commands
}

func TestTheCheckOfTheRunnerRunsLikeTheService(t *testing.T) {
	r := newRig(t, "0.7.1")
	commands := checkCommands(r)
	bothOps(t, r, func(*testing.T, gen.HostStep) {})
	if len(*commands) != 2 {
		t.Fatalf("the check of the runner ran %d times", len(*commands))
	}
	unit := r.fake.Content("/etc/systemd/system/windkraft-runner.service")
	for _, command := range *commands {
		// The command is quoted once more for the shell.
		command = strings.ReplaceAll(command, `'\''`, "'")
		for _, want := range []string{
			"systemd-run --quiet --collect --wait --pipe ",
			"--property='EnvironmentFile=/etc/windkraft-runner/claude.env'",
			"--property='EnvironmentFile=/etc/windkraft-runner/mise.env'",
			"--property='RuntimeMaxSec=600' --property='TimeoutStopSec=30' ",
			"/opt/windkraft-runner/current/windkraft-runner check --config /etc/windkraft-runner/config.yaml",
		} {
			if !strings.Contains(command, want) {
				t.Errorf("the command lacks %q: %s", want, command)
			}
		}
		if strings.Contains(command, "runuser") || strings.Contains(command, "--run ") {
			t.Errorf("command = %s", command)
		}
		for line := range strings.SplitSeq(unit, "\n") {
			for _, key := range []string{"User=", "Environment", "NoNewPrivileges=", "PrivateTmp=", "Protect", "ReadWritePaths=", "Restrict"} {
				if strings.HasPrefix(line, key) && !strings.Contains(command, "--property='"+line+"'") {
					t.Errorf("the command lacks the line %q of the unit", line)
				}
			}
		}
	}
}

// An update gets no login in its request, so it reads the values it has to hide on the host.
func TestUpdateHidesTheLoginsThatOnlyTheHostHas(t *testing.T) {
	const value = "made-up-token-only-the-host-knows"
	for _, c := range []struct {
		name  string
		fail  bool
		print string
	}{
		{name: "the check fails", fail: true, print: "problem: bad token " + value},
		{name: "the check warns", print: "warning: odd token " + value},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rigBeforeUpdate(t)
			// In quotes, which systemd takes away before a program sees the value.
			r.fake.SetContent("/etc/windkraft-runner/claude.env", "CLAUDE_CODE_OAUTH_TOKEN=\""+value+"\"\n")
			if c.fail {
				r.fake.CheckFails = c.print
			} else {
				r.fake.CheckOutput = c.print
			}
			var commands []string
			r.fake.Hook = func(command string) { commands = append(commands, command) }
			steps, _ := r.update(t.Context())
			for _, command := range commands {
				if strings.Contains(command, value) {
					t.Errorf("a command has the value: %s", command)
				}
			}
			for _, s := range steps {
				if strings.Contains(s.Message, value) {
					t.Errorf("step %s has the value: %q", s.Key, s.Message)
				}
			}
			if m := step(steps, "runner-check").Message; !strings.Contains(m, "[hidden]") {
				t.Errorf("runner-check = %q", m)
			}
		})
	}
}

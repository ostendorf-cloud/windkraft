// SPDX-License-Identifier: Elastic-2.0

package ops_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

const (
	debian12 = "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\nVERSION_ID=\"12\"\n"
	disk20G  = "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 100000000 1000 20971520 5% /\n"
)

func goodAnswers() map[string]hoststest.Answer {
	return map[string]hoststest.Answer{
		"cat /etc/os-release": {Out: debian12},
		"uname -m":            {Out: "x86_64\n"},
		"cat /proc/1/comm":    {Out: "systemd\n"},
		"df -Pk /var/lib":     {Out: disk20G},
	}
}

// runCheck runs the system check against a fake machine and returns the steps.
func runCheck(ctx context.Context, answers map[string]hoststest.Answer) ([]gen.HostStep, bool) {
	var last []gen.HostStep
	ok := ops.Run(ctx, ops.CheckSteps(), &ops.Session{Remote: hoststest.New(answers)}, time.Now, func(l []gen.HostStep) { last = append([]gen.HostStep(nil), l...) })
	return last, ok
}

func states(steps []gen.HostStep) string {
	var b strings.Builder
	for _, s := range steps {
		b.WriteString(s.Key + ":" + string(s.State) + " ")
	}
	return strings.TrimSpace(b.String())
}

func TestCheckPasses(t *testing.T) {
	t.Parallel()
	steps, ok := runCheck(t.Context(), goodAnswers())
	if !ok {
		t.Fatalf("check failed: %s", states(steps))
	}
	want := "privileges:succeeded os:succeeded arch:succeeded systemd:succeeded disk:succeeded"
	if got := states(steps); got != want {
		t.Errorf("states = %s", got)
	}
	for _, s := range steps {
		if s.Message == "" || s.StartedAt == nil || s.EndedAt == nil {
			t.Errorf("step %s has no message or times: %+v", s.Key, s)
		}
	}
}

func TestCheckSupportedUbuntu(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"22.04", "24.04", "26.04"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			a := goodAnswers()
			a["cat /etc/os-release"] = hoststest.Answer{Out: "ID=ubuntu\nVERSION_ID=\"" + version + "\"\n"}
			if steps, ok := runCheck(t.Context(), a); !ok {
				t.Errorf("ubuntu %s failed: %s", version, states(steps))
			}
		})
	}
}

func TestCheckFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		change  func(map[string]hoststest.Answer)
		failKey string
		message string
	}{
		{"old debian", func(a map[string]hoststest.Answer) {
			a["cat /etc/os-release"] = hoststest.Answer{Out: "PRETTY_NAME=\"Debian GNU/Linux 11\"\nID=debian\nVERSION_ID=\"11\"\n"}
		}, "os", "not supported"},
		{"interim ubuntu", func(a map[string]hoststest.Answer) {
			a["cat /etc/os-release"] = hoststest.Answer{Out: "PRETTY_NAME=\"Ubuntu 25.10\"\nID=ubuntu\nVERSION_ID=\"25.10\"\n"}
		}, "os", "Ubuntu 22.04, 24.04 or 26.04"},
		{"alpine", func(a map[string]hoststest.Answer) {
			a["cat /etc/os-release"] = hoststest.Answer{Out: "ID=alpine\nVERSION_ID=3.20\n"}
		}, "os", "not supported"},
		{"no os-release", func(a map[string]hoststest.Answer) { a["cat /etc/os-release"] = hoststest.Answer{Code: 1} }, "os", "cannot be read"},
		{"arm 32", func(a map[string]hoststest.Answer) { a["uname -m"] = hoststest.Answer{Out: "armv7l\n"} }, "arch", "armv7l"},
		{"no systemd", func(a map[string]hoststest.Answer) { a["cat /proc/1/comm"] = hoststest.Answer{Out: "sh\n"} }, "systemd", "not the init system"},
		{"small disk", func(a map[string]hoststest.Answer) {
			a["df -Pk /var/lib"] = hoststest.Answer{Out: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1 1 5242880 5% /\n"}
		}, "disk", "Only 5.0 GiB"},
		{"df broken", func(a map[string]hoststest.Answer) { a["df -Pk /var/lib"] = hoststest.Answer{Out: "nonsense"} }, "disk", "cannot be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := goodAnswers()
			tt.change(a)
			steps, ok := runCheck(t.Context(), a)
			if ok {
				t.Fatal("the check passed")
			}
			failed, skipped := 0, 0
			for _, s := range steps {
				if s.State == gen.HostStepStateSkipped {
					skipped++
				}
				if s.State != gen.HostStepStateFailed {
					continue
				}
				failed++
				if s.Key != tt.failKey || !strings.Contains(s.Message, tt.message) {
					t.Errorf("failed step %s: %q, want %s with %q", s.Key, s.Message, tt.failKey, tt.message)
				}
			}
			if failed != 1 {
				t.Errorf("failed = %d: %s", failed, states(steps))
			}
			if tt.failKey != "disk" && skipped == 0 {
				t.Errorf("no later step is skipped: %s", states(steps))
			}
		})
	}
}

func TestCheckOfAnEndedRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	steps, ok := runCheck(ctx, goodAnswers())
	// The first step asks the machine nothing, so the second one is the one that fails.
	if ok || steps[1].State != gen.HostStepStateFailed || !strings.Contains(steps[1].Message, "The step could not run") {
		t.Errorf("os: %s %q", states(steps), steps[1].Message)
	}
}

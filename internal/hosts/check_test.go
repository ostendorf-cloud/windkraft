// SPDX-License-Identifier: Elastic-2.0

package hosts_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
)

type memStore struct{ offered string }

func (m *memStore) Offer(_ context.Context, key string) error { m.offered = key; return nil }

const (
	debian12 = "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\nVERSION_ID=\"12\"\n"
	disk20G  = "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 100000000 1000 20971520 5% /\n"
)

func goodAnswers() map[string]hoststest.Answer {
	return map[string]hoststest.Answer{
		"sudo -n true":        {},
		"cat /etc/os-release": {Out: debian12},
		"uname -m":            {Out: "x86_64\n"},
		"cat /proc/1/comm":    {Out: "systemd\n"},
		"df -Pk /var/lib":     {Out: disk20G},
	}
}

// runCheck runs the system check against a fake host and returns the steps.
func runCheck(t *testing.T, user, pinned string, answers map[string]hoststest.Answer) ([]gen.HostStep, bool, *memStore) {
	t.Helper()
	client := hoststest.NewSigner(t)
	host := hoststest.Start(t, client.PublicKey(), answers)
	if pinned == "host" {
		pinned = host.HostKeyLine()
	}
	store := &memStore{}
	steps := hosts.CheckSteps(hosts.Target{
		Dial:  hosts.DialConfig{Address: host.Addr, Port: host.Port, User: user, Signer: client, Pinned: pinned},
		Store: store,
	})
	var last []gen.HostStep
	sess := &hosts.Session{}
	ok := hosts.Run(t.Context(), steps, sess, time.Now, func(l []gen.HostStep) { last = append([]gen.HostStep(nil), l...) })
	if sess.Remote != nil {
		_ = sess.Remote.Close()
	}
	return last, ok, store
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
	steps, ok, _ := runCheck(t, "admin", "host", goodAnswers())
	if !ok {
		t.Fatalf("check failed: %s", states(steps))
	}
	want := "connect:succeeded privileges:succeeded os:succeeded arch:succeeded systemd:succeeded disk:succeeded"
	if got := states(steps); got != want {
		t.Errorf("states = %s", got)
	}
	for _, s := range steps {
		if s.Message == "" || s.StartedAt == nil || s.EndedAt == nil {
			t.Errorf("step %s has no message or times: %+v", s.Key, s)
		}
	}
}

func TestCheckRootNeedsNoSudo(t *testing.T) {
	t.Parallel()
	a := goodAnswers()
	delete(a, "sudo -n true")
	if steps, ok, _ := runCheck(t, "root", "host", a); !ok {
		t.Errorf("root failed: %s", states(steps))
	}
}

func TestCheckSupportedUbuntu(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"22.04", "24.04", "26.04"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			a := goodAnswers()
			a["cat /etc/os-release"] = hoststest.Answer{Out: "ID=ubuntu\nVERSION_ID=\"" + version + "\"\n"}
			if steps, ok, _ := runCheck(t, "admin", "host", a); !ok {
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
		{"no sudo", func(a map[string]hoststest.Answer) { a["sudo -n true"] = hoststest.Answer{Code: 1} }, "privileges", "without a password"},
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
			steps, ok, _ := runCheck(t, "admin", "host", a)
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

func TestCheckHostKey(t *testing.T) {
	t.Parallel()
	steps, ok, store := runCheck(t, "admin", "", goodAnswers())
	if ok || steps[0].State != "failed" || !strings.Contains(steps[0].Message, "SHA256:") {
		t.Fatalf("unpinned: %s %q", states(steps), steps[0].Message)
	}
	if !strings.HasPrefix(store.offered, "ssh-ed25519 ") {
		t.Errorf("offered key = %q", store.offered)
	}

	other := hoststest.NewSigner(t)
	pinned := strings.TrimSpace(string(hoststest.MarshalKey(other)))
	steps, ok, store = runCheck(t, "admin", pinned, goodAnswers())
	if ok || !strings.Contains(steps[0].Message, "changed") || !strings.Contains(steps[0].Message, "Nothing was sent") {
		t.Fatalf("changed: %s %q", states(steps), steps[0].Message)
	}
	if store.offered != "" {
		t.Error("a changed key was offered for a pin")
	}
}

func TestCheckRefusedLoginAndUnreachable(t *testing.T) {
	t.Parallel()
	host := hoststest.Start(t, hoststest.NewSigner(t).PublicKey(), nil)
	steps := hosts.CheckSteps(hosts.Target{
		Dial:  hosts.DialConfig{Address: host.Addr, Port: host.Port, User: "admin", Signer: hoststest.NewSigner(t), Pinned: host.HostKeyLine()},
		Store: &memStore{},
	})
	var last []gen.HostStep
	hosts.Run(t.Context(), steps, &hosts.Session{}, time.Now, func(l []gen.HostStep) { last = l })
	if last[0].State != "failed" || !strings.Contains(last[0].Message, "authorized_keys of the user admin") {
		t.Errorf("refused login: %q", last[0].Message)
	}

	steps = hosts.CheckSteps(hosts.Target{
		Dial:  hosts.DialConfig{Address: "127.0.0.1", Port: 1, User: "admin", Signer: hoststest.NewSigner(t)},
		Store: &memStore{},
	})
	hosts.Run(t.Context(), steps, &hosts.Session{}, time.Now, func(l []gen.HostStep) { last = l })
	if last[0].State != "failed" || !strings.Contains(last[0].Message, "Cannot connect") {
		t.Errorf("unreachable: %q", last[0].Message)
	}
}

func TestCheckConnectTimeoutAndEndedRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		timeout time.Duration
		ended   bool
		message string
	}{
		{name: "connect timeout", timeout: time.Nanosecond, message: "Cannot connect to 127.0.0.1:1"},
		{name: "ended run", ended: true, message: "The step could not run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			if tt.ended {
				cancel()
			}
			steps := hosts.CheckSteps(hosts.Target{
				Dial:  hosts.DialConfig{Address: "127.0.0.1", Port: 1, User: "admin", Signer: hoststest.NewSigner(t), Timeout: tt.timeout},
				Store: &memStore{},
			})
			var last []gen.HostStep
			hosts.Run(ctx, steps, &hosts.Session{}, time.Now, func(l []gen.HostStep) { last = l })
			if last[0].State != "failed" || !strings.Contains(last[0].Message, tt.message) {
				t.Errorf("connect: %s %q, want failed with %q", last[0].State, last[0].Message, tt.message)
			}
		})
	}
}

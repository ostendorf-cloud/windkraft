// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

func service() *Service {
	return &Service{Server: "https://windkraft.example.com", Version: "1.2.3", Program: "/opt/windkraft-host/1.2.3/windkraft-runner"}
}

func setupForm() *gen.HostSetup {
	return &gen.HostSetup{Agents: &gen.HostSetupAgents{}}
}

func TestTheServiceRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	bad := setupForm()
	line := "a\nb"
	bad.GitName = &line
	login := func(change func(*form.Login)) *hostwire.HostLogin {
		l := form.Login{}
		change(&l)
		return &hostwire.HostLogin{Login: l}
	}
	for name, f := range map[string]*hostwire.HostOperation{
		"a login with a second line": {Kind: "logins", Login: login(func(l *form.Login) { l.GitName.Value = line })},
		"a signing key that is none": {Kind: "logins", Login: login(func(l *form.Login) { l.SigningKey.Value = "no key" })},
		"a plugin with a command": {Kind: "update", Login: login(func(l *form.Login) {
			l.Plugins = []gen.HostSetupPlugin{{Marketplace: "a/b; rm -rf /", Plugin: "p@m"}}
		})},
		"a login during check":   {Kind: "check", Login: &hostwire.HostLogin{}},
		"a bad account":          {Kind: "check", Plugins: &hostwire.PluginPlan{Accounts: []wire.AccountRef{{AgentType: gen.Codex, Login: "../outside"}}}},
		"an unsupported program": {Kind: "update", Plugins: &hostwire.PluginPlan{Accounts: []wire.AccountRef{{AgentType: gen.Antigravity, Login: "work"}}}},
		"a bad requirement":      {Kind: "check", Plugins: &hostwire.PluginPlan{Required: []string{"invalid"}}},
		"a bad source":           {Kind: "update", Plugins: &hostwire.PluginPlan{Entries: []gen.HostSetupPlugin{{Marketplace: "../outside", Plugin: "p@m"}}}},
		"a free command":         {Kind: "exec"},
		"a set-up without form":  {Kind: "setup"},
		"a bad form":             {Kind: "setup", Setup: bad},
		"an unknown kind":        {Kind: "move"},
		"mixed setup":            {Kind: "setup", Setup: &gen.HostSetup{Agents: &gen.HostSetupAgents{}, AddAgent: new(gen.AddClaude)}},
		"add with login":         {Kind: "setup", Setup: &gen.HostSetup{AddAgent: new(gen.AddCodex)}, Login: &hostwire.HostLogin{}},
	} {
		if _, err := service().steps(f, nil); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func run(t *testing.T, s *Service, machine *setuptest.Host, f *hostwire.HostOperation, keys ...string) map[string]gen.HostStep {
	t.Helper()
	steps, err := s.steps(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	var chosen []ops.Step
	for _, key := range keys {
		for _, step := range steps {
			if step.Key == key {
				chosen = append(chosen, step)
			}
		}
	}
	out := map[string]gen.HostStep{}
	ops.Run(t.Context(), chosen, &ops.Session{Remote: fakeRemote{machine}}, time.Now, func(list []gen.HostStep) {
		for _, step := range list {
			out[step.Key] = step
		}
	})
	if len(out) != len(keys) {
		t.Fatalf("steps = %v, want %v", out, keys)
	}
	return out
}

const closedWSL = "[boot]\nsystemd=true\n[automount]\nenabled=false\nmountFsTab=false\n[interop]\nenabled = false # windkraft\nappendWindowsPath=false\n"

func TestWSLKeepsItsNetworkAndMustBeClosed(t *testing.T) {
	t.Parallel()
	s := service()
	s.WSL = true
	machine := setuptest.New()
	machine.WSLConf = closedWSL
	got := run(t, s, machine, &hostwire.HostOperation{Kind: "setup", Setup: setupForm()}, "wsl", "firewall", "ssh")
	for key, step := range got {
		if step.State != gen.HostStepStateSucceeded {
			t.Errorf("%s = %s: %s", key, step.State, step.Message)
		}
	}
	for _, key := range []string{"firewall", "ssh"} {
		if !strings.Contains(got[key].Message, "Not changed in WSL") {
			t.Errorf("%s: %s", key, got[key].Message)
		}
	}
	if machine.TableLoaded || len(machine.Files) != 0 {
		t.Errorf("the network of WSL was changed: %v", machine.Files)
	}

	for name, change := range map[string]func(*setuptest.Host){
		"interop on":    func(h *setuptest.Host) { h.WSLConf = strings.Replace(closedWSL, "enabled = false", "enabled=true", 1) },
		"nothing set":   func(h *setuptest.Host) { h.WSLConf = "" },
		"a drive":       func(h *setuptest.Host) { h.WindowsDrives = "/mnt/c\n" },
		"not restarted": func(h *setuptest.Host) { h.WSLStale = true },
	} {
		machine := setuptest.New()
		machine.WSLConf = closedWSL
		change(machine)
		for _, kind := range []string{"check", "setup"} {
			step := run(t, s, machine, &hostwire.HostOperation{Kind: kind, Setup: setupForm()}, "wsl")["wsl"]
			if step.State != gen.HostStepStateFailed {
				t.Errorf("%s, %s: wsl = %s: %s", name, kind, step.State, step.Message)
			}
		}
	}
}

func TestWSLLeavesTheClockToWindows(t *testing.T) {
	t.Parallel()
	const undo = "sudo systemctl unmask systemd-timesyncd.service && sudo systemctl start systemd-timesyncd.service"
	s := service()
	s.WSL = true
	for name, tt := range map[string]struct {
		load, active string
		noPTP        bool
		// What holds after the step.
		wantLoad, wantActive string
		applied              int
		message              string
	}{
		"active":                  {load: "loaded", active: "active", wantLoad: "masked", wantActive: "inactive", applied: 1, message: undo},
		"installed but stopped":   {load: "loaded", active: "inactive", wantLoad: "masked", wantActive: "inactive", applied: 1, message: undo},
		"no /dev/ptp0":            {load: "loaded", active: "active", noPTP: true, wantLoad: "loaded", wantActive: "active", message: "/dev/ptp0 is missing"},
		"masked but still active": {load: "masked", active: "active", wantLoad: "masked", wantActive: "inactive", applied: 1, message: undo},
		"masked, no /dev/ptp0":    {load: "masked", active: "inactive", noPTP: true, wantLoad: "masked", wantActive: "inactive", message: "already done"},
		"not installed":           {load: "not-found", active: "inactive", wantLoad: "not-found", wantActive: "inactive", message: "not installed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			machine := setuptest.New()
			machine.TimesyncLoad, machine.TimesyncActive, machine.PTP = tt.load, tt.active, !tt.noPTP
			op := &hostwire.HostOperation{Kind: "setup", Setup: setupForm()}
			step := run(t, s, machine, op, "wsl-clock")["wsl-clock"]
			if step.State != gen.HostStepStateSucceeded || !strings.Contains(step.Message, tt.message) {
				t.Errorf("wsl-clock = %s: %s", step.State, step.Message)
			}
			if tt.applied > 0 && strings.Contains(step.Message, "already done") {
				t.Errorf("a step that changed the host says it was done: %s", step.Message)
			}
			if machine.TimesyncLoad != tt.wantLoad || machine.TimesyncActive != tt.wantActive || len(machine.Applied()) != tt.applied {
				t.Errorf("unit = %s, %s after %v", machine.TimesyncLoad, machine.TimesyncActive, machine.Applied())
			}
			again := run(t, s, machine, op, "wsl-clock")["wsl-clock"]
			if again.State != gen.HostStepStateSucceeded || len(machine.Applied()) != tt.applied {
				t.Errorf("a second run: %s: %s, applied %v", again.State, again.Message, machine.Applied())
			}
			if tt.applied > 0 && !strings.Contains(again.Message, "already done") {
				t.Errorf("a second run: %s", again.Message)
			}
		})
	}
}

// lostRemote is a connection that ends before the command answers.
type lostRemote struct{ fakeRemote }

var errLost = errors.New("connection lost")

func (lostRemote) Run(context.Context, string, []byte) (ops.Result, error) {
	return ops.Result{}, errLost
}

func TestWSLReportsAClosedPortThatCanHang(t *testing.T) {
	t.Parallel()
	const guide = "https://docs.windkraft.dev/guides/run-a-runner-on-windows#a-closed-local-port-hangs"
	s := service()
	s.WSL = true
	for name, tt := range map[string]struct {
		route   hoststest.Answer
		lost    bool
		state   gen.HostStepState
		message []string
	}{
		"mirrored": {
			route: hoststest.Answer{Out: "127.0.0.1 via 169.254.73.152 dev loopback0 table 127 src 127.0.0.1 uid 999\n"},
			state: gen.HostStepStateSucceeded, message: []string{"mirrored mode", "about two minutes", "Nothing was changed", guide},
		},
		"inside Linux": {
			route: hoststest.Answer{Out: "local 127.0.0.1 dev lo table local src 127.0.0.1 uid 0\n"},
			state: gen.HostStepStateSucceeded, message: []string{"Connections to 127.0.0.1 stay inside Linux."},
		},
		"no ip": {
			route: hoststest.Answer{Err: "sh: 1: ip: not found\n", Code: 127},
			state: gen.HostStepStateSucceeded, message: []string{"Not checked, because the route to 127.0.0.1 could not be read."},
		},
		"connection lost": {lost: true, state: gen.HostStepStateFailed, message: []string{errLost.Error()}},
	} {
		for _, kind := range []string{"check", "setup"} {
			t.Run(name+", "+kind, func(t *testing.T) {
				t.Parallel()
				machine := setuptest.New()
				machine.LoopbackRoute = tt.route
				var remote ops.Remote = fakeRemote{machine}
				if tt.lost {
					remote = lostRemote{fakeRemote{machine}}
				}
				steps, err := s.steps(&hostwire.HostOperation{Kind: kind, Setup: setupForm()}, nil)
				if err != nil {
					t.Fatal(err)
				}
				i := slices.IndexFunc(steps, func(st ops.Step) bool { return st.Key == "wsl-loopback" })
				if i < 0 {
					t.Fatal("no step wsl-loopback")
				}
				var got gen.HostStep
				ops.Run(t.Context(), steps[i:i+1], &ops.Session{Remote: remote}, time.Now, func(list []gen.HostStep) { got = list[0] })
				if got.State != tt.state {
					t.Errorf("state = %s: %s", got.State, got.Message)
				}
				for _, want := range tt.message {
					if !strings.Contains(got.Message, want) {
						t.Errorf("message %q lacks %q", got.Message, want)
					}
				}
				if len(machine.Applied()) != 0 {
					t.Errorf("applied %v", machine.Applied())
				}
			})
		}
	}
}

func TestOnlyWSLReadsTheRouteOfLoopback(t *testing.T) {
	t.Parallel()
	for _, wsl := range []bool{false, true} {
		s := service()
		s.WSL = wsl
		for _, kind := range []string{"check", "setup", "update"} {
			steps, err := s.steps(&hostwire.HostOperation{Kind: kind, Setup: setupForm()}, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := slices.ContainsFunc(steps, func(st ops.Step) bool { return st.Key == "wsl-loopback" })
			if want := wsl && kind != "update"; got != want {
				t.Errorf("WSL %v, %s: wsl-loopback = %v, want %v", wsl, kind, got, want)
			}
		}
	}
}

func TestOnlyASetUpInWSLTouchesTheClock(t *testing.T) {
	t.Parallel()
	for _, wsl := range []bool{false, true} {
		s := service()
		s.WSL = wsl
		for _, kind := range []string{"setup", "check", "update"} {
			steps, err := s.steps(&hostwire.HostOperation{Kind: kind, Setup: setupForm()}, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := slices.ContainsFunc(steps, func(st ops.Step) bool { return st.Key == "wsl-clock" })
			if want := wsl && kind == "setup"; got != want {
				t.Errorf("WSL %v, %s: wsl-clock = %v, want %v", wsl, kind, got, want)
			}
		}
		steps, err := s.steps(&hostwire.HostOperation{Kind: "remove"}, loginlessRegistrar{})
		if err != nil {
			t.Fatal(err)
		}
		// The steps before it prove that the runner is gone. This one only lists what stays.
		last := steps[len(steps)-1]
		_, message, err := last.Check(t.Context(), &ops.Session{Remote: fakeRemote{setuptest.New()}})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(message, "systemctl unmask systemd-timesyncd.service"); last.Key != "packages-stay" || got != wsl {
			t.Errorf("WSL %v: %s = %s", wsl, last.Key, message)
		}
	}
}

// loginlessRegistrar answers the one call of the step packages-stay.
type loginlessRegistrar struct{ ops.Registrar }

func (loginlessRegistrar) LoginRemoved(context.Context, uuid.UUID) error { return nil }

func TestAMachineWithoutAnSSHServer(t *testing.T) {
	t.Parallel()
	machine := setuptest.New()
	machine.NoSSHD = true
	got := run(t, service(), machine, &hostwire.HostOperation{Kind: "setup", Setup: setupForm()}, "ssh")
	if got["ssh"].State != gen.HostStepStateSucceeded || !strings.Contains(got["ssh"].Message, "No SSH server") {
		t.Errorf("ssh = %+v", got["ssh"])
	}
}

// The token of a host that was deleted while the machine was off is refused at the next connect.
func TestAWithdrawnTokenStopsTheService(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		body  string
		stops bool
	}{
		"the answer of windkraft": {body: `{"code":"unauthenticated","title":"A valid runner token is required","status":401}`, stops: true},
		"a proxy with a sign-in":  {body: "Unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The second attempt ends the run. The limit is only a safety net.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			var tries atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tries.Add(1) == 2 {
					cancel()
				}
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			s := &Service{Server: server.URL, Token: "wkh_test", Version: "1.2.3", Log: slog.New(slog.DiscardHandler)}
			err := s.Run(ctx)
			switch {
			case tt.stops && !errors.Is(err, ErrDeleted):
				t.Fatalf("Run = %v after %d tries, want ErrDeleted", err, tries.Load())
			case !tt.stops && (err != nil || tries.Load() < 2):
				t.Fatalf("Run = %v after %d tries, want it to keep trying", err, tries.Load())
			}
		})
	}
}

// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

const (
	sshdFile     = "/etc/ssh/sshd_config.d/00-windkraft.conf"
	firewallFile = "/etc/windkraft-firewall.nft"
	configFile   = "/etc/windkraft-runner/config.yaml"
)

// publicKeyLine is a line of authorized_keys with a new key and no comment.
func publicKeyLine(t *testing.T) string {
	t.Helper()
	_, public, err := seal.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(public)
	return f[0] + " " + f[1]
}

// accounts puts an admin with sudo and a user without it next to root.
func accounts(f *setuptest.Host) {
	f.Passwd += "admin:x:1000:1000::/home/admin:/bin/bash\nplain:x:1001:1001::/home/plain:/bin/sh\nwindkraft:x:998:998::/var/lib/windkraft:/bin/bash\n"
	f.SudoUsers["admin"] = true
}

const (
	rootKeys  = "/root/.ssh/authorized_keys"
	adminKeys = "/home/admin/.ssh/authorized_keys"
	plainKeys = "/home/plain/.ssh/authorized_keys"
)

func TestHardeningTurnsOffOnlyWhatCannotLockAnyoneOut(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, r *rig)
		// root is the PermitRootLogin of the file, or "" when nothing is written.
		root string
		want string
	}{
		{
			name: "a key on an account with sudo", root: "prohibit-password", want: "key only",
			prepare: func(t *testing.T, r *rig) { r.fake.Keys[adminKeys] = publicKeyLine(t) },
		},
		{
			name: "a key on root only", root: "prohibit-password", want: "key only",
			prepare: func(t *testing.T, r *rig) { r.fake.Keys[rootKeys] = publicKeyLine(t) },
		},
		{
			// It may be left from an earlier release, whose private key is gone.
			name: "only a key with the comment windkraft", want: "A key with the comment windkraft does not count",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys], r.fake.Keys[rootKeys] = publicKeyLine(t)+" windkraft", publicKeyLine(t)+" windkraft"
			},
		},
		{
			name: "the same kind of key with another comment", root: "prohibit-password", want: "key only",
			prepare: func(t *testing.T, r *rig) { r.fake.Keys[rootKeys] = publicKeyLine(t) + " windkraft@laptop" },
		},
		{name: "no key at all", want: "stay as they are"},
		{
			name: "a key on an account without sudo", want: "stay as they are",
			prepare: func(t *testing.T, r *rig) { r.fake.Keys[plainKeys] = publicKeyLine(t) },
		},
		{
			name: "a key of the runner user", want: "stay as they are",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys["/var/lib/windkraft/.ssh/authorized_keys"] = publicKeyLine(t)
			},
		},
		{
			name: "a key bound to a command, as cloud images put on root", want: "stay as they are",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[rootKeys] = `no-port-forwarding,command="echo Please login as admin;exit 142" ` + publicKeyLine(t)
			},
		},
		{
			name: "a root key while root may not log in", want: "PermitRootLogin is no",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[rootKeys] = publicKeyLine(t)
				r.fake.Sshd["permitrootlogin"] = []string{"no"}
			},
		},
		{
			name: "a key on an account with sudo while root may not log in", root: "no", want: "Root login is off",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys], r.fake.Keys[rootKeys] = publicKeyLine(t), publicKeyLine(t)
				r.fake.Sshd["permitrootlogin"] = []string{"no"}
			},
		},
		{
			name: "a key on an account with sudo while root may only run forced commands",
			root: "forced-commands-only", want: "Root logs in only to run the command of a key",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys], r.fake.Keys[rootKeys] = publicKeyLine(t), publicKeyLine(t)
				r.fake.Sshd["permitrootlogin"] = []string{"forced-commands-only"}
			},
		},
		{
			name: "an authorized keys command", want: "authorizedkeyscommand",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys] = publicKeyLine(t)
				r.fake.Sshd["authorizedkeyscommand"] = []string{"/usr/bin/fetch"}
			},
		},
		{
			name: "authentication methods", want: "authenticationmethods",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys] = publicKeyLine(t)
				r.fake.Sshd["authenticationmethods"] = []string{"publickey,password"}
			},
		},
		{
			name: "a trusted certificate authority", want: "certificate authority",
			prepare: func(t *testing.T, r *rig) { r.fake.Keys[adminKeys] = "cert-authority " + publicKeyLine(t) },
		},
		{
			name: "the keys of an account cannot be read", want: "Windkraft cannot tell who else can log in",
			prepare: func(_ *testing.T, r *rig) {
				r.fake.KeyReads[adminKeys] = hoststest.Answer{Code: 1, Err: "cat: Input/output error"}
			},
		},
		{
			name: "sudo says no with an error code", want: "plain (1 key, 1 counts, sudo no)",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[plainKeys] = publicKeyLine(t)
				r.fake.SudoLists["plain"] = hoststest.Answer{Code: 1, Out: "User plain is not allowed to run sudo on host.\n"}
			},
		},
		{
			name: "a failure beside a key that is a way in", root: "prohibit-password", want: "key only",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys] = publicKeyLine(t)
				r.fake.KeyReads[plainKeys] = hoststest.Answer{Code: 1, Err: "cat: Input/output error"}
			},
		},
		{
			// sshd -T does not show what the block asks of one account.
			name: "a Match block that asks an account for more than a key", want: "/etc/ssh/sshd_config.d/50-bob.conf has a Match block",
			prepare: func(t *testing.T, r *rig) {
				r.fake.Keys[adminKeys] = publicKeyLine(t)
				r.fake.MatchFile = "/etc/ssh/sshd_config.d/50-bob.conf"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			accounts(r.fake)
			if tt.prepare != nil {
				tt.prepare(t, r)
			}
			steps, ok := r.run(baseBody())
			if !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			got := r.fake.Content(sshdFile)
			if tt.root == "" {
				if got != "" {
					t.Errorf("a file was written: %q", got)
				}
			} else if !strings.Contains(got, "PasswordAuthentication no\n") || !strings.Contains(got, "KbdInteractiveAuthentication no\n") || !strings.Contains(got, "PermitRootLogin "+tt.root+"\n") {
				t.Errorf("file = %q, want PermitRootLogin %s", got, tt.root)
			}
			if m := step(steps, "ssh").Message; !strings.Contains(m, tt.want) {
				t.Errorf("message = %q, want %q", m, tt.want)
			}
			// A repeat decides the same and changes nothing.
			n := len(r.fake.Applied())
			if steps, ok := r.run(baseBody()); !ok || len(r.fake.Applied()) != n {
				t.Errorf("repeat changed the host or failed: %v %+v", r.fake.Applied(), failedStep(steps))
			}
		})
	}
}

// A machine of an earlier release: the key of the owner and then the one windkraft logged in with,
// on the same account, and an empty file of root.
func TestHardeningClosesPasswordLoginBesideTheKeyOfTheOwner(t *testing.T) {
	r := newRig(t, "0.7.1")
	accounts(r.fake)
	r.fake.Keys[adminKeys], r.fake.Keys[rootKeys] = publicKeyLine(t)+" owner@example.com\n"+publicKeyLine(t)+" windkraft", ""
	r.fake.Sshd["permitrootlogin"] = []string{"yes"}
	steps, ok := r.run(baseBody())
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if got := r.fake.Content(sshdFile); !strings.Contains(got, "PermitRootLogin prohibit-password\n") {
		t.Errorf("file = %q", got)
	}
	if m := step(steps, "ssh").Message; !strings.Contains(m, "Root logs in with a key only") {
		t.Errorf("message = %q", m)
	}
}

func TestTheSSHStepSaysWhatEachAccountGave(t *testing.T) {
	run := func(t *testing.T, prepare func(r *rig)) string {
		t.Helper()
		r := newRig(t, "0.7.1")
		accounts(r.fake)
		prepare(r)
		steps, ok := r.run(baseBody())
		if !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		if got := r.fake.Content(sshdFile); got != "" {
			t.Errorf("a file was written: %q", got)
		}
		return step(steps, "ssh").Message
	}
	check := func(t *testing.T, message string, want, not []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(message, w) {
				t.Errorf("message = %q, want %q", message, w)
			}
		}
		for _, n := range not {
			if strings.Contains(message, n) {
				t.Errorf("message = %q, must not hold %q", message, n)
			}
		}
	}

	t.Run("only a key with the comment of windkraft", func(t *testing.T) {
		line := publicKeyLine(t)
		message := run(t, func(r *rig) { r.fake.Keys[adminKeys] = line + " windkraft" })
		check(t, message,
			[]string{"found no SSH key", "It looked at admin (1 key, 0 count, sudo yes), root (no key) and plain (no key).", "A key with the comment windkraft does not count", "change its comment"},
			[]string{strings.Fields(line)[1]})
	})
	t.Run("a key that does not count for another reason", func(t *testing.T) {
		message := run(t, func(r *rig) { r.fake.Keys[plainKeys] = publicKeyLine(t) + " windkraft" })
		check(t, message, []string{"found no SSH key"}, []string{"comment windkraft"})
	})
	t.Run("a read that fails", func(t *testing.T) {
		line := publicKeyLine(t) + " secret-comment"
		message := run(t, func(r *rig) {
			// The script may have printed keys before it failed.
			r.fake.KeyReads[adminKeys] = hoststest.Answer{Code: 1, Out: line + "\n", Err: "cat: " + strings.Repeat("x", 500) + " Input/output error"}
		})
		check(t, message,
			[]string{"admin (keys not read, exit 1: …", "Input/output error)"},
			[]string{"found no SSH key", strings.Fields(line)[1], "secret-comment", strings.Repeat("x", 200)})
	})
	t.Run("sudo does not answer", func(t *testing.T) {
		message := run(t, func(r *rig) {
			r.fake.Keys[adminKeys] = publicKeyLine(t)
			r.fake.SudoLists["admin"] = hoststest.Answer{Code: 1, Err: "sudo: unable to resolve"}
		})
		check(t, message,
			[]string{"Windkraft cannot tell who else can log in", "admin (1 key, 1 counts, sudo not known, exit 1: sudo: unable to resolve)"},
			[]string{"found no SSH key"})
	})
	t.Run("a file that others can write", func(t *testing.T) {
		message := run(t, func(r *rig) {
			r.fake.KeyReads[adminKeys] = hoststest.Answer{Out: setup.WritableMarker + adminKeys + "\n"}
		})
		check(t, message, []string{"admin (no key, others can write " + adminKeys + ")"}, nil)
	})
	t.Run("many accounts", func(t *testing.T) {
		message := run(t, func(r *rig) {
			for i := range 12 {
				r.fake.Passwd += fmt.Sprintf("user%[1]d:x:%[2]d:%[2]d::/home/user%[1]d:/bin/bash\n", i, 2000+i)
			}
			r.fake.Keys["/home/user11/.ssh/authorized_keys"] = publicKeyLine(t)
		})
		check(t, message, []string{"It looked at user11 (1 key, 1 counts, sudo no), root (no key)", " and 5 more."}, []string{"user10 "})
	})
}

// A Match block can leave passwords on for some logins while sshd -T shows them off.
func TestPasswordLoginIsNotReportedOffBesideAMatchBlock(t *testing.T) {
	r := newRig(t, "0.7.1")
	accounts(r.fake)
	r.fake.Keys[adminKeys] = publicKeyLine(t)
	if steps, ok := r.run(baseBody()); !ok || !strings.Contains(step(steps, "ssh").Message, "Password login is turned off") && r.fake.Content(sshdFile) == "" {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	r.fake.MatchFile = "/etc/ssh/sshd_config"
	steps, ok := r.run(baseBody())
	if !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	message := step(steps, "ssh").Message
	if strings.Contains(message, "Password login is off.") || !strings.Contains(message, "/etc/ssh/sshd_config has a Match block") {
		t.Errorf("message = %q", message)
	}
}

func TestASecondConnectionIsTriedAgainAfterARefusal(t *testing.T) {
	for _, change := range []string{"nft -c -f", "sshd -t"} {
		t.Run(change, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.Keys[rootKeys] = publicKeyLine(t)
			r.fake.Hook = func(c string) {
				if strings.Contains(c, change) {
					r.host.RefuseNextConnections(1)
				}
			}
			steps, ok := r.run(baseBody())
			if !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			if r.fake.Content(sshdFile) == "" || r.fake.Content(firewallFile) == "" {
				t.Errorf("a change was undone: %v", r.fake.History())
			}
		})
	}
}

// A host without Claude Code has no plugin timer, and systemd disables nothing when one of
// several units is missing.
func TestRemoveARunnerThatWasSetUpWithoutClaudeCode(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents.Claude = new(bool)
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	if r.fake.Active || r.fake.Enabled {
		t.Errorf("the service still runs: active %v, enabled %v", r.fake.Active, r.fake.Enabled)
	}
}

func TestClaudeCodeTurnedOffStopsTheUpdateOfThePlugins(t *testing.T) {
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	body := baseBody()
	body.Agents.Claude = new(bool)
	if steps, ok := r.run(body); !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if index(r.fake.History(), "systemctl disable --now windkraft-plugins-update.timer") < 0 {
		t.Errorf("the timer stays enabled: %v", r.fake.History())
	}
	n := len(r.fake.Applied())
	if steps, ok := r.run(body); !ok || len(r.fake.Applied()) != n {
		t.Errorf("a second repeat changed the host or failed: %+v", failedStep(steps))
	}
}

func TestFirewallLeavesEveryPortOfSSHOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		socket string
		ports  []string
		listen []string
		want   string
	}{
		"ssh.socket":           {"Listen=[::]:2222 (Stream)\n", []string{"22"}, []string{"0.0.0.0:22", "[::]:22"}, "tcp dport { 22, 2222 } accept"},
		"a listen address":     {"", []string{"22"}, []string{"10.0.0.2:2200"}, "tcp dport { 22, 2200 } accept"},
		"the ports of sshd -T": {"", []string{"22", "8022"}, nil, "tcp dport { 22, 8022 } accept"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.SSHSocket, r.fake.Sshd["port"], r.fake.Sshd["listenaddress"] = tc.socket, tc.ports, tc.listen
			if steps, ok := r.run(baseBody()); !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			got := r.fake.Content(firewallFile)
			if !strings.Contains(got, tc.want) || !strings.Contains(got, "policy drop;") {
				t.Errorf("rules = %s, want %s", got, tc.want)
			}
		})
	}
}

// index is the place of the first command that holds s.
func index(list []string, s string) int {
	return slices.IndexFunc(list, func(c string) bool { return strings.Contains(c, s) })
}

func TestTheUndoTimerRunsAroundTheChange(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.Keys[rootKeys] = publicKeyLine(t)
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	h := r.fake.History()
	for _, c := range []struct{ name, change string }{{"firewall", "/usr/sbin/nft -f " + firewallFile}, {"ssh", "systemctl reload-or-try-restart ssh"}} {
		// The command that starts the timer holds the text of the undo, so look after it.
		start := index(h, "--unit=windkraft-undo-"+c.name)
		if start < 0 {
			t.Fatalf("%s: no timer in %v", c.name, h)
		}
		change, stop := index(h[start+1:], c.change), slices.Index(h[start+1:], "systemctl stop windkraft-undo-"+c.name+".timer")
		if change < 0 || stop <= change {
			t.Errorf("%s: timer at %d, change at %d, stop at %d in %v", c.name, start, change, stop, h)
		}
	}
	if len(r.fake.Undo) != 0 {
		t.Errorf("a timer is still running: %v", r.fake.Undo)
	}
}

func TestHardeningUndoesWhatDoesNotWork(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(r *rig)
		step    string
		want    []string
		gone    string
	}{
		{
			name: "no second connection after the firewall", step: "firewall", gone: firewallFile,
			want: []string{"a new connection to the server does not work", "The change was undone"},
			prepare: func(r *rig) {
				r.fake.Hook = func(c string) {
					if strings.Contains(c, "nft -c -f") {
						r.host.RefuseConnections(true)
						r.setup.SetReconnect(time.Millisecond, 10*time.Millisecond, 2*time.Second)
					}
				}
			},
		},
		{
			name: "no second connection after sshd", step: "ssh", gone: sshdFile,
			want: []string{"a new connection to the server does not work", "The change was undone"},
			prepare: func(r *rig) {
				r.fake.Hook = func(c string) {
					if strings.Contains(c, "sshd -t") {
						r.host.RefuseConnections(true)
						r.setup.SetReconnect(time.Millisecond, 10*time.Millisecond, 2*time.Second)
					}
				}
			},
		},
		{
			name: "sshd -t fails", step: "ssh", gone: sshdFile, want: []string{"check the settings of sshd failed", "The change was undone"},
			prepare: func(r *rig) { r.fake.SshdTestFails = true },
		},
		{
			name: "another setting wins", step: "ssh", gone: sshdFile,
			want:    []string{"another setting of sshd wins for PasswordAuthentication", "/etc/ssh/sshd_config:12:", "The change was undone"},
			prepare: func(r *rig) { r.fake.SshdWins["passwordauthentication"] = true },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.Keys[rootKeys] = publicKeyLine(t)
			tt.prepare(r)
			steps, ok := r.run(baseBody())
			f := failedStep(steps)
			if ok || f.Key != tt.step {
				t.Fatalf("ok = %v, failed step = %+v", ok, f)
			}
			for _, w := range tt.want {
				if !strings.Contains(f.Message, w) {
					t.Errorf("message = %q, want %q", f.Message, w)
				}
			}
			if r.fake.Exists(tt.gone) {
				t.Errorf("%s is still there", tt.gone)
			}
			if tt.step == "firewall" && r.fake.TableLoaded {
				t.Error("the table is still loaded")
			}
			// No login and no token reached the host.
			if r.reg.calls != 0 {
				t.Error("the runner was registered")
			}
		})
	}
}

func TestUpdatesReportAPendingReboot(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.RebootRequired = true
	steps, ok := r.run(baseBody())
	if !ok || !strings.Contains(step(steps, "security-updates").Message, "A reboot is pending") {
		t.Fatalf("ok = %v, message = %q", ok, step(steps, "security-updates").Message)
	}
	got := r.fake.Content("/etc/apt/apt.conf.d/52windkraft-unattended-upgrades")
	for _, w := range []string{"#clear Unattended-Upgrade::Origins-Pattern;", "label=Debian-Security", `Automatic-Reboot "false"`} {
		if !strings.Contains(got, w) {
			t.Errorf("apt file lacks %q: %s", w, got)
		}
	}
}

func TestSetupWithEachChoiceOfPrograms(t *testing.T) {
	for name, tc := range map[string]gen.HostSetupAgents{
		"none":        {Claude: ptr(false)},
		"claude":      {},
		"codex":       {Claude: ptr(false), Codex: ptr(true)},
		"antigravity": {Claude: ptr(false), Antigravity: ptr(true)},
		"all":         {Claude: ptr(true), Codex: ptr(true), Antigravity: ptr(true)},
	} {
		t.Run(name, func(t *testing.T) {
			claude, codex, agy := tc.Claude == nil || *tc.Claude, tc.Codex != nil && *tc.Codex, tc.Antigravity != nil && *tc.Antigravity
			r := newRig(t, "0.7.1")
			body := baseBody()
			body.Agents, body.AllowedRepositories = &tc, nil
			body.CodexSlots = ptr(3)
			steps, ok := r.run(body)
			if !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			config := r.fake.Content("/etc/windkraft-runner/config.yaml")
			binary := "claude_binary: claude\n"
			if !claude {
				binary = "claude_binary: \"\"\n"
			}
			if !strings.Contains(config, binary) || strings.Contains(config, "allowed_repositories") ||
				strings.Contains(config, "codex_binary") != codex || strings.Contains(config, "antigravity_binary") != agy {
				t.Errorf("config = %s", config)
			}
			for what, got := range map[string]bool{
				"package":        r.fake.HasPackage("claude-code"),
				"apt source":     r.fake.Exists("/etc/apt/sources.list.d/windkraft-claude-code.sources"),
				"settings.json":  r.fake.Exists("/var/lib/windkraft/.claude/settings.json"),
				".claude.json":   r.fake.Exists("/var/lib/windkraft/.claude.json"),
				"plugin timer":   r.fake.Exists("/etc/systemd/system/windkraft-plugins-update.timer"),
				"plugins script": r.fake.Exists("/opt/windkraft-runner/plugins-update"),
			} {
				if got != claude {
					t.Errorf("%s = %v, want %v", what, got, claude)
				}
			}
			for _, p := range []string{"/etc/windkraft-runner/claude.env", "/etc/windkraft-runner/mise.env"} {
				if !r.fake.Exists(p) {
					t.Errorf("%s is missing", p)
				}
			}
			var want []string
			for _, a := range []struct {
				name  string
				is    bool
				slots int
			}{{"claude", claude, 1}, {"codex", codex, 3}, {"antigravity", agy, 1}} {
				if a.is {
					want = append(want, a.name+":"+strconv.Itoa(a.slots))
				}
			}
			var got []string
			for _, c := range r.reg.capacity {
				got = append(got, string(c.AgentType)+":"+strconv.Itoa(c.Slots))
			}
			if !slices.Equal(got, want) {
				t.Errorf("capacity = %v, want %v", got, want)
			}
			message := step(steps, "sign-in").Message
			if strings.Contains(message, "claude auth login") != claude || strings.Contains(message, "codex login") != codex || strings.Contains(message, "agy login") != agy {
				t.Errorf("sign-in = %q", message)
			}
			n := len(r.fake.Applied())
			if steps, ok := r.run(body); !ok || len(r.fake.Applied()) != n {
				t.Errorf("repeat changed the host or failed: %+v", failedStep(steps))
			}
			// An update does not install what the setup left out.
			if steps, ok := r.update(t.Context()); !ok {
				t.Fatalf("update failed: %+v", failedStep(steps))
			}
			if r.fake.HasPackage("claude-code") != claude {
				t.Errorf("the update changed Claude Code: %v", !claude)
			}
		})
	}
}

func TestAnAddedProgramIsRegisteredAgain(t *testing.T) {
	r := newRig(t, "0.7.1")
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	body := baseBody()
	body.Agents.Codex = ptr(true)
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if r.reg.calls != 2 || !slices.ContainsFunc(r.reg.capacity, func(c capacity) bool { return c.AgentType == gen.Codex && c.Slots == 1 }) {
		t.Errorf("calls = %d, capacity = %+v", r.reg.calls, r.reg.capacity)
	}
}

func TestSetupAgainOnAPinnedHostKeepsTheLogins(t *testing.T) {
	r := newRig(t, "0.8.0")
	old := pluginBody("v1.0.0")
	old.GhToken, old.GitName = ptr("ghp_old_token"), ptr("Build Bot")
	if steps, ok := r.run(old); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	before := fileSums(r.fake)
	// The form of today sends neither a repository list nor logins, and names the plugin without a ref.
	body := pluginBody("")
	body.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "acme/skills", Plugin: "skills@market"}}
	body.AllowedRepositories = nil
	steps, ok := r.run(body)
	if !ok {
		t.Fatalf("repeat failed: %+v", failedStep(steps))
	}
	if got := r.fake.Content(configFile); !strings.Contains(got, "allowed_repositories:\n  - acme/shop\n") {
		t.Errorf("the list of the host is gone: %s", got)
	}
	if got := r.fake.Marketplaces["market"]; got != "" {
		t.Errorf("the plugin is still pinned to %q", got)
	}
	after := fileSums(r.fake)
	for path, sum := range before {
		if strings.HasPrefix(path, "/var/lib/windkraft/.config") && cmp.Compare(after[path], sum) != 0 {
			t.Errorf("%s changed", path)
		}
	}
}

// The list limits what can run on a host, so only an explicit empty one removes it.
func TestARepeatKeepsTheRepositoryListUnlessItIsEmptied(t *testing.T) {
	r := newRig(t, "0.7.1")
	setUp := func(list *[]string) string {
		t.Helper()
		body := baseBody()
		body.AllowedRepositories = list
		steps, ok := r.run(body)
		if !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		return step(steps, "register").Message
	}
	const none = "no list of allowed repositories"
	if m := setUp(nil); !strings.Contains(m, none) || strings.Contains(r.fake.Content(configFile), "allowed_repositories") {
		t.Errorf("a new host: message %q, config %s", m, r.fake.Content(configFile))
	}
	const listed = "these repositories only: acme/shop, other."
	if m := setUp(&[]string{"acme/shop", "other"}); !strings.Contains(m, listed) {
		t.Errorf("message = %q", m)
	}
	n := len(r.fake.Applied())
	if m := setUp(nil); !strings.Contains(m, listed) || len(r.fake.Applied()) != n {
		t.Errorf("a repeat without the field: message %q, applied %v", m, r.fake.Applied()[n:])
	}
	if got := r.fake.Content(configFile); !strings.Contains(got, "allowed_repositories:\n  - acme/shop\n  - other\n") {
		t.Errorf("config = %s", got)
	}
	if m := setUp(&[]string{}); !strings.Contains(m, none) || strings.Contains(r.fake.Content(configFile), "allowed_repositories") {
		t.Errorf("an empty list: message %q, config %s", m, r.fake.Content(configFile))
	}
}

// A list that cannot be read must not be dropped.
func TestARepeatStopsAtAListItCannotKeep(t *testing.T) {
	for name, content := range map[string]string{
		"broken YAML":   "allowed_repositories: [acme/shop\n",
		"a wrong entry": "allowed_repositories:\n  - \"acme/shop\\nserver: x\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			if steps, ok := r.run(baseBody()); !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			r.fake.SetContent(configFile, content)
			body := baseBody()
			body.AllowedRepositories = nil
			steps, ok := r.run(body)
			if ok || !strings.Contains(failedStep(steps).Message, configFile) {
				t.Errorf("ok = %v, step = %+v", ok, failedStep(steps))
			}
			if got := r.fake.Content(configFile); got != content {
				t.Errorf("config changed to %s", got)
			}
		})
	}
}

// The host compares the settings of sshd itself: a repeat writes them only when they differ.
func TestARepeatRestoresChangedSettingsOfSSHD(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.fake.Keys[rootKeys] = publicKeyLine(t) // Another way in, so password login is turned off.
	if steps, ok := r.run(baseBody()); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	want := r.fake.Content(sshdFile)
	if want == "" {
		t.Fatal("the setup wrote no settings of sshd")
	}
	// The added line changes nothing sshd reports, so only the comparison of the file sees it.
	for _, content := range []string{want, want + "X11Forwarding yes\n"} {
		r.fake.SetContent(sshdFile, content)
		n := len(r.fake.Applied())
		steps, ok := r.run(baseBody())
		if !ok {
			t.Fatalf("repeat failed: %+v", failedStep(steps))
		}
		wrote := len(r.fake.Applied()) > n
		if wrote != (content != want) || r.fake.Content(sshdFile) != want {
			t.Errorf("with %q: wrote = %v %v, file = %q", content, wrote, r.fake.Applied()[n:], r.fake.Content(sshdFile))
		}
	}
}

func TestTwoPluginsOfOneMarketplaceStayInstalled(t *testing.T) {
	r := newRig(t, "0.7.1")
	two := func(ref string) gen.HostSetup {
		b := baseBody()
		b.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "acme/skills", Ref: ptr(ref), Plugin: "a@market"}, {Marketplace: "acme/skills", Ref: ptr(ref), Plugin: "b@market"}}
		return b
	}
	r.fake.Marketplaces["market"] = "v1.0.0"
	_, _ = r.run(two("v2.0.0"))
	removed := 0
	for _, c := range r.fake.History() {
		if strings.Contains(c, "claude plugin marketplace remove") {
			removed++
		}
	}
	if removed != 1 {
		t.Errorf("the marketplace was removed %d times", removed)
	}
}

func TestPluginsAreNamedOrNone(t *testing.T) {
	r := newRig(t, "0.7.1")
	steps, ok := r.run(baseBody())
	if !ok || !strings.Contains(step(steps, "plugins").Message, "No plugins were named") {
		t.Fatalf("ok = %v, message = %q", ok, step(steps, "plugins").Message)
	}
	script := r.fake.Content("/opt/windkraft-runner/plugins-update")
	for _, w := range []string{"claude plugin marketplace update", "claude plugin list --json", `claude plugin update "$plugin" --scope user`, "@builtin"} {
		if !strings.Contains(script, w) {
			t.Errorf("the script lacks %q: %s", w, script)
		}
	}
}

// A person who only wants a warning for a missing plugin wrote that into the configuration.
func TestARepeatKeepsRequireEnabledPluginsOff(t *testing.T) {
	const off = "require_enabled_plugins: false\n"
	for _, tc := range []struct {
		name, before string
		want         bool
	}{
		{"off", off, true},
		{"on", "require_enabled_plugins: true\n", false},
		{"not set", "log_level: info\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.fake.SetContent(runnerConfig, tc.before)
			steps, ok := r.run(baseBody())
			if !ok {
				t.Fatalf("setup failed: %+v", failedStep(steps))
			}
			c := r.fake.Content(runnerConfig)
			if !strings.Contains(c, "server: ") || strings.Contains(c, off) != tc.want || strings.Contains(c, "require_enabled_plugins") != tc.want {
				t.Errorf("config = %q", c)
			}
			if steps, ok = r.run(baseBody()); !ok || !strings.Contains(step(steps, "register").Message, "already done") {
				t.Errorf("repeat: %+v", step(steps, "register"))
			}
		})
	}
}

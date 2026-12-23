// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const holdClaude = "apt-mark hold claude-code"

func TestSetupHoldsClaudeCode(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	if !r.fake.Held("claude-code") {
		t.Fatal("claude-code is not held after a setup")
	}
	for _, name := range []string{"gh", "mise", "git"} {
		if r.fake.Held(name) {
			t.Errorf("%s is held", name)
		}
	}
	if got := changes(t, r, r.setUp); len(got) > 0 {
		t.Errorf("the second setup changed the host: %v", got)
	}
}

func TestUpdateKeepsClaudeCodeHeld(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prepare func(r *rig)
		version string
	}{
		{"an installed package without a hold gets one", func(r *rig) { r.fake.Unhold("claude-code") }, ""},
		{"a held package moves to a new pin", func(r *rig) { r.setup.BumpClaude() }, "99.0.0-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.setUp()
			want := tt.version
			if want == "" {
				want = r.fake.PackageVersion("claude-code")
			}
			tt.prepare(r)
			var steps []gen.HostStep
			got := changes(t, r, func() {
				var ok bool
				if steps, ok = r.update(t.Context()); !ok {
					t.Fatalf("update failed: %+v", failedStep(steps))
				}
			})
			// A held package is installed: Update must not take the host for one without Claude Code.
			if m := step(steps, "installed").Message; !strings.Contains(m, "claude") {
				t.Errorf("installed = %q", m)
			}
			if !slices.Contains(got, holdClaude) || !r.fake.Held("claude-code") {
				t.Errorf("claude-code is not held again, commands = %v", got)
			}
			if v := r.fake.PackageVersion("claude-code"); v != want {
				t.Errorf("claude-code is at %q, want %q", v, want)
			}
		})
	}
}

func TestHostWithoutClaudeCodeGetsNoHold(t *testing.T) {
	r := newRig(t, "0.7.1")
	body := baseBody()
	body.Agents = gen.HostSetupAgents{Claude: ptr(false), Codex: ptr(true)}
	got := changes(t, r, func() {
		if steps, ok := r.run(body); !ok {
			t.Fatalf("setup failed: %+v", failedStep(steps))
		}
		if steps, ok := r.update(t.Context()); !ok {
			t.Fatalf("update failed: %+v", failedStep(steps))
		}
	})
	if slices.Contains(got, holdClaude) || r.fake.HasPackage("claude-code") {
		t.Errorf("commands = %v", got)
	}
}

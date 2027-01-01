// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
)

func TestStrictRemoveDeletesNothingWithoutTheProof(t *testing.T) {
	pushed, unpushed, unknown := uuid.New(), uuid.New(), uuid.New()
	line := func(id, state, reason string) string {
		return `{"task":"` + id + `","state":"` + state + `","reason":"` + reason + `"}` + "\n"
	}
	tests := []struct {
		name   string
		answer hoststest.Answer
		want   []string
		not    string
	}{
		{"unsaved work", hoststest.Answer{Out: line(pushed.String(), "saved", "") + line(unpushed.String(), "unsaved", "")}, []string{"not pushed: #712"}, "#5"},
		{"work it could not check", hoststest.Answer{Out: line(unknown.String(), "unknown", "git fetch failed")}, []string{"could not be checked", unknown.String(), "git fetch failed"}, ""},
		{"a directory of nobody", hoststest.Answer{Out: line("notes", "unknown", "")}, []string{`"notes"`}, ""},
		{"a state of a later release", hoststest.Answer{Out: line(unpushed.String(), "parked", "")}, []string{"could not be checked: #712"}, ""},
		{"an answer that breaks off", hoststest.Answer{Out: `{"task":"` + unpushed.String()}, []string{"cannot be read"}, ""},
		{"a runner that does not know the command", hoststest.Answer{Code: 1, Err: "error: unknown command"}, []string{"exit 1", "unknown command"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, "0.7.1")
			r.setUp()
			r.reg.tasks = map[uuid.UUID]int64{pushed: 5, unpushed: 712}
			r.fake.WorkSaved = tt.answer
			files := len(r.fake.Files)
			steps, ok := r.removeSaved()
			f := failedStep(steps)
			if ok || f.Key != "unpushed-work" || !strings.Contains(f.Message, "Nothing was deleted and the runner runs again") {
				t.Fatalf("ok = %v, failed = %+v", ok, f)
			}
			for _, want := range tt.want {
				if !strings.Contains(f.Message, want) {
					t.Errorf("message = %q, want %q in it", f.Message, want)
				}
			}
			if tt.not != "" && strings.Contains(f.Message, tt.not) {
				t.Errorf("message = %q names saved work", f.Message)
			}
			if !r.fake.UserExists || len(r.fake.Files) != files || r.reg.cutOffCalls != 0 {
				t.Errorf("something was deleted: user = %v, files = %d of %d, cut off = %d", r.fake.UserExists, len(r.fake.Files), files, r.reg.cutOffCalls)
			}
			if !r.fake.Active {
				t.Error("the runner does not run again")
			}
			if r.reg.enabled {
				t.Error("the runner takes work again")
			}
		})
	}
}

func TestStrictRemoveGoesOnWithTheProofAndRunsAgain(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.WorkSaved = hoststest.Answer{Out: `{"task":"` + uuid.NewString() + `","state":"saved"}` + "\n"}
	steps, ok := r.removeSaved()
	if !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	if r.fake.UserExists || r.reg.cutOffCalls != 1 {
		t.Errorf("user = %v, cut off = %d", r.fake.UserExists, r.reg.cutOffCalls)
	}
	// The runner that gave the proof is gone now.
	r.fake.WorkSaved = hoststest.Answer{Code: 127}
	if steps, ok := r.removeSaved(); !ok {
		t.Fatalf("the second remove failed: %+v", failedStep(steps))
	}
}

func TestStrictRemoveThatStoppedHalfwayContinues(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	id := uuid.New()
	r.reg.tasks = map[uuid.UUID]int64{id: 712}
	r.fake.FailUserdel = 1
	steps, ok := r.removeSaved()
	if f := failedStep(steps); ok || f.Key != "user" || r.reg.cutOffCalls != 0 {
		t.Fatalf("ok = %v, failed = %+v, cut off = %d", ok, f, r.reg.cutOffCalls)
	}

	// The service is gone now, and the work directory still has to be proved.
	r.fake.WorkSaved = hoststest.Answer{Out: `{"task":"` + id.String() + `","state":"unsaved"}` + "\n"}
	steps, ok = r.removeSaved()
	f := failedStep(steps)
	if ok || f.Key != "unpushed-work" || !strings.Contains(f.Message, "not pushed: #712") || !strings.Contains(f.Message, "already deleted its service") {
		t.Fatalf("ok = %v, failed = %+v", ok, f)
	}
	if !r.fake.UserExists || !r.fake.Exists("/var/lib/windkraft") {
		t.Error("the work was deleted without the proof")
	}

	r.fake.WorkSaved = hoststest.Answer{Out: `{"task":"` + id.String() + `","state":"saved"}` + "\n"}
	if steps, ok = r.removeSaved(); !ok {
		t.Fatalf("the last remove failed: %+v", failedStep(steps))
	}
	if r.fake.UserExists || r.reg.cutOffCalls != 1 {
		t.Errorf("user = %v, cut off = %d", r.fake.UserExists, r.reg.cutOffCalls)
	}
}

func TestPlainRemoveDoesNotAskForTheProof(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.WorkSaved = hoststest.Answer{Code: 1}
	if steps, ok := r.remove(); !ok {
		t.Fatalf("remove failed: %+v", failedStep(steps))
	}
	for _, c := range r.host.Commands() {
		if strings.Contains(c, "work-saved") {
			t.Errorf("the plain remove asked: %s", c)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const removeOldCache = "rm -rf -- /var/lib/windkraft/.cache/go-build"

func keys(steps []gen.HostStep) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Key)
	}
	return out
}

func TestSetupAndUpdateRemoveTheOldBuildCache(t *testing.T) {
	r := newRig(t, "0.7.1")
	for name, op := range map[string]func() ([]gen.HostStep, bool){
		"setup":  func() ([]gen.HostStep, bool) { return r.run(baseBody()) },
		"update": func() ([]gen.HostStep, bool) { return r.update(t.Context()) },
	} {
		if name == "update" {
			r.setUp()
		}
		r.fake.OldGoCache = true
		var steps []gen.HostStep
		got := changes(t, r, func() {
			var ok bool
			if steps, ok = op(); !ok {
				t.Fatalf("%s failed: %+v", name, failedStep(steps))
			}
		})
		if !slices.Contains(got, removeOldCache) || r.fake.OldGoCache {
			t.Errorf("%s did not remove the old build cache: %v", name, got)
		}
		if m := step(steps, "old-caches").Message; strings.Contains(m, "already done") {
			t.Errorf("%s: the step did its work and says %q", name, m)
		}
		again, ok := op()
		if !ok {
			t.Fatalf("repeat of %s failed: %+v", name, failedStep(again))
		}
		if m := step(again, "old-caches").Message; !strings.Contains(m, "already done") {
			t.Errorf("repeat of %s: %q", name, m)
		}
	}
}

func TestTheOldBuildCacheStaysWhereRunsMayUseIt(t *testing.T) {
	r := newRig(t, "0.7.1")
	r.setUp()
	r.fake.SetContent(runnerConfig, r.fake.Content(runnerConfig)+allowNoBox)
	r.fake.OldGoCache = true
	steps, ok := r.update(t.Context())
	if !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	if m := step(steps, "old-caches").Message; !r.fake.OldGoCache || !strings.Contains(m, "allows work without a box") {
		t.Errorf("cache there = %t, message %q", r.fake.OldGoCache, m)
	}
}

func TestTheOldBuildCacheStepHasItsPlace(t *testing.T) {
	r := newRig(t, "0.7.1")
	steps, ok := r.run(baseBody())
	if !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	if k := keys(steps); k[slices.Index(k, "old-caches")-1] != "runner-check" {
		t.Errorf("setup steps = %v", k)
	}
	if steps, ok = r.update(t.Context()); !ok {
		t.Fatalf("update failed: %+v", failedStep(steps))
	}
	k := keys(steps)
	if i := slices.Index(k, "old-caches"); k[i-1] != "enable" || k[i+1] != "connected" {
		t.Errorf("update steps = %v", k)
	}
}

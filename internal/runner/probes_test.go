// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func (s *server) waitProbe(id uuid.UUID) wire.ProbeFinished {
	s.t.Helper()
	var got wire.ProbeFinished
	s.waitFor("probe_finished", func() bool {
		for _, f := range s.probeFinished {
			if f.ProbeID == id {
				got = f
				return true
			}
		}
		return false
	})
	return got
}

func newProbe(target, repo string) wire.Probe {
	return wire.Probe{
		Type: wire.TypeProbe, ProbeID: uuid.New(), Kind: "pull_request_merged", Target: target,
		RepositoryURL: repo, TimeoutSecs: 30,
	}
}

func TestHelloOffersProbes(t *testing.T) {
	g := newRig(t)
	g.start()
	g.srv.waitFor("a hello", func() bool { return len(g.srv.conns) > 0 })
	if features := g.srv.current().hello.Features; !slices.Contains(features, wire.FeatureProbes) {
		t.Errorf("features = %v, want %s", features, wire.FeatureProbes)
	}
}

func TestProbeLooksOnceAndAnswers(t *testing.T) {
	g := newRig(t)
	testutil.FakeGH(t, prState("MERGED"), true)
	g.start()
	probe := newProbe("https://github.com/example/shop/pull/5", "https://github.com/example/shop")
	g.srv.send(probe)
	if got := g.srv.waitProbe(probe.ProbeID); !got.OK {
		t.Fatalf("got %+v, want ok", got)
	}

	open := newProbe("https://github.com/example/shop/pull/6", "https://github.com/example/shop")
	testutil.FakeGH(t, prState("OPEN"), true)
	g.srv.send(open)
	if got := g.srv.waitProbe(open.ProbeID); got.OK || got.Detail == "" {
		t.Errorf("an open pull request answered %+v, want not ok with a detail", got)
	}
}

func TestProbeRefusesWhatTheRunnerDoesNotServe(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.Policy = wire.Policy{Repositories: []string{"example"}} })
	dir := testutil.FakeGH(t, prState("MERGED"), true)
	g.start()

	foreign := newProbe("https://github.com/evil/other/pull/5", "https://github.com/evil/other")
	g.srv.send(foreign)
	if got := g.srv.waitProbe(foreign.ProbeID); got.OK || got.Detail == "" {
		t.Errorf("a foreign repository answered %+v", got)
	}

	// A project of this runner may not point the runner at a repository it does not serve.
	crossed := newProbe("https://github.com/evil/other/pull/5", "https://github.com/example/shop")
	g.srv.send(crossed)
	if got := g.srv.waitProbe(crossed.ProbeID); got.OK || got.Detail == "" {
		t.Errorf("a pull request of a foreign repository answered %+v", got)
	}

	invalid := newProbe("https://github.com/example/shop/pull/5", "https://github.com/example/shop")
	invalid.TimeoutSecs = 0
	g.srv.send(invalid)
	if got := g.srv.waitProbe(invalid.ProbeID); got.OK {
		t.Errorf("a probe without a timeout answered %+v", got)
	}
	if _, err := readFile(dir + "/calls.log"); err == nil {
		t.Fatal("gh ran for a refused probe")
	}
}

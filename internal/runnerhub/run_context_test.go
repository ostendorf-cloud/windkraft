// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestFinishedContextReachesTheAPI(t *testing.T) {
	t.Parallel()
	n := int64(4096)
	long := strings.Repeat("x", wire.MaxSkillNameBytes+1)
	for _, tt := range []struct {
		name string
		sent *wire.RunContext
		// want are the three fields of the run as JSON text.
		want []string
	}{
		{"no context", nil, []string{`"brief_bytes":null`, `"plugins":null`, `"skills":null`}},
		{"invalid reading", &wire.RunContext{BriefBytes: &n, Reading: &wire.Reading{Sections: map[string]int64{"/private/path": 4096}}}, []string{`"brief_bytes":4096`}},
		{"unknown", &wire.RunContext{BriefBytes: &n}, []string{`"brief_bytes":4096`, `"plugins":null`, `"skills":null`}},
		{"none", &wire.RunContext{Plugins: []wire.RunPlugin{}, Skills: []string{}}, []string{`"brief_bytes":null`, `"plugins":[]`, `"skills":[]`}},
		{
			"a bad value", &wire.RunContext{BriefBytes: &n, Plugins: []wire.RunPlugin{{ID: "a@m", Version: "1"}}, Skills: []string{long}},
			[]string{`"brief_bytes":4096`, `"plugins":[{"id":"a@m","version":"1"}]`, `"skills":null`},
		},
		{
			"a bad plugin", &wire.RunContext{Plugins: []wire.RunPlugin{{ID: "a\nb"}}, Skills: []string{"go"}},
			[]string{`"plugins":null`, `"skills":["go"]`},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			s := e.seedRun(e.runnerID, "running")
			c, _ := e.connect(wire.Hello{Version: "1"})
			recv(t, e.reports.hellos, "hello")
			frame := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Context: tt.sent, Usage: usageReport(e.clock.Now())}
			finish(t, e, c, frame)
			check := func() {
				t.Helper()
				resp, data := e.get("/v1/sessions/"+s.SessionID.String(), true)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%d %s", resp.StatusCode, data)
				}
				for _, want := range tt.want {
					if !strings.Contains(string(data), want) {
						t.Errorf("the session lacks %s: %s", want, data)
					}
				}
			}
			check()
			if got := e.sessionRun(s).Usage; got == nil || got.Requests != 2 {
				t.Errorf("usage %+v", got)
			}
			// The frame again, with other values, changes nothing.
			if tt.sent != nil {
				other := int64(1)
				frame.Context = &wire.RunContext{BriefBytes: &other, Plugins: []wire.RunPlugin{{ID: "z@m"}}, Skills: []string{"z"}}
				c.sendJSON(frame)
				expect[*wire.FinishedAck](c)
				check()
			}
		})
	}
}

func TestRunContextOfTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Context: &wire.RunContext{Plugins: []wire.RunPlugin{{ID: "a@m", Version: "2"}}}})
	if diff := cmp.Diff(&[]gen.RunPlugin{{Id: "a@m", Version: "2"}}, e.sessionRun(s).Plugins); diff != "" {
		t.Errorf("plugins (-want +got):\n%s", diff)
	}
}

// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A run of an agent that exports its telemetry shows the size of its brief and
// the name of the skill it used.
func TestARunShowsTheSizeOfItsBriefAndItsSkills(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "hang"})
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Use a skill", "description": "export=1"}, http.StatusCreated)
	w.eventually("the export", func() bool {
		sessions := w.sessions(task.Id)
		if len(sessions) != 1 || len(sessions[0].Runs) != 1 {
			return false
		}
		_, output := w.do(http.MethodGet, "/runs/"+sessions[0].Runs[0].Id.String()+"/recording", nil)
		return strings.Contains(string(output), "export status=200")
	})
	post[gen.Run](w, "/runs/"+w.sessions(task.Id)[0].Runs[0].Id.String()+"/stop", nil, http.StatusOK)
	var run gen.Run
	w.eventually("the context of the run", func() bool {
		run = w.sessions(task.Id)[0].Runs[0]
		return run.BriefBytes != nil && run.EndedAt != nil
	})
	if *run.BriefBytes != int64(len(w.brief(1))) {
		t.Errorf("brief_bytes %d, the agent read %d", *run.BriefBytes, len(w.brief(1)))
	}
	end := run.EndedAt.Add(time.Minute)
	summary := get[gen.UsageSummary](w, "/usage/summary?from="+end.Add(-time.Hour).UTC().Format(time.RFC3339)+"&to="+end.UTC().Format(time.RFC3339))
	var total int64
	for _, g := range summary.Reading {
		if strings.HasPrefix(g.Group, "section_") {
			total += g.Bytes
		}
	}
	if total != *run.BriefBytes {
		t.Errorf("section bytes %d, want %d", total, *run.BriefBytes)
	}
	if run.Skills == nil || !slices.Equal(*run.Skills, []string{"skills:go"}) {
		t.Errorf("skills %v", run.Skills)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

type storedLines struct {
	URL            *string
	Added, Removed *int32
}

func TestCheckStoresTheChangedLines(t *testing.T) {
	t.Parallel()
	const url = "https://github.com/example/shop/pull/7"
	for _, action := range []string{"merge_pull_request", "wait_for_merge"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			check := func(key, action string) map[string]any {
				return map[string]any{
					"key": key, "name": key, "type": "check", "check": map[string]any{"action": action},
					"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
				}
			}
			steps := []map[string]any{agentStep("build"), check("ci", "wait_for_ci"), check("merge", "merge_pull_request")}
			w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
			project := e.project("shop", w.Id)
			e.runnerOf("r1", "a", 1, true)
			e.started(project.Id)
			e.tick()
			e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"`+url+`"}`)
			e.tick()
			finish := func(check uuid.UUID, lines engine.ChangedLines) {
				t.Helper()
				if err := e.svc.Reports().CheckFinished(t.Context(), check, e.leaseOfCheck(check), "ok", "", false, &lines); err != nil {
					t.Fatal(err)
				}
			}
			stored := func(check uuid.UUID) (got storedLines) {
				t.Helper()
				if err := e.pool.QueryRow(t.Context(), `SELECT merged_pull_request_url, lines_added, lines_removed FROM checks WHERE id = $1`, check).
					Scan(&got.URL, &got.Added, &got.Removed); err != nil {
					t.Fatal(err)
				}
				return got
			}

			ci := e.hub.checks[0]
			if ci.Action != "wait_for_ci" {
				t.Fatalf("first check = %s", ci.Action)
			}
			finish(ci.CheckID, engine.ChangedLines{Added: 5, Removed: 5})
			if diff := cmp.Diff(storedLines{}, stored(ci.CheckID)); diff != "" {
				t.Errorf("wait_for_ci (-want +got):\n%s", diff)
			}
			e.tick()
			merge := e.hub.checks[len(e.hub.checks)-1]
			if _, err := e.pool.Exec(t.Context(), `UPDATE checks SET action = $2 WHERE id = $1`, merge.CheckID, action); err != nil {
				t.Fatal(err)
			}
			finish(merge.CheckID, engine.ChangedLines{Added: 12, Removed: 0})
			finish(merge.CheckID, engine.ChangedLines{Added: 99, Removed: 99})
			link, added, removed := url, int32(12), int32(0)
			if diff := cmp.Diff(storedLines{&link, &added, &removed}, stored(merge.CheckID)); diff != "" {
				t.Errorf("merge (-want +got):\n%s", diff)
			}
		})
	}
}

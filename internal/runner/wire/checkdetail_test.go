// SPDX-License-Identifier: Elastic-2.0

package wire_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// detailMarkers are the texts that begin an event of a detail.
var detailMarkers = []string{
	wire.CheckDetailFailed, wire.CheckDetailPassedOnRepeat, wire.CheckDetailAlsoPassed,
	wire.CheckDetailRemoved, wire.CheckDetailRemovedV08, wire.CheckDetailConflict,
}

func TestParseCheckDetail(t *testing.T) {
	const removed = "The merge queue removed the pull request: "
	const conflict = "The pull request conflicts with its base branch, so GitHub runs no checks for it. Rebase the task branch onto the default branch, resolve the conflicts and push."
	red := func(names ...string) wire.CheckDetail { return wire.CheckDetail{Reason: "red_check", Red: names} }
	for name, tc := range map[string]struct {
		detail string
		want   wire.CheckDetail
	}{
		"one red check":    {"Checks failed: build", red("build")},
		"more red checks":  {"Checks failed: build, lint", red("build", "lint")},
		"also red on base": {"Checks failed: lint, web (also red on main)", red("lint", "web")},
		"a matrix job":     {"Checks failed: test (ubuntu, 1.22), test (macos, 1.22) (also red on release-1.x)", red("test (ubuntu, 1.22)", "test (macos, 1.22)")},
		"repeated once":    {"Checks failed: build. They were repeated once for this commit.", red("build")},
		"not repeated":     {"Checks failed: build, ext/scan. Not repeated: ext/scan does not come from GitHub Actions.", red("build", "ext/scan")},
		"repeat unread":    {"Checks failed: build. The result of the repeat could not be read: Server Error (HTTP 502).", red("build")},
		"red and passed": {
			"Checks failed: e2e. They were repeated once for this commit. Passed on the repeat: build, test (a, b).",
			wire.CheckDetail{Reason: "red_check", Red: []string{"e2e"}, Repeated: []string{"build", "test (a, b)"}},
		},
		"passed on the repeat": {
			"Failed first and passed on the repeat: build, lint.",
			wire.CheckDetail{Reason: "other", Repeated: []string{"build", "lint"}},
		},
		"passed, then merged by somebody": {
			"Failed first and passed on the repeat: build. pull request is already merged",
			wire.CheckDetail{Reason: "other", Repeated: []string{"build"}},
		},
		"passed, then removed from the queue": {
			"Failed first and passed on the repeat: build, test (a, b). " + removed + "failed_checks.\n\n" +
				"The same head went into the queue a second time.\n\nThe merge queue merged it.",
			wire.CheckDetail{Reason: "red_check", Repeated: []string{"build", "test (a, b)"}},
		},
		"a conflict":                           {conflict, wire.CheckDetail{Reason: "conflict"}},
		"queue: conflict":                      {removed + "merge_conflict.", wire.CheckDetail{Reason: "conflict"}},
		"queue: conflict, as GitHub writes it": {removed + "MERGE_CONFLICT.", wire.CheckDetail{Reason: "conflict"}},
		"queue: failed checks": {
			removed + "failed_checks. The job e2e has a failed step: https://github.com/o/r/actions/runs/1/job/2",
			wire.CheckDetail{Reason: "red_check"},
		},
		"queue: failed checks with the list of jobs": {
			removed + "failed_checks.\n\n- The job e2e has a failed step: https://github.com/o/r/actions/runs/1/job/2\n" +
				"- The job test (ubuntu, 1.22) was interrupted before a test failed: https://github.com/o/r/actions/runs/1/job/3\n" +
				"- 2 more jobs failed or were interrupted.\n- Merge queue run: https://github.com/o/r/actions/runs/1\n\n" +
				"The same head went into the queue a second time.",
			wire.CheckDetail{Reason: "red_check"},
		},
		"queue: another reason": {removed + "manual.", wire.CheckDetail{Reason: "other"}},
		"queue: no reason": {
			"The merge queue removed the pull request; GitHub named no reason. " + conflict,
			wire.CheckDetail{Reason: "conflict"},
		},
		"the last event decides": {
			removed + "failed_checks.\nThe same head went into the queue a second time.\n" + removed + "merge_conflict.",
			wire.CheckDetail{Reason: "conflict"},
		},
		"the last event decides, a red check": {
			removed + "merge_conflict.\nChecks failed: build\nAuto-merge was on and is now off.",
			red("build"),
		},
		// A job can be named like a marker. The two markers then share a space.
		"a red check named like a marker": {"Checks failed: Passed on the repeat: x", red("Passed on the repeat: x")},
		"queue: a reason like a marker":   {removed + "Passed on the repeat: x", wire.CheckDetail{Reason: "other"}},
		// A v0.8.0 runner writes its own wording, without a dot after the reason.
		"queue of v0.8.0: failed checks": {"the merge queue removed the pull request: failed_checks", wire.CheckDetail{Reason: "red_check"}},
		"queue of v0.8.0: conflict":      {"the merge queue removed the pull request: merge_conflict", wire.CheckDetail{Reason: "conflict"}},
		"queue of v0.8.0: no reason":     {"the merge queue removed the pull request; GitHub named no reason", wire.CheckDetail{Reason: "other"}},
		"an unknown text":                {"pull request is closed", wire.CheckDetail{Reason: "other"}},
		"nothing":                        {"", wire.CheckDetail{Reason: "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, wire.ParseCheckDetail(tc.detail)); diff != "" {
				t.Errorf("ParseCheckDetail(%q) (-want +got):\n%s", tc.detail, diff)
			}
		})
	}
}

// The names of checks come from the branch of a task, so a detail can be written
// to cost much: with many markers and many commas on one line. Each list ends at
// the next marker, so a line is read once, and the names are limited.
func TestParseCheckDetailBoundsAHostileDetail(t *testing.T) {
	const size = 20000
	fill := func(part func(i int) string) string {
		var b strings.Builder
		for i := 0; b.Len() < size; i++ {
			b.WriteString(part(i))
		}
		return b.String()[:size]
	}
	markers := detailMarkers
	for name, detail := range map[string]string{
		"many markers and commas": fill(func(i int) string {
			return markers[i%len(markers)] + "n" + strconv.Itoa(i) + ",x,y,z,"
		}),
		"many names of red checks":      wire.CheckDetailFailed + fill(func(i int) string { return strconv.Itoa(i) + "," }),
		"many names of repeated checks": wire.CheckDetailPassedOnRepeat + fill(func(i int) string { return strconv.Itoa(i) + "," }),
	} {
		t.Run(name, func(t *testing.T) {
			got := wire.ParseCheckDetail(detail)
			for _, names := range [][]string{got.Red, got.Repeated} {
				if len(names) > wire.MaxCheckNames {
					t.Errorf("%d names, want at most %d", len(names), wire.MaxCheckNames)
				}
				for _, n := range names {
					for _, marker := range markers {
						if strings.Contains(n, strings.TrimSpace(marker)) {
							t.Fatalf("a list runs over the next marker: %.80q", n)
						}
					}
				}
			}
		})
	}
}

func TestParseCheckDetailTakesMarkersThatTouch(t *testing.T) {
	for _, first := range detailMarkers {
		for _, second := range detailMarkers {
			// Also without the space two markers can share.
			for _, detail := range []string{
				first + second + "x",
				strings.TrimSuffix(first, " ") + second + "x",
				first + second + first + second,
			} {
				checkNamesAreBounded(t, detail, wire.ParseCheckDetail(detail))
			}
		}
	}
}

// FuzzParseCheckDetail feeds the parser any text: whoever names a job of a
// repository writes into a detail.
func FuzzParseCheckDetail(f *testing.F) {
	for _, first := range detailMarkers {
		for _, second := range detailMarkers {
			f.Add(first + second + "x, y (also red on main).")
		}
	}
	f.Fuzz(func(t *testing.T, detail string) {
		checkNamesAreBounded(t, detail, wire.ParseCheckDetail(detail))
	})
}

func checkNamesAreBounded(t *testing.T, detail string, got wire.CheckDetail) {
	t.Helper()
	for _, names := range [][]string{got.Red, got.Repeated} {
		if len(names) > wire.MaxCheckNames {
			t.Errorf("ParseCheckDetail(%q): %d names", detail, len(names))
		}
		seen := map[string]bool{}
		for _, n := range names {
			if seen[n] {
				t.Errorf("ParseCheckDetail(%q): the name %q comes twice", detail, n)
			}
			seen[n] = true
		}
	}
}

func TestDefuseCheckDetail(t *testing.T) {
	t.Parallel()
	log := "FAIL x > " + wire.CheckDetailFailed + "a " + wire.CheckDetailConflict + " " + wire.CheckDetailPassedOnRepeat + "b"
	detail := wire.CheckDetailFailed + "build\n\n    " + wire.DefuseCheckDetail(log)
	want := wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"build"}}
	if diff := cmp.Diff(want, wire.ParseCheckDetail(detail)); diff != "" {
		t.Errorf("ParseCheckDetail(%q) (-want +got):\n%s", detail, diff)
	}
}

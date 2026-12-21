// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

var base = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// waiting makes a row: repo is the repository, age the minutes after base.
func waiting(name, repo string, rank int16, notRan bool, age int) sqlcgen.ListWaitingTasksRow {
	return sqlcgen.ListWaitingTasksRow{
		ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(name)), Repository: repo, PriorityRank: &rank,
		NotRan: notRan, CreatedAt: base.Add(time.Duration(age) * time.Minute),
	}
}

func idsOf(rows []sqlcgen.ListWaitingTasksRow, names map[uuid.UUID]string) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = names[r.ID]
	}
	return strings.Join(out, " ")
}

func TestFairOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		rows       map[string]sqlcgen.ListWaitingTasksRow
		order      []string // the order the rows come from the database
		lastServed map[string]time.Time
		want       string
	}{
		{
			name: "two repositories with three and one tasks alternate",
			rows: map[string]sqlcgen.ListWaitingTasksRow{
				"a1": waiting("a1", "a", 1, true, 1), "a2": waiting("a2", "a", 1, true, 2), "a3": waiting("a3", "a", 1, true, 3),
				"b1": waiting("b1", "b", 1, true, 4),
			},
			order: []string{"a1", "a2", "a3", "b1"},
			want:  "a1 b1 a2 a3",
		},
		{
			name: "priority wins over fairness",
			rows: map[string]sqlcgen.ListWaitingTasksRow{
				"urgent-a": waiting("urgent-a", "a", 0, true, 9), "a1": waiting("a1", "a", 1, true, 1),
				"b1": waiting("b1", "b", 1, true, 2), "b2": waiting("b2", "b", 1, true, 3),
			},
			order:      []string{"urgent-a", "a1", "b1", "b2"},
			lastServed: map[string]time.Time{"a": base.Add(-time.Minute), "b": base.Add(-time.Hour)},
			want:       "urgent-a b1 a1 b2",
		},
		{
			name: "a repository that was never served comes first",
			rows: map[string]sqlcgen.ListWaitingTasksRow{
				"a1": waiting("a1", "a", 1, true, 1), "b1": waiting("b1", "b", 1, true, 2),
			},
			order:      []string{"a1", "b1"},
			lastServed: map[string]time.Time{"a": base.Add(-time.Hour)},
			want:       "b1 a1",
		},
		{
			name: "the repository served least recently comes first",
			rows: map[string]sqlcgen.ListWaitingTasksRow{
				"a1": waiting("a1", "a", 1, true, 1), "b1": waiting("b1", "b", 1, true, 2), "c1": waiting("c1", "c", 1, true, 3),
			},
			order:      []string{"a1", "b1", "c1"},
			lastServed: map[string]time.Time{"a": base.Add(-time.Minute), "b": base.Add(-3 * time.Hour), "c": base.Add(-time.Hour)},
			want:       "b1 c1 a1",
		},
		{
			name: "inside a repository tasks that ran come first, then age",
			rows: map[string]sqlcgen.ListWaitingTasksRow{
				"new-old": waiting("new-old", "a", 1, true, 1), "ran-late": waiting("ran-late", "a", 1, false, 9),
				"new-late": waiting("new-late", "a", 1, true, 5),
			},
			order: []string{"new-old", "new-late", "ran-late"},
			want:  "ran-late new-old new-late",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			names := map[uuid.UUID]string{}
			var rows []sqlcgen.ListWaitingTasksRow
			for _, n := range tt.order {
				r, ok := tt.rows[n]
				if !ok {
					t.Fatalf("no row %s", n)
				}
				names[r.ID] = n
				rows = append(rows, r)
			}
			got := idsOf(fairOrder(rows, tt.lastServed), names)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("order (-want +got):\n%s", diff)
			}
			if len(fairOrder(rows, tt.lastServed)) != len(rows) {
				t.Errorf("fairOrder dropped or doubled a row")
			}
		})
	}
}

func TestFairOrderKeepsEveryRow(t *testing.T) {
	t.Parallel()
	var rows []sqlcgen.ListWaitingTasksRow
	for i := range 40 {
		rows = append(rows, waiting(fmt.Sprintf("t%d", i), fmt.Sprintf("repo-%d", i%7), int16(i%3), i%2 == 0, i))
	}
	out := fairOrder(rows, nil)
	seen := map[uuid.UUID]bool{}
	for _, r := range out {
		seen[r.ID] = true
	}
	if len(out) != len(rows) || len(seen) != len(rows) {
		t.Fatalf("fairOrder returned %d rows (%d different) for %d", len(out), len(seen), len(rows))
	}
}

// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Bounds of the similarity of two titles. They were measured on pairs of tasks
// that were filed twice.
const (
	// similarFrom is the similarity from which a task is listed as similar.
	similarFrom = 0.20
	// duplicateFrom is the similarity from which a task is a likely duplicate.
	duplicateFrom = 0.35
	// maxSimilar is how many similar tasks are listed.
	maxSimilar = 5
)

// trigrams returns the set of trigrams of a title as pg_trgm builds them: the
// words of letters and digits in lower case, each with two spaces in front and
// one behind.
func trigrams(title string) map[string]bool {
	out := map[string]bool{}
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		r := []rune("  " + w + " ")
		for i := 0; i+3 <= len(r); i++ {
			out[string(r[i:i+3])] = true
		}
	}
	return out
}

// similarity is the number of trigrams two sets share divided by the number of
// all their trigrams, from 0 to 1.
func similarity(a, b map[string]bool) float64 {
	shared := 0
	for t := range a {
		if b[t] {
			shared++
		}
	}
	if shared == 0 {
		return 0
	}
	return float64(shared) / float64(len(a)+len(b)-shared)
}

// rankSimilar returns the tasks whose title is similar to title: at most
// maxSimilar, the most alike first, then the newest.
func rankSimilar(title string, rows []sqlcgen.ListOpenTaskTitlesRow) []sqlcgen.ListOpenTaskTitlesRow {
	type scored struct {
		row   sqlcgen.ListOpenTaskTitlesRow
		score float64
	}
	want := trigrams(title)
	var found []scored
	for _, r := range rows {
		if s := similarity(want, trigrams(r.Title)); s >= similarFrom {
			found = append(found, scored{r, s})
		}
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.row.Number, a.row.Number))
	})
	out := make([]sqlcgen.ListOpenTaskTitlesRow, 0, maxSimilar)
	for _, f := range found[:min(len(found), maxSimilar)] {
		out = append(out, f.row)
	}
	return out
}

// SimilarTasks returns the open tasks with a title similar to title, the most
// alike first, with closed also the closed ones that take repeats. A nil project
// means every project. The tasks named in exclude do not count.
func SimilarTasks(ctx context.Context, q *sqlcgen.Queries, title string, project *uuid.UUID, closed bool, exclude ...uuid.UUID) ([]gen.SimilarTask, error) {
	rows, err := q.ListOpenTaskTitles(ctx, sqlcgen.ListOpenTaskTitlesParams{
		// The query needs an array, a nil slice would be NULL.
		ProjectID: project, Closed: closed, ExcludeIds: append([]uuid.UUID{}, exclude...),
	})
	if err != nil {
		return nil, fmt.Errorf("list open task titles: %w", err)
	}
	found := rankSimilar(title, rows)
	out := make([]gen.SimilarTask, 0, len(found))
	for _, r := range found {
		t := gen.SimilarTask{Id: r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, State: gen.TaskState(r.State), PullRequestUrl: r.PullRequestUrl}
		if r.StepKey != nil {
			key := *r.StepKey
			t.StepKey = &key
		}
		out = append(out, t)
	}
	return out, nil
}

// LikelyDuplicate returns the open task of the project whose title is so alike
// that it is likely the same task, or nil.
func LikelyDuplicate(ctx context.Context, q *sqlcgen.Queries, title string, project uuid.UUID, exclude ...uuid.UUID) (*gen.SimilarTask, error) {
	found, err := SimilarTasks(ctx, q, title, &project, false, exclude...)
	if err != nil || len(found) == 0 || similarity(trigrams(title), trigrams(found[0].Title)) < duplicateFrom {
		return nil, err
	}
	return &found[0], nil
}

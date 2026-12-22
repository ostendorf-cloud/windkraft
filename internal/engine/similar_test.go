// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"math"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

func TestSimilarityOfTitles(t *testing.T) {
	t.Parallel()
	const (
		duplicate = "likely duplicate"
		similar   = "similar"
		apart     = "not listed"
	)
	tests := []struct {
		name, fresh, open string
		want              string
		score             float64
	}{
		{"the address of a task", "Give a run the web address of its task", "Put the task's web address into the brief", duplicate, 0.396},
		{"the list of skills", "Add the missing skill list to the brief of the Implement step", "Implement brief refers to a list of skills that it does not have", duplicate, 0.42},
		{"a missing section", "Open PR brief points to a 'Rules of this step' section that is missing", "Implement brief refers to a list of skills that it does not have", similar, 0.21},
		{"two ways to run suites", "Give run hosts a way to run the suites that need PostgreSQL", "Provide a container engine for Implement runs, or say that there is none", apart, 0.15},
		{"equal titles", "Add cursor pagination", "add CURSOR-pagination!", duplicate, 1},
		{"a title without letters", "?! --", "Add cursor pagination", apart, 0},
		{"two titles without letters", "?!", "...", apart, 0},
		{"umlauts", "Übersicht für Läufe ergänzen", "übersicht für läufe ergänzen", duplicate, 1},
		{"an umlaut is its own letter", "Läufe", "Laufe", similar, 0.333},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			score := similarity(trigrams(tt.fresh), trigrams(tt.open))
			if math.Abs(score-tt.score) > 0.015 {
				t.Errorf("similarity = %.3f, want about %.3f", score, tt.score)
			}
			got := apart
			switch {
			case score >= duplicateFrom:
				got = duplicate
			case score >= similarFrom:
				got = similar
			}
			if got != tt.want {
				t.Errorf("%q and %q: %s (%.3f), want %s", tt.fresh, tt.open, got, score, tt.want)
			}
		})
	}
}

func TestRankSimilarPutsTheMostAlikeThenTheNewestFirst(t *testing.T) {
	t.Parallel()
	var rows []sqlcgen.ListOpenTaskTitlesRow
	for i, title := range []string{
		"Add cursor pagination", "Add cursor pagination", "Add cursor pagination to orders", "Add cursor pagination",
		"Add cursor pagination", "Add cursor pagination", "Fix the runner restart",
	} {
		rows = append(rows, sqlcgen.ListOpenTaskTitlesRow{Number: int64(i + 1), Title: title})
	}
	var got []int64
	for _, r := range rankSimilar("Add cursor pagination", rows) {
		got = append(got, r.Number)
	}
	if want := []int64{6, 5, 4, 2, 1}; !slices.Equal(got, want) {
		t.Errorf("ranked %v, want %v", got, want)
	}
}

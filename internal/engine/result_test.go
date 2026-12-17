// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestParseResultRefusesWhatTheDatabaseCannotHold(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, want string
	}{
		{"same question id", `{"outcome":"questions","comment":"c","questions":[{"id":"a","title":"t","body":"b"},{"id":"a","title":"u","body":"c"}]}`, "same id"},
		{"NUL in a text", `{"outcome":"ok","comment":"a\u0000b"}`, "NUL"},
		{"NUL in a nested text", `{"outcome":"ok","comment":"c","new_tasks":[{"title":"a\u0000"}]}`, "NUL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := engine.ParseResult(tt.raw)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseResult error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestParseResultOfBlockedReadsOnlyTheComment(t *testing.T) {
	t.Parallel()
	got, err := engine.ParseResult(`{"outcome":"blocked","comment":"No access.","questions":"nonsense","new_tasks":3}`)
	if err != nil {
		t.Fatalf("ParseResult: %v", err)
	}
	if got.Outcome != "blocked" || got.Comment != "No access." || got.Questions != nil || got.NewTasks != nil {
		t.Errorf("result = %+v", got)
	}
}

func TestPullRequestURLIsCanonical(t *testing.T) {
	t.Parallel()
	pr, err := engine.ParsePullRequestURL("https://github.com/Example/shop-2/pull/17")
	if err != nil {
		t.Fatal(err)
	}
	if got := pr.URL(); got != "https://github.com/Example/shop-2/pull/17" {
		t.Errorf("URL = %q", got)
	}
}

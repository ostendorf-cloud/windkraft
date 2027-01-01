// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"encoding/json"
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

// question wraps one question into a result.
func question(fields string) string {
	return `{"outcome":"questions","comment":"c","questions":[{"id":"q","title":"t","body":"b",` + fields + `}]}`
}

func TestParseResultChecksTheOptionsOfAQuestion(t *testing.T) {
	t.Parallel()
	const two = `"options":[{"label":"A"},{"label":"B","description":"d"}]`
	valid := []struct{ name, raw string }{
		{"an old question without a kind", `{"outcome":"questions","comment":"c","questions":[{"id":"q","title":"t","body":"b","recommended":"x"}]}`},
		{"a text question", question(`"kind":"text","recommended":"x"`)},
		{"a single question", question(`"kind":"single",` + two + `,"recommended_options":["A"],"recommended":"why"`)},
		{"a multiple question", question(`"kind":"multiple",` + two + `,"recommended_options":["A","B"]`)},
		{"a choice without a recommendation", question(`"kind":"single",` + two)},
		{"options written as plain text", question(`"kind":"single","options":["A","B"],"recommended_options":["A"]`)},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := engine.ParseResult(tt.raw); err != nil {
				t.Errorf("ParseResult: %v", err)
			}
		})
	}
	invalid := []struct{ name, raw, want string }{
		{"options on a text question", question(two), "text question"},
		{"options on a question of kind text", question(`"kind":"text",` + two), "text question"},
		{"a recommended option on a text question", question(`"recommended_options":["A"]`), "text question"},
		{"no options on a choice", question(`"kind":"single"`), "2 to 10 options"},
		{"one option", question(`"kind":"single","options":[{"label":"A"}]`), "2 to 10 options"},
		{"duplicate labels", question(`"kind":"single","options":[{"label":"A"},{"label":" A "}]`), "same label"},
		{"a blank label", question(`"kind":"multiple","options":[{"label":"A"},{"label":"  "}]`), "empty label"},
		{"an unknown recommended label", question(`"kind":"single",` + two + `,"recommended_options":["C"]`), "does not have"},
		{"a recommended label twice", question(`"kind":"multiple",` + two + `,"recommended_options":["A","A"]`), "twice"},
		{"two recommended options on single", question(`"kind":"single",` + two + `,"recommended_options":["A","B"]`), "more than one"},
		{"an unknown kind", question(`"kind":"radio",` + two), "kind"},
	}
	for _, tt := range invalid {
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

func TestParseResultRefusesACommentThatSaysNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, outcome, comment string
		refused                bool
	}{
		{"empty", "ok", "", true},
		{"spaces and line breaks", "ok", "  \n\t\n ", true},
		{"placeholder", "ok", "PLACEHOLDER", true},
		{"todo", "ok", "todo", true},
		{"tbd with a full stop and spaces", "ok", " TBD. ", true},
		{"todo with an ellipsis", "ok", "TODO…", true},
		{"a space before the punctuation", "ok", "Todo !..", true},
		{"a blocked result", "blocked", "PLACEHOLDER", true},
		{"a sentence that starts with a filler word", "ok", "TODO: ask for access", false},
		{"a sentence that holds a filler word", "ok", "Replaced the placeholder text.", false},
		{"a short comment", "ok", "ok", false},
		{"done", "ok", "done", false},
		{"punctuation only", "ok", "...", false},
		{"a comment with whitespace around it", "ok", "\n No access. \n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			raw, err := json.Marshal(map[string]string{"outcome": tt.outcome, "comment": tt.comment})
			if err != nil {
				t.Fatal(err)
			}
			got, err := engine.ParseResult(string(raw))
			if tt.refused {
				if err == nil || !strings.Contains(err.Error(), "comment of the result") {
					t.Errorf("ParseResult error = %v, want it to speak of the comment", err)
				}
				return
			}
			if err != nil || got.Comment != tt.comment {
				t.Errorf("ParseResult = %q, %v, want the comment %q unchanged", got.Comment, err, tt.comment)
			}
		})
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

func TestTaskResultBoundary(t *testing.T) {
	t.Parallel()
	const raw = `{"outcome":"blocked","comment":"No access.","ignored":[{"bad\u0000":"\u0000"}]}`
	padded := raw + strings.Repeat(" ", engine.MaxResultBytes-len(raw))
	if got, err := engine.ParseResult(padded); err != nil || got.Comment != "No access." {
		t.Fatalf("blocked = %+v, %v", got, err)
	}
	for _, tc := range []struct{ name, raw, want string }{
		{"too large", padded + " ", "larger than 1 MiB"},
		{"malformed", "{", "not valid JSON"},
		{"key", `{"nested":[{"bad\u0000":1}]}`, "NUL"},
		{"schema", `{"outcome":"ok","comment":["private"]}`, "comment ("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := engine.ParseResult(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}

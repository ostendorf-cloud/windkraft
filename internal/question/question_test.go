// SPDX-License-Identifier: Elastic-2.0

package question_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/question"
)

func ptr[T any](v T) *T { return &v }

var stored = []question.Stored{
	{ID: "q1", Kind: "text", Options: json.RawMessage(`[]`)},
	{ID: "q2", Kind: "single", Options: json.RawMessage(`[{"label":"Invoice"},{"label":"Card"}]`)},
	{ID: "q3", Kind: "multiple", Options: json.RawMessage(`[{"label":"A"},{"label":"B"}]`)},
}

func TestValidateAnswers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		answers   []gen.Answer
		decideAll bool
		fields    []string
		filled    int
	}{
		{"every question answered", []gen.Answer{
			{QuestionId: "q1", Answer: ptr("x")}, {QuestionId: "q2", Selected: &[]string{"Card"}}, {QuestionId: "q3", Selected: &[]string{"A", "B"}},
		}, false, nil, 3},
		{"a missing answer", []gen.Answer{{QuestionId: "q1", Answer: ptr("x")}}, false, []string{"answers"}, 1},
		{"decide all open fills the rest", nil, true, nil, 3},
		{"decide yourself with an answer", []gen.Answer{
			{QuestionId: "q1", Answer: ptr("x"), DecideYourself: ptr(true)},
		}, true, []string{"answers[0].answer"}, 3},
		{"two answers of one question", []gen.Answer{
			{QuestionId: "q1", Answer: ptr("x")}, {QuestionId: "q1", Answer: ptr("y")},
		}, true, []string{"answers[1].question_id"}, 4},
		{"an empty text answer", []gen.Answer{{QuestionId: "q1", Answer: ptr("")}}, true, []string{"answers[0].answer"}, 3},
		{"two options of a single choice", []gen.Answer{
			{QuestionId: "q1", Answer: ptr("x")}, {QuestionId: "q2", Selected: &[]string{"Invoice", "Card"}},
		}, true, []string{"answers[1].selected"}, 3},
		{"an option twice", []gen.Answer{
			{QuestionId: "q1", Answer: ptr("x")}, {QuestionId: "q3", Selected: &[]string{"A", "A"}},
		}, true, []string{"answers[1].selected"}, 3},
		{"multiple with none selected", []gen.Answer{{QuestionId: "q3", NoneSelected: ptr(true)}}, true, nil, 3},
		{"multiple with none selected, an empty list and a note", []gen.Answer{
			{QuestionId: "q3", NoneSelected: ptr(true), Selected: &[]string{}, Answer: ptr("n")},
		}, true, nil, 3},
		{"multiple with a note alone", []gen.Answer{{QuestionId: "q3", Answer: ptr("None of them")}}, true, nil, 3},
		{"multiple with a note of white space", []gen.Answer{{QuestionId: "q3", Answer: ptr(" \n\t")}}, true, []string{"answers[0].selected"}, 3},
		{"multiple untouched", []gen.Answer{{QuestionId: "q3", Selected: &[]string{}}}, true, []string{"answers[0].selected"}, 3},
		{"multiple with none selected false", []gen.Answer{{QuestionId: "q3", NoneSelected: ptr(false)}}, true, []string{"answers[0].selected"}, 3},
		{"none selected with an option", []gen.Answer{
			{QuestionId: "q3", NoneSelected: ptr(true), Selected: &[]string{"A"}},
		}, true, []string{"answers[0].none_selected"}, 3},
		{"none selected on a single choice", []gen.Answer{{QuestionId: "q2", NoneSelected: ptr(true)}}, true, []string{"answers[0].none_selected"}, 3},
		{"none selected on a text", []gen.Answer{{QuestionId: "q1", Answer: ptr("x"), NoneSelected: ptr(true)}}, true, []string{"answers[0].none_selected"}, 3},
		{"none selected with decide yourself", []gen.Answer{
			{QuestionId: "q3", NoneSelected: ptr(true), DecideYourself: ptr(true)},
		}, true, []string{"answers[0].none_selected"}, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			filled, fields, err := question.ValidateAnswers(stored, c.answers, c.decideAll)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range fields {
				got = append(got, f.Field)
			}
			if !slices.Equal(got, c.fields) {
				t.Errorf("fields = %v, want %v", got, c.fields)
			}
			if len(filled) != c.filled {
				t.Errorf("%d answers returned, want %d", len(filled), c.filled)
			}
		})
	}
}

func TestValidateAnswersKeepsTheInput(t *testing.T) {
	t.Parallel()
	given := []gen.Answer{{QuestionId: "q1", Answer: ptr("x")}}
	_, _, _ = question.ValidateAnswers(stored, given, true)
	if len(given) != 1 {
		t.Error("the answers of the caller grew")
	}
}

func TestCheckOptions(t *testing.T) {
	t.Parallel()
	choice := func(kind gen.QuestionKind, labels []string, recommended ...string) gen.Question {
		options := []gen.QuestionOption{}
		for _, l := range labels {
			options = append(options, gen.QuestionOption{Label: l})
		}
		return gen.Question{Id: "q", Kind: &kind, Options: &options, RecommendedOptions: &recommended}
	}
	text := gen.Text
	for name, c := range map[string]struct {
		q  gen.Question
		ok bool
	}{
		"a text question":                    {gen.Question{Id: "q", Kind: &text}, true},
		"a text question with options":       {gen.Question{Id: "q", Kind: &text, Options: &[]gen.QuestionOption{{Label: "a"}}}, false},
		"a choice":                           {choice(gen.Single, []string{"a", "b"}, "a"), true},
		"one option":                         {choice(gen.Single, []string{"a"}), false},
		"the same label twice":               {choice(gen.Multiple, []string{"a", " a "}), false},
		"a recommendation that is no option": {choice(gen.Multiple, []string{"a", "b"}, "c"), false},
		"two recommendations of a single":    {choice(gen.Single, []string{"a", "b"}, "a", "b"), false},
		"two recommendations of a multiple":  {choice(gen.Multiple, []string{"a", "b"}, "a", "b"), true},
		"the same recommendation twice":      {choice(gen.Multiple, []string{"a", "b"}, "a", "a"), false},
	} {
		if msg := question.CheckOptions(c.q); (msg == "") != c.ok {
			t.Errorf("%s: message %q, want ok = %v", name, msg, c.ok)
		}
	}
}

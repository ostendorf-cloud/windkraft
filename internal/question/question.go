// SPDX-License-Identifier: Elastic-2.0

// Package question holds the rules for the questions an agent asks and the
// answers a person gives, shared by the human steps of a task and by the questions
// of the orchestrator.
package question

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Stored is a question as the database holds it.
type Stored struct {
	ID      string
	Kind    string
	Options json.RawMessage
}

// ValidateAnswers checks the answers against the questions. With decideAll each
// question without an answer is left to the agent: the answers returned hold
// those entries. It returns the field errors, which are empty when the answers
// are valid.
func ValidateAnswers(questions []Stored, answers []gen.Answer, decideAll bool) ([]gen.Answer, []gen.FieldError, error) {
	known := map[string]Stored{}
	for _, qu := range questions {
		known[qu.ID] = qu
	}
	answers = slices.Clone(answers)
	if decideAll {
		// This comes before the check that every question has an answer.
		given := map[string]bool{}
		for _, a := range answers {
			given[a.QuestionId] = true
		}
		yes := true
		for _, qu := range questions {
			if !given[qu.ID] {
				answers = append(answers, gen.Answer{QuestionId: qu.ID, DecideYourself: &yes})
			}
		}
	}
	var fields []gen.FieldError
	answered := map[string]bool{}
	for i, a := range answers {
		qu, ok := known[a.QuestionId]
		switch {
		case !ok:
			fields = append(fields, problem.Field(fmt.Sprintf("answers[%d].question_id", i), gen.InvalidFormat))
		case answered[a.QuestionId]:
			fields = append(fields, problem.Field(fmt.Sprintf("answers[%d].question_id", i), gen.NotUnique))
		default:
			fs, err := validateAnswer(i, qu, a)
			if err != nil {
				return nil, nil, err
			}
			fields = append(fields, fs...)
		}
		answered[a.QuestionId] = true
	}
	for _, qu := range questions {
		if !answered[qu.ID] {
			fields = append(fields, problem.Field("answers", gen.Required))
			break
		}
	}
	return answers, fields, nil
}

// CheckOptions applies the rules of the kinds of a question and returns
// the message of the first rule it breaks, or an empty text. The message names
// the question by its id, which the schema limits to safe characters.
func CheckOptions(q gen.Question) string {
	kind := gen.Text
	if q.Kind != nil {
		kind = *q.Kind
	}
	var options []gen.QuestionOption
	if q.Options != nil {
		options = *q.Options
	}
	var recommended []string
	if q.RecommendedOptions != nil {
		recommended = *q.RecommendedOptions
	}
	prefix := "Question " + q.Id + " "
	if kind == gen.Text {
		if len(options) > 0 || len(recommended) > 0 {
			return prefix + "is a text question and has options or recommended options."
		}
		return ""
	}
	if len(options) < 2 || len(options) > 10 {
		return prefix + "needs 2 to 10 options."
	}
	trimmed := make(map[string]bool, len(options))
	labels := make(map[string]bool, len(options))
	for _, o := range options {
		label := strings.TrimSpace(o.Label)
		if label == "" {
			return prefix + "has an option with an empty label."
		}
		if trimmed[label] {
			return prefix + "has two options with the same label."
		}
		trimmed[label] = true
		labels[o.Label] = true
	}
	seen := make(map[string]bool, len(recommended))
	for _, r := range recommended {
		if !labels[r] {
			return prefix + "recommends an option that it does not have."
		}
		if seen[r] {
			return prefix + "recommends an option twice."
		}
		seen[r] = true
	}
	if kind == gen.Single && len(recommended) > 1 {
		return prefix + "is a single choice and recommends more than one option."
	}
	return ""
}

// validateAnswer checks one answer against the kind and the options of its
// question. It reports the fields at the index of the answer.
func validateAnswer(i int, qu Stored, a gen.Answer) ([]gen.FieldError, error) {
	answer, selected := "", []string{}
	if a.Answer != nil {
		answer = *a.Answer
	}
	if a.Selected != nil {
		selected = *a.Selected
	}
	answerField := fmt.Sprintf("answers[%d].answer", i)
	selectedField := fmt.Sprintf("answers[%d].selected", i)
	noneField := fmt.Sprintf("answers[%d].none_selected", i)
	none := a.NoneSelected != nil && *a.NoneSelected
	if a.DecideYourself != nil && *a.DecideYourself {
		// The person leaves the decision to the agent: nothing else may come
		// with it, whatever the kind of the question is.
		var fields []gen.FieldError
		if answer != "" {
			fields = append(fields, problem.Field(answerField, gen.InvalidFormat))
		}
		if len(selected) > 0 {
			fields = append(fields, problem.Field(selectedField, gen.InvalidFormat))
		}
		if none {
			fields = append(fields, problem.Field(noneField, gen.InvalidFormat))
		}
		return fields, nil
	}
	if none && (qu.Kind != string(gen.Multiple) || len(selected) > 0) {
		return []gen.FieldError{problem.Field(noneField, gen.InvalidFormat)}, nil
	}
	if qu.Kind == string(gen.Text) {
		switch {
		case answer == "":
			return []gen.FieldError{problem.Field(answerField, gen.TooShort)}, nil
		case len(selected) > 0:
			return []gen.FieldError{problem.Field(selectedField, gen.InvalidFormat)}, nil
		}
		return nil, nil
	}
	var options []gen.QuestionOption
	if err := json.Unmarshal(qu.Options, &options); err != nil {
		return nil, fmt.Errorf("read options: %w", err)
	}
	labels := make(map[string]bool, len(options))
	for _, o := range options {
		labels[o.Label] = true
	}
	// A multiple choice may have nothing chosen when the person says so, with
	// the field or with a note. An untouched question stays refused.
	if qu.Kind == string(gen.Multiple) && len(selected) == 0 && (none || strings.TrimSpace(answer) != "") {
		return nil, nil
	}
	switch {
	case len(selected) == 0:
		return []gen.FieldError{problem.Field(selectedField, gen.Required)}, nil
	case qu.Kind == string(gen.Single) && len(selected) != 1,
		slices.ContainsFunc(selected, func(l string) bool { return !labels[l] }):
		return []gen.FieldError{problem.Field(selectedField, gen.InvalidFormat)}, nil
	case len(slices.Compact(slices.Sorted(slices.Values(selected)))) != len(selected):
		return []gen.FieldError{problem.Field(selectedField, gen.NotUnique)}, nil
	}
	return nil, nil
}

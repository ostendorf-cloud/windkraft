// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestParseSortResult(t *testing.T) {
	t.Parallel()
	project := uuid.NewString()
	tests := []struct {
		name, raw string
		// wantErr is empty for a valid result, else a part of the message.
		wantErr string
		outcome gen.MessageSortOutcome
	}{
		{"task", `{"outcome":"task","comment":"c","project_id":"` + project + `","title":"T","description":"D","priority":"low"}`, "", gen.MessageSortOutcomeTask},
		{"task without a priority", `{"outcome":"task","comment":"c","project_id":"` + project + `","title":"T","description":"D"}`, "", gen.MessageSortOutcomeTask},
		{"chat", `{"outcome":"chat","comment":"c","title":"T","idea":"I"}`, "", gen.MessageSortOutcomeChat},
		{"continue", `{"outcome":"continue","comment":"c","initiative_number":4,"text":"More"}`, "", gen.MessageSortOutcomeContinue},
		{"blocked", `{"outcome":"blocked","comment":"No idea."}`, "", gen.MessageSortOutcomeBlocked},
		{"blocked with other fields", `{"outcome":"blocked","comment":"No idea.","title":"x"}`, "", gen.MessageSortOutcomeBlocked},
		{"task without a project", `{"outcome":"task","comment":"c","title":"T","description":"D"}`, "needs the field project_id", ""},
		{"task without a description", `{"outcome":"task","comment":"c","project_id":"` + project + `","title":"T"}`, "needs the field description", ""},
		{"chat without an idea", `{"outcome":"chat","comment":"c","title":"T"}`, "needs the field idea", ""},
		{"continue without a text", `{"outcome":"continue","comment":"c","initiative_number":4}`, "needs the field text", ""},
		{"chat with a project", `{"outcome":"chat","comment":"c","title":"T","idea":"I","project_id":"` + project + `"}`, "takes no field project_id", ""},
		{"task with an idea", `{"outcome":"task","comment":"c","project_id":"` + project + `","title":"T","description":"D","idea":"I"}`, "takes no field idea", ""},
		{"unknown field", `{"outcome":"chat","comment":"c","title":"T","idea":"I","approve":true}`, "takes no field approve", ""},
		{"project is no UUID", `{"outcome":"task","comment":"c","project_id":"shop","title":"T","description":"D"}`, "project_id", ""},
		{"nil project", `{"outcome":"task","comment":"c","project_id":"00000000-0000-0000-0000-000000000000","title":"T","description":"D"}`, "project_id", ""},
		{"empty title", `{"outcome":"chat","comment":"c","title":"","idea":"I"}`, "title", ""},
		{"title too long", `{"outcome":"chat","comment":"c","title":"` + strings.Repeat("a", 201) + `","idea":"I"}`, "title", ""},
		{"chat number below one", `{"outcome":"continue","comment":"c","initiative_number":0,"text":"More"}`, "initiative_number", ""},
		{"priority unknown", `{"outcome":"task","comment":"c","project_id":"` + project + `","title":"T","description":"D","priority":"asap"}`, "priority", ""},
		{"outcome unknown", `{"outcome":"approve","comment":"c"}`, "task, chat, continue or blocked", ""},
		{"outcome missing", `{"comment":"c"}`, "task, chat, continue or blocked", ""},
		{"comment missing", `{"outcome":"chat","title":"T","idea":"I"}`, "comment", ""},
		{"comment too long", `{"outcome":"chat","comment":"` + strings.Repeat("a", 20001) + `","title":"T","idea":"I"}`, "comment", ""},
		{"blocked comment too long", `{"outcome":"blocked","comment":"` + strings.Repeat("a", 20001) + `"}`, "comment", ""},
		{"NUL in a text", `{"outcome":"chat","comment":"c","title":"a\u0000b","idea":"I"}`, "NUL", ""},
		{"not JSON", `outcome: task`, "not valid JSON", ""},
		{"not an object", `["task"]`, "does not match", ""},
		{"over a megabyte", `{"outcome":"chat","comment":"c","title":"T","idea":"` + strings.Repeat("a", engine.MaxResultBytes) + `"}`, "larger than 1 MiB", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := engine.ParseSortResult(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseSortResult error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseSortResult: %v", err)
			}
			if got.Outcome != tt.outcome {
				t.Errorf("outcome = %q, want %q", got.Outcome, tt.outcome)
			}
		})
	}
}

func TestParseSortResultKeepsTheFieldsOfTheOutcome(t *testing.T) {
	t.Parallel()
	project := uuid.New()
	got, err := engine.ParseSortResult(`{"outcome":"task","comment":"Why.","project_id":"` + project.String() + `","title":"T","description":"D","priority":"urgent"}`)
	if err != nil {
		t.Fatalf("ParseSortResult: %v", err)
	}
	if got.ProjectId == nil || *got.ProjectId != project || got.Title == nil || *got.Title != "T" || got.Description == nil || *got.Description != "D" ||
		got.Priority == nil || *got.Priority != gen.PriorityUrgent || got.Comment != "Why." {
		t.Errorf("result = %+v", got)
	}
}

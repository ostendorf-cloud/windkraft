// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestParseResultReadsTheReturnReason(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ field, want string }{
		"a finding":         {`,"return_reason":"finding"`, "finding"},
		"a conflict":        {`,"return_reason":"conflict"`, "conflict"},
		"missing":           {"", ""},
		"an unknown one":    {`,"return_reason":"red_check"`, ""},
		"not a text":        {`,"return_reason":7`, ""},
		"null":              {`,"return_reason":null`, ""},
		"with a NUL in it":  {`,"return_reason":"a\u0000"`, ""},
		"with a blank text": {`,"return_reason":""`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := engine.ParseResult(`{"outcome":"changes_requested","comment":"c"` + tc.field + `}`)
			if err != nil {
				t.Fatalf("ParseResult: %v", err)
			}
			reason := ""
			if got.ReturnReason != nil {
				reason = string(*got.ReturnReason)
			}
			if reason != tc.want {
				t.Errorf("reason = %q, want %q", reason, tc.want)
			}
		})
	}
}

func TestReturnReasonIsStoredOnlyForAReturn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ outcome, reason, want string }{
		"a return":          {"changes_requested", "conflict", "conflict"},
		"a forward outcome": {"approved", "finding", ""},
		"blocked":           {"blocked", "finding", ""},
		"none":              {"changes_requested", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := cmd(engine.CmdOutcome)
			c.Outcome, c.ReturnReason, c.Comment = tc.outcome, tc.reason, "c"
			change := decide(t, task("active", "review", "running"), flow(), c)
			got := ""
			for _, comment := range change.Effects.Comments {
				if comment.Kind == "result" && comment.ReturnReason != nil {
					got = *comment.ReturnReason
				}
			}
			if got != tc.want {
				t.Errorf("stored %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCancelAndRejectStoreTheReason(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"", "duplicate", "not_wanted"} {
		c := cmd(engine.CmdCancel)
		c.CancelReason = reason
		got := decide(t, task("new", "", ""), flow(), c).Task.CancelReason
		if (got == nil) != (reason == "") || (got != nil && *got != reason) {
			t.Errorf("cancel with %q stored %v", reason, got)
		}
	}
	respond := func(step, outcome, reason string) (engine.Change, error) {
		tk := task("active", step, "waiting_for_person")
		id := uuid.New()
		tk.OpenRequestID = &id
		c := cmd(engine.CmdRespond)
		c.Response = &engine.Response{RequestID: id, Outcome: outcome, Comment: "No.", CancelReason: reason}
		return engine.Decide(tk, flow(), c)
	}
	change, err := respond("triage_ok", "reject", "duplicate")
	if err != nil || change.Task.State != "canceled" || change.Task.CancelReason == nil || *change.Task.CancelReason != "duplicate" {
		t.Errorf("reject to canceled: %+v, %v", change.Task, err)
	}
	// The reject of a plan goes back to the plan, so it takes no reason.
	_, err = respond("plan_ok", "reject", "duplicate")
	var pe *problem.Error
	if !errors.As(err, &pe) || len(pe.Fields) != 1 || pe.Fields[0].Field != "cancel_reason" {
		t.Errorf("a reason for a reject to Plan: %v", err)
	}
	if change, err := respond("plan_ok", "reject", ""); err != nil || change.Task.CancelReason != nil {
		t.Errorf("a reject to Plan: %+v, %v", change.Task, err)
	}
}

// The reason belongs to a canceled task: a reopened one has none.
func TestReopenForgetsTheCancelReason(t *testing.T) {
	t.Parallel()
	for _, createdBy := range []string{engine.CreatorAgent, engine.CreatorUser} {
		tk := canceled(createdBy)
		reason := "not_wanted"
		tk.CancelReason = &reason
		c := cmd(engine.CmdReopen)
		c.Person = "octocat"
		if got := decide(t, tk, triaged(), c).Task.CancelReason; got != nil {
			t.Errorf("%s: cancel reason = %q after a reopen", createdBy, *got)
		}
	}
}

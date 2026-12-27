// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

var now = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func agent(key string, outcomes ...gen.Outcome) gen.Step {
	return gen.Step{Key: key, Name: key, Type: gen.StepTypeAgent, Agent: &gen.AgentStep{Instruction: "Do it."}, Outcomes: outcomes}
}

func human(key string, kind gen.HumanKind, outcomes ...gen.Outcome) gen.Step {
	return gen.Step{Key: key, Name: key, Type: gen.StepTypeHuman, Human: &gen.HumanStep{Kind: kind}, Outcomes: outcomes}
}

func queue(key string, to string) gen.Step {
	return gen.Step{Key: key, Name: key, Type: gen.StepTypeQueue, Outcomes: []gen.Outcome{{Key: "go", To: to}}}
}

func check(key string, action gen.CheckAction, outcomes ...gen.Outcome) gen.Step {
	return gen.Step{Key: key, Name: key, Type: gen.StepTypeCheck, Check: &gen.CheckStep{Action: action}, Outcomes: outcomes}
}

func o(key, to string) gen.Outcome { return gen.Outcome{Key: key, To: to} }

func skip(s gen.Step) gen.Step {
	yes := true
	s.SkipForUserTasks = &yes
	return s
}

func limit(s gen.Step, n int) gen.Step {
	s.MaxVisits = &n
	return s
}

func skipNoQuestions(s gen.Step) gen.Step {
	yes := true
	s.Human.SkipWithoutQuestions = &yes
	return s
}

// flow is a workflow with every kind of step.
func flow() []gen.Step {
	return []gen.Step{
		skip(agent("triage", o("judged", "next"))),
		skip(human("triage_ok", gen.Approval, o("approve", "next"), o("reject", "canceled"))),
		agent("research", o("questions", "answers"), o("no_questions", "plan")),
		skipNoQuestions(human("answers", gen.Answers, o("answered", "next"))),
		agent("plan", o("planned", "next")),
		human("plan_ok", gen.Approval, o("approve", "next"), o("reject", "plan")),
		queue("ready", "next"),
		agent("implement", o("implemented", "next")),
		limit(agent("review", o("approved", "next"), o("changes_requested", "implement")), 2),
		check("ci", gen.WaitForCi, o("ok", "next"), o("failed", "implement")),
		check("merge", gen.MergePullRequest, o("ok", "next"), o("failed", "implement")),
	}
}

func sp(s string) *string { return &s }

func newID() uuid.UUID { return uuid.New() }

// theRun and theCheck are the run and the check of every task in the tests
// that has one. cmd names them too, so a command is not stale by default.
var (
	theRun   = uuid.New()
	theCheck = uuid.New()
)

func task(state string, step, status string) engine.Task {
	t := engine.Task{
		ID: uuid.New(), ProjectID: uuid.New(), Number: 7, Priority: "normal", CreatedBy: engine.CreatorUser,
		State: state, Visits: map[string]int{}, Failures: map[string]int{},
	}
	if step != "" {
		t.StepKey = sp(step)
	}
	if status != "" {
		t.StepStatus = sp(status)
	}
	switch status {
	case "running":
		t.CurrentRunID = &theRun
	case "checking":
		t.PendingCheckID = &theCheck
	}
	return t
}

func cmd(kind engine.CommandKind) engine.Command {
	return engine.Command{Kind: kind, Now: now, NewID: newID, RunID: &theRun, CheckID: &theCheck}
}

func decide(t *testing.T, tk engine.Task, steps []gen.Step, c engine.Command) engine.Change {
	t.Helper()
	ch, err := engine.Decide(tk, steps, c)
	if err != nil {
		t.Fatalf("Decide(%s): %v", c.Kind, err)
	}
	return ch
}

func isInvalidState(err error) bool {
	var pe *problem.Error
	return errors.As(err, &pe) && pe.Code == gen.InvalidState
}

// at checks that the changed task is active and stands on a step with a status.
func at(t *testing.T, ch engine.Change, step, status string) {
	t.Helper()
	got := ch.Task
	gs, gst := "", ""
	if got.StepKey != nil {
		gs = *got.StepKey
	}
	if got.StepStatus != nil {
		gst = *got.StepStatus
	}
	if got.State != "active" || gs != step || gst != status {
		t.Errorf("task is %s/%s/%s, want active/%s/%s", got.State, gs, gst, step, status)
	}
}

func onHold(t engine.Task) engine.Task {
	t.OnHold = true
	return t
}

// TestActionsMirrorTheContract checks the table of valid actions of "Life of a task".
func TestActionsMirrorTheContract(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		task engine.Task
		want []gen.TaskAction
	}{
		{"new", task("new", "", ""), []gen.TaskAction{gen.Defer, gen.Cancel}},
		{"backlog", task("backlog", "", ""), []gen.TaskAction{gen.Activate, gen.Cancel, gen.Hold}},
		{"held in the backlog", onHold(task("backlog", "", "")), []gen.TaskAction{gen.Activate, gen.Cancel, gen.EndHold}},
		{"active running", task("active", "plan", "running"), []gen.TaskAction{gen.Defer, gen.Cancel}},
		{"active waiting", task("active", "plan", "waiting"), []gen.TaskAction{gen.Defer, gen.Cancel}},
		{"active checking", task("active", "ci", "checking"), []gen.TaskAction{gen.Defer, gen.Cancel}},
		{"active waiting for a person", task("active", "plan_ok", "waiting_for_person"), []gen.TaskAction{gen.Respond, gen.Defer, gen.Cancel, gen.Hold}},
		{"held while waiting for a person", onHold(task("active", "plan_ok", "waiting_for_person")), []gen.TaskAction{gen.Respond, gen.Defer, gen.Cancel, gen.EndHold}},
		{"needs attention", task("needs_attention", "plan", ""), []gen.TaskAction{gen.Retry, gen.Move, gen.Rebind, gen.Defer, gen.Cancel, gen.Hold}},
		{"done", task("done", "", ""), []gen.TaskAction{}},
		{"canceled", task("canceled", "", ""), []gen.TaskAction{gen.Reopen}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, engine.Actions(tt.task)); diff != "" {
				t.Errorf("actions (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEveryCommandInEveryState proves that a command is valid exactly in the
// states the contract names, and answered with invalid_state in every other.
func TestEveryCommandInEveryState(t *testing.T) {
	t.Parallel()

	states := map[string]engine.Task{
		"new":             task("new", "", ""),
		"backlog":         task("backlog", "", ""),
		"active running":  task("active", "plan", "running"),
		"active waiting":  task("active", "plan", "waiting"),
		"active person":   task("active", "plan_ok", "waiting_for_person"),
		"needs_attention": task("needs_attention", "plan", ""),
		"done":            task("done", "", ""),
		"canceled":        task("canceled", "", ""),
	}
	bound := uuid.New()
	waiting := states["active waiting"]
	waiting.RunnerID = &bound
	states["active waiting"] = waiting
	person := states["active person"]
	req := uuid.New()
	person.OpenRequestID = &req

	valid := map[engine.CommandKind][]string{
		engine.CmdStart:    {"new"},
		engine.CmdDefer:    {"new", "active running", "active waiting", "active person", "needs_attention"},
		engine.CmdActivate: {"backlog"},
		engine.CmdCancel:   {"new", "backlog", "active running", "active waiting", "active person", "needs_attention"},
		engine.CmdRetry:    {"needs_attention"},
		engine.CmdMove:     {"needs_attention"},
		engine.CmdRebind:   {"needs_attention"},
		engine.CmdRespond:  {"active person"},
		engine.CmdReopen:   {"canceled"},

		engine.CmdReleaseRunner: {"active waiting"},
	}
	for kind, ok := range valid {
		for name, tk := range states {
			t.Run(string(kind)+" in "+name, func(t *testing.T) {
				if name == "active person" {
					tk = person
				}
				c := cmd(kind)
				c.StepKey = "implement"
				c.ReadAccess = true
				c.Outcome = "planned"
				if tk.StepKey != nil && *tk.StepKey == "plan_ok" {
					c.Outcome = "approve"
				}
				c.Response = &engine.Response{RequestID: req, Outcome: "approve"}
				_, err := engine.Decide(tk, flow(), c)
				switch want := slices.Contains(ok, name); {
				case want && err != nil:
					t.Errorf("valid in %s but failed: %v", name, err)
				case !want && !isInvalidState(err):
					t.Errorf("must be invalid_state in %s, got %v", name, err)
				}
			})
		}
	}
}

func TestStartSkipsStepsOfPeopleAndEntersThemOtherwise(t *testing.T) {
	t.Parallel()

	person := decide(t, task("new", "", ""), flow(), cmd(engine.CmdStart))
	at(t, person, "research", "waiting")
	if len(person.Task.Visits) != 1 || person.Task.Visits["research"] != 1 {
		t.Errorf("a skipped step counted a visit: %v", person.Task.Visits)
	}
	if person.Effects.OpenRequest != nil {
		t.Error("a skipped step created a request")
	}

	agentTask := task("new", "", "")
	agentTask.CreatedBy = engine.CreatorAgent
	ch := decide(t, agentTask, flow(), cmd(engine.CmdStart))
	at(t, ch, "triage", "waiting")
	if ch.Task.Visits["triage"] != 1 {
		t.Errorf("visits = %v", ch.Task.Visits)
	}
}

func TestStartAtTheEntryStepAndPastTheLastStep(t *testing.T) {
	t.Parallel()

	tk := task("new", "", "")
	tk.EntryStepKey = sp("ready")
	ch := decide(t, tk, flow(), cmd(engine.CmdStart))
	at(t, ch, "ready", "waiting")

	// Every step is skipped for a person: the task is done.
	only := []gen.Step{skip(agent("a", o("ok", "next")))}
	ch = decide(t, task("new", "", ""), only, cmd(engine.CmdStart))
	if ch.Task.State != "done" || !ch.Effects.EndSessions {
		t.Errorf("task = %+v, effects = %+v", ch.Task, ch.Effects)
	}
}

func TestQueueLeavesAtOnceWhenTheNextStepIsNoAgentStep(t *testing.T) {
	t.Parallel()

	steps := []gen.Step{queue("q", "gate"), human("gate", gen.Approval, o("approve", "next"), o("reject", "done"))}
	ch := decide(t, task("new", "", ""), steps, cmd(engine.CmdStart))
	at(t, ch, "gate", "waiting_for_person")
	if ch.Effects.OpenRequest == nil {
		t.Fatal("no request opened")
	}

	// A queue before an agent step waits.
	steps = []gen.Step{queue("q", "next"), agent("a", o("ok", "next"))}
	ch = decide(t, task("new", "", ""), steps, cmd(engine.CmdStart))
	at(t, ch, "q", "waiting")
}

func TestHumanStepsCreateRequests(t *testing.T) {
	t.Parallel()

	tk := task("active", "plan", "running")
	tk.CreatedBy = engine.CreatorUser
	c := cmd(engine.CmdOutcome)
	c.Outcome = "planned"
	ch := decide(t, tk, flow(), c)
	at(t, ch, "plan_ok", "waiting_for_person")
	r := ch.Effects.OpenRequest
	if r == nil || r.Kind != "approval" || !slices.Equal(r.Outcomes, []string{"approve", "reject"}) || r.ID == uuid.Nil || r.WithQuestions {
		t.Fatalf("request = %+v", r)
	}
	if ch.Task.OpenRequestID == nil || *ch.Task.OpenRequestID != r.ID || !ch.Effects.Inbox {
		t.Errorf("task = %+v, inbox = %v", ch.Task, ch.Effects.Inbox)
	}
	// The ID is new every time the task enters the step.
	ch2 := decide(t, tk, flow(), c)
	if ch2.Effects.OpenRequest.ID == r.ID {
		t.Error("the request ID repeated")
	}
}

func TestAnswersStepAndItsQuestions(t *testing.T) {
	t.Parallel()
	questions := []gen.Question{{Id: "q1", Title: "t", Body: "b"}}

	t.Run("questions keep and open a request with them", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Questions = "questions", questions
		ch := decide(t, task("active", "research", "running"), flow(), c)
		at(t, ch, "answers", "waiting_for_person")
		if ch.Effects.SetQuestions == nil || len(*ch.Effects.SetQuestions) != 1 || !ch.Effects.OpenRequest.WithQuestions {
			t.Errorf("effects = %+v", ch.Effects)
		}
		if !slices.Equal(ch.Effects.OpenRequest.Outcomes, []string{"answered"}) {
			t.Errorf("outcomes = %v", ch.Effects.OpenRequest.Outcomes)
		}
	})
	t.Run("no questions skip the step", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome = "no_questions"
		ch := decide(t, task("active", "research", "running"), flow(), c)
		at(t, ch, "plan", "waiting")
	})
	t.Run("the outcome questions with none asked still skips the step", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome = "questions"
		ch := decide(t, task("active", "research", "running"), flow(), c)
		at(t, ch, "plan", "waiting")
	})
	t.Run("questions are dropped when the next step is another kind", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Questions = "no_questions", questions
		ch := decide(t, task("active", "research", "running"), flow(), c)
		if ch.Effects.SetQuestions == nil || len(*ch.Effects.SetQuestions) != 0 || ch.Task.QuestionCount != 0 {
			t.Errorf("effects = %+v", ch.Effects)
		}
	})
}

func TestResponseCommentOfChoiceQuestions(t *testing.T) {
	t.Parallel()
	single, multiple := gen.Single, gen.Multiple
	questions := []gen.Question{
		{Id: "q1", Title: "Paging", Body: "Which?", Kind: &single},
		{Id: "q2", Title: "Formats", Body: "Which?", Kind: &multiple},
		{Id: "q3", Title: "Limit", Body: "How many?"},
	}
	list := func(l ...string) *[]string { return &l }
	tests := []struct {
		name    string
		answers []gen.Answer
		want    string
	}{
		{"single", []gen.Answer{{QuestionId: "q1", Selected: list("Cursor")}}, "**Paging**\nWhich?\n\nAnswer: Cursor"},
		{"single with a note", []gen.Answer{{QuestionId: "q1", Selected: list("Cursor"), Answer: sp(" Fast. ")}}, "**Paging**\nWhich?\n\nAnswer: Cursor\nNote: Fast."},
		{"multiple as a list", []gen.Answer{{QuestionId: "q2", Selected: list("A", "B")}}, "**Formats**\nWhich?\n\nAnswer:\n- A\n- B"},
		{"multiple with a note", []gen.Answer{{QuestionId: "q2", Selected: list("A"), Answer: sp("or C")}}, "**Formats**\nWhich?\n\nAnswer:\n- A\nNote: or C"},
		{"text stays as it was", []gen.Answer{{QuestionId: "q3", Answer: sp("50")}}, "**Limit**\nHow many?\n\nAnswer: 50"},
		{"a question that is not kept", []gen.Answer{{QuestionId: "zz", Selected: list("A", "B"), Answer: sp("n")}}, "**zz**: n (A, B)"},
		{"multiple with none", []gen.Answer{{QuestionId: "q2", NoneSelected: new(true)}}, "**Formats**\nWhich?\n\nAnswer: none selected"},
		{"multiple with none and a note", []gen.Answer{{QuestionId: "q2", NoneSelected: new(true), Answer: sp(" later ")}}, "**Formats**\nWhich?\n\nAnswer: none selected\nNote: later"},
		{"multiple with a note alone", []gen.Answer{{QuestionId: "q2", Selected: list(), Answer: sp("None of them")}}, "**Formats**\nWhich?\n\nAnswer: none selected\nNote: None of them"},
		{"none of a question that is not kept", []gen.Answer{{QuestionId: "zz", NoneSelected: new(true)}}, "**zz**: none selected"},
		{"none with a note of a question that is not kept", []gen.Answer{{QuestionId: "zz", NoneSelected: new(true), Answer: sp("n")}}, "**zz**: n (none selected)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tk := task("active", "answers", "waiting_for_person")
			req := uuid.New()
			tk.OpenRequestID = &req
			tk.Questions, tk.QuestionCount = questions, len(questions)
			c := cmd(engine.CmdRespond)
			c.Response = &engine.Response{RequestID: req, Outcome: "answered", Answers: tt.answers}
			ch := decide(t, tk, flow(), c)
			if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Body != tt.want {
				t.Errorf("comments = %+v, want body %q", ch.Effects.Comments, tt.want)
			}
		})
	}
}

func TestResponseCommentOfAnswersLeftToTheAgent(t *testing.T) {
	t.Parallel()
	single, multiple := gen.Single, gen.Multiple
	list := func(l ...string) *[]string { return &l }
	yes := true
	questions := []gen.Question{
		{Id: "q1", Title: "Paging", Body: "Which?", Kind: &single, RecommendedOptions: list("Cursor"), Recommended: sp("Stable under inserts.")},
		{Id: "q2", Title: "Formats", Body: "Which?", Kind: &multiple, RecommendedOptions: list("A", "B")},
		{Id: "q3", Title: "Limit", Body: "How many?", Recommended: sp("50")},
		{Id: "q4", Title: "Plain", Body: "Which?", Kind: &single},
		{Id: "q5", Title: "Free", Body: "What?"},
	}
	tests := []struct {
		id   string
		want string
	}{
		{"q1", "**Paging**\nWhich?\n\nAnswer: The person left this decision to you.\nRecommendation: Cursor (Stable under inserts.)"},
		{"q2", "**Formats**\nWhich?\n\nAnswer: The person left this decision to you.\nRecommendation: A, B"},
		{"q3", "**Limit**\nHow many?\n\nAnswer: The person left this decision to you.\nRecommendation: 50"},
		{"q4", "**Plain**\nWhich?\n\nAnswer: The person left this decision to you."},
		{"q5", "**Free**\nWhat?\n\nAnswer: The person left this decision to you."},
		{"gone", "**gone**\n\nAnswer: The person left this decision to you."},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			t.Parallel()
			tk := task("active", "answers", "waiting_for_person")
			req := uuid.New()
			tk.OpenRequestID = &req
			tk.Questions, tk.QuestionCount = questions, len(questions)
			c := cmd(engine.CmdRespond)
			c.Response = &engine.Response{RequestID: req, Outcome: "answered", Answers: []gen.Answer{{QuestionId: tt.id, DecideYourself: &yes}}}
			ch := decide(t, tk, flow(), c)
			if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Body != tt.want {
				t.Errorf("comments = %+v, want body %q", ch.Effects.Comments, tt.want)
			}
		})
	}
}

func TestRespondRules(t *testing.T) {
	t.Parallel()
	tk := task("active", "plan_ok", "waiting_for_person")
	req := uuid.New()
	tk.OpenRequestID = &req
	user := uuid.New()

	t.Run("approve goes to the next step", func(t *testing.T) {
		c := cmd(engine.CmdRespond)
		c.UserID = &user
		c.Response = &engine.Response{RequestID: req, Outcome: "approve", Comment: "fine"}
		ch := decide(t, tk, flow(), c)
		at(t, ch, "ready", "waiting")
		if ch.Effects.CloseRequest == nil || ch.Effects.CloseRequest.Resolution != "answered" || *ch.Effects.CloseRequest.UserID != user {
			t.Errorf("close = %+v", ch.Effects.CloseRequest)
		}
		if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Kind != "response" || ch.Effects.Comments[0].Body != "fine" {
			t.Errorf("comments = %+v", ch.Effects.Comments)
		}
	})
	t.Run("reject goes back to the plan", func(t *testing.T) {
		c := cmd(engine.CmdRespond)
		c.Response = &engine.Response{RequestID: req, Outcome: "reject", Comment: "no"}
		ch := decide(t, tk, flow(), c)
		at(t, ch, "plan", "waiting")
	})
	t.Run("another request is a conflict", func(t *testing.T) {
		c := cmd(engine.CmdRespond)
		c.Response = &engine.Response{RequestID: uuid.New(), Outcome: "approve"}
		_, err := engine.Decide(tk, flow(), c)
		var pe *problem.Error
		if !errors.As(err, &pe) || pe.Code != gen.Conflict {
			t.Errorf("err = %v", err)
		}
	})
}

func TestChecks(t *testing.T) {
	t.Parallel()
	runner := uuid.New()
	pr := "https://github.com/o/r/pull/1"

	onImplement := func() engine.Task {
		tk := task("active", "implement", "running")
		tk.RunnerID = &runner
		tk.PullRequestURL = &pr
		return tk
	}
	steps := flow()
	steps = append(steps[:9:9], steps[9:]...)

	t.Run("a check step creates the pending check", func(t *testing.T) {
		tk := onImplement()
		tk.StepKey = sp("review")
		c := cmd(engine.CmdOutcome)
		c.Outcome = "approved"
		ch := decide(t, tk, steps, c)
		at(t, ch, "ci", "checking")
		if ch.Effects.OpenCheck == nil || ch.Effects.OpenCheck.Action != "wait_for_ci" || ch.Effects.OpenCheck.RunnerID != runner || ch.Effects.OpenCheck.TimeoutSeconds != 7200 {
			t.Errorf("check = %+v", ch.Effects.OpenCheck)
		}
	})
	t.Run("without a pull request the task needs attention", func(t *testing.T) {
		tk := onImplement()
		tk.StepKey = sp("review")
		tk.PullRequestURL = nil
		c := cmd(engine.CmdOutcome)
		c.Outcome = "approved"
		ch := decide(t, tk, steps, c)
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "check_error" {
			t.Errorf("task = %+v", ch.Task)
		}
	})
	t.Run("a finished check moves on", func(t *testing.T) {
		tk := task("active", "ci", "checking")
		tk.RunnerID, tk.PullRequestURL = &runner, &pr
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Comment = "failed", "red: lint"
		ch := decide(t, tk, steps, c)
		at(t, ch, "implement", "waiting")
		if ch.Effects.CancelCheck != nil {
			t.Error("the check that ended was canceled")
		}
		if ch.Effects.Comments[0].Kind != "result" || ch.Effects.Comments[0].Body != "red: lint" {
			t.Errorf("comments = %+v", ch.Effects.Comments)
		}
	})
	t.Run("next on the last step is done", func(t *testing.T) {
		tk := task("active", "merge", "checking")
		tk.RunnerID = &runner
		c := cmd(engine.CmdOutcome)
		c.Outcome = "ok"
		ch := decide(t, tk, steps, c)
		if ch.Task.State != "done" || !ch.Effects.EndSessions || ch.Effects.Cleanup == nil || *ch.Effects.Cleanup != runner {
			t.Errorf("task = %+v, effects = %+v", ch.Task, ch.Effects)
		}
		// A finished task shows in the inbox without a push.
		if ch.Effects.Inbox {
			t.Error("a finished task asks for a push")
		}
	})
}

func TestMaxVisits(t *testing.T) {
	t.Parallel()

	tk := task("active", "implement", "running")
	tk.Visits["review"] = 2
	c := cmd(engine.CmdOutcome)
	c.Outcome = "implemented"
	ch := decide(t, tk, flow(), c)
	if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "visit_limit" || *ch.Task.StepKey != "review" {
		t.Errorf("task = %+v", ch.Task)
	}
	if ch.Task.AttentionAt == nil || !ch.Effects.Inbox {
		t.Error("no attention time or inbox item")
	}

	tk.Visits["review"] = 1
	ch = decide(t, tk, flow(), c)
	at(t, ch, "review", "waiting")
}

func TestBlockedAndCanceledOutcomes(t *testing.T) {
	t.Parallel()

	t.Run("blocked needs attention with the comment as detail", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Comment = "blocked", "no access to the repository"
		run := theRun
		c.RunID = &run
		ch := decide(t, task("active", "implement", "running"), flow(), c)
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "agent_blocked" || *ch.Task.AttentionDetail != "no access to the repository" {
			t.Errorf("task = %+v", ch.Task)
		}
		if ch.Effects.Comments[0].Kind != "result" || *ch.Effects.Comments[0].Outcome != "blocked" || *ch.Effects.Comments[0].RunID != run {
			t.Errorf("comments = %+v", ch.Effects.Comments)
		}
	})
	t.Run("blocked is only for agent steps", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome = "blocked"
		tk := task("active", "plan_ok", "waiting_for_person")
		if ch := decide(t, tk, flow(), c); ch.Changed {
			t.Errorf("a human step took the outcome blocked: %+v", ch.Task)
		}
	})
	t.Run("an unknown outcome is refused", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		c.Outcome = "nonsense"
		if _, err := engine.Decide(task("active", "implement", "running"), flow(), c); !isInvalidState(err) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("canceled by outcome is a cancel", func(t *testing.T) {
		runner := uuid.New()
		tk := task("active", "triage_ok", "waiting_for_person")
		tk.CreatedBy = engine.CreatorAgent
		req := uuid.New()
		tk.OpenRequestID, tk.RunnerID = &req, &runner
		c := cmd(engine.CmdRespond)
		c.Response = &engine.Response{RequestID: req, Outcome: "reject", Comment: "no"}
		ch := decide(t, tk, flow(), c)
		if ch.Task.State != "canceled" || !ch.Effects.EndSessions || *ch.Effects.Cleanup != runner {
			t.Errorf("task = %+v, effects = %+v", ch.Task, ch.Effects)
		}
	})
}

func TestCancelStopsEverything(t *testing.T) {
	t.Parallel()
	run, check, req, runner := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tk := task("active", "ci", "running")
	tk.CurrentRunID, tk.PendingCheckID, tk.OpenRequestID, tk.RunnerID = &run, &check, &req, &runner
	ch := decide(t, tk, flow(), cmd(engine.CmdCancel))
	fx := ch.Effects
	if ch.Task.State != "canceled" || *fx.StopRun != run || *fx.CancelCheck != check || fx.CloseRequest.ID != req || !fx.EndSessions || *fx.Cleanup != runner {
		t.Errorf("task = %+v, effects = %+v", ch.Task, fx)
	}
	if ch.Task.CurrentRunID != nil || ch.Task.StepStatus != nil {
		t.Errorf("task keeps a run or status: %+v", ch.Task)
	}
}

func TestDeferAndActivateFromEveryState(t *testing.T) {
	t.Parallel()
	run := uuid.New()
	runner := uuid.New()
	pr := "https://github.com/o/r/pull/1"

	tests := []struct {
		name       string
		task       engine.Task
		wantState  string
		wantStatus string
		wantCheck  bool
		wantReq    bool
	}{
		{"new", task("new", "", ""), "new", "", false, false},
		{"active waiting", task("active", "plan", "waiting"), "active", "waiting", false, false},
		{"active running", func() engine.Task { t := task("active", "plan", "running"); t.CurrentRunID = &run; return t }(), "active", "waiting", false, false},
		{"active person", task("active", "plan_ok", "waiting_for_person"), "active", "waiting_for_person", false, true},
		{"active checking", func() engine.Task {
			t := task("active", "ci", "checking")
			t.RunnerID, t.PullRequestURL = &runner, &pr
			return t
		}(), "active", "checking", true, false},
		{"needs attention", func() engine.Task {
			t := task("needs_attention", "plan", "")
			t.AttentionReason = sp("run_failed")
			return t
		}(), "needs_attention", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tk := tt.task
			if tt.wantReq {
				id := uuid.New()
				tk.OpenRequestID = &id
			}
			deferred := decide(t, tk, flow(), cmd(engine.CmdDefer))
			if deferred.Task.State != "backlog" || deferred.Task.DeferredState == nil || *deferred.Task.DeferredState != tt.task.State {
				t.Fatalf("deferred = %+v", deferred.Task)
			}
			if tk.CurrentRunID != nil && (deferred.Effects.StopRun == nil || deferred.Task.CurrentRunID != nil) {
				t.Error("the run was not stopped")
			}
			if deferred.Task.StepKey != tk.StepKey {
				t.Error("the step was not remembered")
			}

			back := decide(t, deferred.Task, flow(), cmd(engine.CmdActivate))
			status := ""
			if back.Task.StepStatus != nil {
				status = *back.Task.StepStatus
			}
			if back.Task.State != tt.wantState || status != tt.wantStatus || back.Task.DeferredState != nil {
				t.Errorf("activated = %s/%s deferred %v", back.Task.State, status, back.Task.DeferredState)
			}
			if (back.Effects.OpenCheck != nil) != tt.wantCheck || (back.Effects.OpenRequest != nil) != tt.wantReq {
				t.Errorf("effects = %+v", back.Effects)
			}
		})
	}

	t.Run("a backlog task without memory becomes new", func(t *testing.T) {
		ch := decide(t, task("backlog", "", ""), flow(), cmd(engine.CmdActivate))
		if ch.Task.State != "new" {
			t.Errorf("state = %s", ch.Task.State)
		}
	})
	t.Run("activating onto a removed step needs attention", func(t *testing.T) {
		tk := task("backlog", "gone", "")
		tk.DeferredState, tk.DeferredStepStatus = sp("active"), sp("waiting")
		ch := decide(t, tk, flow(), cmd(engine.CmdActivate))
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "step_missing" {
			t.Errorf("task = %+v", ch.Task)
		}
	})
}

func TestRetryMoveRebind(t *testing.T) {
	t.Parallel()
	old, fresh := uuid.New(), uuid.New()

	needs := func() engine.Task {
		tk := task("needs_attention", "review", "")
		tk.AttentionReason = sp("visit_limit")
		tk.RunnerID = &old
		tk.Visits["review"], tk.Failures["review"] = 2, 1
		return tk
	}

	t.Run("retry resets the counters of the step and enters it", func(t *testing.T) {
		ch := decide(t, needs(), flow(), cmd(engine.CmdRetry))
		at(t, ch, "review", "waiting")
		if ch.Task.Visits["review"] != 1 || ch.Task.Failures["review"] != 0 || ch.Task.AttentionReason != nil || ch.Task.AttentionAt != nil {
			t.Errorf("task = %+v", ch.Task)
		}
	})
	t.Run("retry on a missing step is refused", func(t *testing.T) {
		tk := needs()
		tk.StepKey = sp("gone")
		if _, err := engine.Decide(tk, flow(), cmd(engine.CmdRetry)); !isInvalidState(err) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("move puts the task on the step and resets that step", func(t *testing.T) {
		c := cmd(engine.CmdMove)
		c.StepKey = "implement"
		tk := needs()
		tk.Visits["implement"], tk.Failures["implement"] = 3, 1
		ch := decide(t, tk, flow(), c)
		at(t, ch, "implement", "waiting")
		if ch.Task.Visits["implement"] != 1 || ch.Task.Failures["implement"] != 0 || ch.Task.Visits["review"] != 2 {
			t.Errorf("counters = %v %v", ch.Task.Visits, ch.Task.Failures)
		}
	})
	t.Run("move to an unknown step is a validation error", func(t *testing.T) {
		c := cmd(engine.CmdMove)
		c.StepKey = "nowhere"
		_, err := engine.Decide(needs(), flow(), c)
		var pe *problem.Error
		if !errors.As(err, &pe) || pe.Code != gen.ValidationFailed || pe.Fields[0].Field != "step_key" {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("retry and move write one note with the person and the step", func(t *testing.T) {
		move := cmd(engine.CmdMove)
		move.StepKey = "implement"
		for code, c := range map[string]engine.Command{engine.CodeRetried: cmd(engine.CmdRetry), engine.CodeMoved: move} {
			c.Person = "octocat"
			ch := decide(t, needs(), flow(), c)
			want := c.StepKey
			if want == "" {
				want = "review"
			}
			if len(ch.Effects.Comments) != 1 {
				t.Fatalf("%s: comments = %+v", code, ch.Effects.Comments)
			}
			n := ch.Effects.Comments[0]
			if n.Kind != "system" || n.Code != code || n.Body != "octocat" || n.StepKey == nil || *n.StepKey != want || n.StepName == nil {
				t.Errorf("%s: note = %+v", code, n)
			}
		}
	})
	t.Run("a refused retry or move writes no note", func(t *testing.T) {
		gone := needs()
		gone.StepKey = sp("gone")
		move := cmd(engine.CmdMove)
		move.StepKey = "nowhere"
		for name, tt := range map[string]struct {
			task engine.Task
			c    engine.Command
		}{
			"retry on a missing step": {gone, cmd(engine.CmdRetry)},
			"move to an unknown step": {needs(), move},
			"retry of an active task": {task("active", "review", "waiting"), cmd(engine.CmdRetry)},
		} {
			ch, err := engine.Decide(tt.task, flow(), tt.c)
			if err == nil || len(ch.Effects.Comments) != 0 {
				t.Errorf("%s: comments = %+v, err = %v", name, ch.Effects.Comments, err)
			}
		}
	})
	t.Run("rebind ends sessions, cleans the old runner and returns to the step", func(t *testing.T) {
		c := cmd(engine.CmdRebind)
		c.RunnerID = &fresh
		ch := decide(t, needs(), flow(), c)
		at(t, ch, "review", "waiting")
		if *ch.Task.RunnerID != fresh || !ch.Effects.EndSessions || *ch.Effects.Cleanup != old || ch.Task.Visits["review"] != 2 || ch.Task.Failures["review"] != 0 {
			t.Errorf("task = %+v, effects = %+v", ch.Task, ch.Effects)
		}
	})
	t.Run("rebind without a runner unbinds", func(t *testing.T) {
		ch := decide(t, needs(), flow(), cmd(engine.CmdRebind))
		if ch.Task.RunnerID != nil {
			t.Error("the task keeps its runner")
		}
	})
}

func TestReleaseRunner(t *testing.T) {
	t.Parallel()
	old := uuid.New()
	bound := func(step, status string) engine.Task {
		tk := task("active", step, status)
		tk.RunnerID, tk.Lease = &old, 2
		pr := "https://github.com/o/r/pull/1"
		tk.PullRequestURL = &pr
		return tk
	}
	release := func() engine.Command {
		c := cmd(engine.CmdReleaseRunner)
		c.ReadAccess, c.Detail = true, "The runner of the task is disabled."
		return c
	}

	for _, on := range []struct{ step, status string }{{"implement", "waiting"}, {"ci", "checking"}} {
		t.Run("a "+on.status+" task is freed from its runner and the lease rises", func(t *testing.T) {
			ch := decide(t, bound(on.step, on.status), flow(), release())
			at(t, ch, on.step, on.status)
			if ch.Task.RunnerID != nil || ch.Task.Lease != 3 || !ch.Effects.EndSessions || ch.Effects.Cleanup == nil || *ch.Effects.Cleanup != old {
				t.Errorf("task = %+v, effects = %+v", ch.Task, ch.Effects)
			}
			if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Kind != "system" || ch.Effects.Comments[0].Code != engine.CodeRunnerReleased {
				t.Errorf("comments = %+v", ch.Effects.Comments)
			}
		})
	}
	t.Run("unsaved work or no read access keeps the runner", func(t *testing.T) {
		unsaved := bound("implement", "waiting")
		unsaved.UnsavedWork = true
		noAccess := release()
		noAccess.ReadAccess = false
		for name, got := range map[string]engine.Task{
			"unsaved":   decide(t, unsaved, flow(), release()).Task,
			"no access": decide(t, bound("implement", "waiting"), flow(), noAccess).Task,
		} {
			if got.State != "needs_attention" || *got.AttentionReason != "runner_lost" || *got.RunnerID != old || got.Lease != 2 {
				t.Errorf("%s: task = %+v", name, got)
			}
		}
	})
	t.Run("a run, attention and the backlog are refused", func(t *testing.T) {
		for name, tk := range map[string]engine.Task{
			"running":   bound("implement", "running"),
			"attention": func() engine.Task { tk := task("needs_attention", "implement", ""); tk.RunnerID = &old; return tk }(),
			"backlog":   func() engine.Task { tk := task("backlog", "", ""); tk.RunnerID = &old; return tk }(),
			"unbound":   task("active", "implement", "waiting"),
		} {
			if _, err := engine.Decide(tk, flow(), release()); !isInvalidState(err) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})
	lost := func() engine.Command {
		c := cmd(engine.CmdRunFailed)
		c.Lost, c.ReadAccess, c.Detail = true, true, "The runner was away for too long."
		return c
	}
	t.Run("a lost run moves the task to another runner and counts no failure", func(t *testing.T) {
		tk := bound("implement", "running")
		tk.CurrentRunID = &theRun
		ch := decide(t, tk, flow(), lost())
		at(t, ch, "implement", "waiting")
		if ch.Task.RunnerID != nil || ch.Task.Lease != 3 || ch.Task.CurrentRunID != nil || ch.Task.Failures["implement"] != 0 {
			t.Errorf("task = %+v", ch.Task)
		}
	})
	t.Run("a lost run with unsaved work needs attention with the move hint", func(t *testing.T) {
		tk := bound("implement", "running")
		tk.CurrentRunID, tk.UnsavedWork = &theRun, true
		ch := decide(t, tk, flow(), lost())
		if ch.Task.AttentionDetail == nil || !strings.Contains(*ch.Task.AttentionDetail, "windkraft tasks rebind") {
			t.Errorf("detail = %v", ch.Task.AttentionDetail)
		}
	})
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	run := theRun
	running := func() engine.Task {
		tk := task("active", "implement", "running")
		tk.CurrentRunID = &run
		return tk
	}

	t.Run("the first failure repeats, the second needs attention", func(t *testing.T) {
		c := cmd(engine.CmdRunFailed)
		c.Detail = "exit code 1"
		first := decide(t, running(), flow(), c)
		at(t, first, "implement", "waiting")
		if first.Task.Failures["implement"] != 1 || first.Task.CurrentRunID != nil {
			t.Errorf("task = %+v", first.Task)
		}
		second := running()
		second.Failures["implement"] = 1
		ch := decide(t, second, flow(), c)
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "run_failed" || *ch.Task.AttentionDetail != "exit code 1" {
			t.Errorf("task = %+v", ch.Task)
		}
	})
	t.Run("a rejected login preserves prior failures", func(t *testing.T) {
		c := cmd(engine.CmdRunFailed)
		c.SignedOut = true
		tk := running()
		tk.Failures["implement"] = 1
		ch := decide(t, tk, flow(), c)
		at(t, ch, "implement", "waiting")
		if ch.Task.Failures["implement"] != 1 || ch.Task.CurrentRunID != nil {
			t.Error("changed failure count or retained current run")
		}
	})
	t.Run("a usage limit does not count", func(t *testing.T) {
		c := cmd(engine.CmdRunFailed)
		c.UsageLimit = true
		tk := running()
		tk.Failures["implement"] = 1
		ch := decide(t, tk, flow(), c)
		at(t, ch, "implement", "waiting")
		if ch.Task.Failures["implement"] != 1 {
			t.Errorf("failures = %v", ch.Task.Failures)
		}
	})
	t.Run("a stopped run needs attention", func(t *testing.T) {
		c := cmd(engine.CmdAttention)
		c.Reason = "stopped"
		ch := decide(t, running(), flow(), c)
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "stopped" {
			t.Errorf("task = %+v", ch.Task)
		}
	})
}

func TestWorkflowChanged(t *testing.T) {
	t.Parallel()

	onGone := task("active", "gone", "waiting")
	ch := decide(t, onGone, flow(), cmd(engine.CmdWorkflowChanged))
	if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "step_missing" {
		t.Errorf("task = %+v", ch.Task)
	}
	for _, tk := range []engine.Task{task("active", "plan", "waiting"), task("backlog", "gone", ""), task("done", "gone", "")} {
		if got := decide(t, tk, flow(), cmd(engine.CmdWorkflowChanged)); got.Task.State != tk.State {
			t.Errorf("a %s task changed to %s", tk.State, got.Task.State)
		}
	}
}

func TestRunStarting(t *testing.T) {
	t.Parallel()

	run, runner := uuid.New(), uuid.New()
	c := cmd(engine.CmdRunStarting)
	c.RunID, c.RunnerID = &run, &runner
	ch := decide(t, task("active", "plan", "waiting"), flow(), c)
	at(t, ch, "plan", "running")
	if *ch.Task.CurrentRunID != run || ch.Task.RunnerID == nil || *ch.Task.RunnerID != runner {
		t.Error("the run was not recorded or the task not bound")
	}
	// Another runner than the bound one is refused.
	bound := task("active", "plan", "waiting")
	other := uuid.New()
	bound.RunnerID = &other
	if _, err := engine.Decide(bound, flow(), c); !isInvalidState(err) {
		t.Errorf("a run on another runner: %v", err)
	}
	c.RunnerID = nil
	if _, err := engine.Decide(task("active", "plan", "waiting"), flow(), c); !isInvalidState(err) {
		t.Errorf("a run without a runner: %v", err)
	}
	c.RunnerID = &runner
	if _, err := engine.Decide(task("active", "plan", "running"), flow(), c); !isInvalidState(err) {
		t.Errorf("err = %v", err)
	}
}

func TestInitialState(t *testing.T) {
	t.Parallel()

	withTriage := flow()
	without := []gen.Step{agent("a", o("ok", "next"))}
	agentOnlyTriage := []gen.Step{skip(agent("a", o("ok", "next")))}

	tests := []struct {
		name      string
		createdBy string
		requested string
		steps     []gen.Step
		want      string
	}{
		{"a person starts new", "user", "", without, "new"},
		{"a person parks in the backlog", "user", "backlog", without, "backlog"},
		{"an agent with a triage approval starts new", "agent", "", withTriage, "new"},
		{"an agent without one starts in the backlog", "agent", "", without, "backlog"},
		{"a triage agent step alone is no approval", "agent", "", agentOnlyTriage, "backlog"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := engine.InitialState(tt.createdBy, tt.requested, tt.steps); got != tt.want {
				t.Errorf("state = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestDecideDoesNotChangeItsInput(t *testing.T) {
	t.Parallel()

	tk := task("active", "implement", "running")
	tk.Visits["implement"] = 1
	c := cmd(engine.CmdOutcome)
	c.Outcome = "implemented"
	decide(t, tk, flow(), c)
	if tk.Visits["review"] != 0 || tk.Visits["implement"] != 1 || *tk.StepKey != "implement" {
		t.Errorf("input changed: %+v", tk)
	}
}

func TestTakeBack(t *testing.T) {
	t.Parallel()
	back := func() engine.Command {
		c := cmd(engine.CmdTakeBack)
		user := uuid.New()
		c.StepKey, c.Comment, c.UserID = "plan", "Not like this.", &user
		return c
	}
	for _, tc := range []struct {
		name          string
		task          engine.Task
		stops, cancel bool
	}{
		{"a running run stops", task("active", "implement", "running"), true, false},
		{"a pending check is canceled", task("active", "ci", "checking"), false, true},
		{"an exhausted visit limit starts anew", func() engine.Task {
			tk := task("needs_attention", "review", "")
			tk.AttentionReason = sp("visit_limit")
			tk.Visits["plan"], tk.Visits["review"], tk.Failures["plan"] = 9, 2, 3
			return tk
		}(), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := decide(t, tc.task, flow(), back())
			at(t, ch, "plan", "waiting")
			if (ch.Effects.StopRun != nil) != tc.stops || (ch.Effects.CancelCheck != nil) != tc.cancel {
				t.Errorf("effects = %+v", ch.Effects)
			}
			if ch.Task.Visits["plan"] != 1 || ch.Task.Failures["plan"] != 0 {
				t.Errorf("counters = %v %v", ch.Task.Visits, ch.Task.Failures)
			}
			if !slices.ContainsFunc(ch.Effects.Comments, func(c engine.NewComment) bool { return c.Body == "Not like this." && c.UserID != nil }) {
				t.Errorf("comments = %+v", ch.Effects.Comments)
			}
		})
	}
	for name, change := range map[string]func(*engine.Command, *engine.Task){
		"no comment":    func(c *engine.Command, _ *engine.Task) { c.Comment = " " },
		"no agent step": func(c *engine.Command, _ *engine.Task) { c.StepKey = "plan_ok" },
		"a done task":   func(_ *engine.Command, tk *engine.Task) { tk.State = "done" },
	} {
		t.Run(name, func(t *testing.T) {
			c, tk := back(), task("active", "implement", "waiting")
			change(&c, &tk)
			if _, err := engine.Decide(tk, flow(), c); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestLease(t *testing.T) {
	t.Parallel()
	runner, other := uuid.New(), uuid.New()

	t.Run("binding a task to a runner raises the lease", func(t *testing.T) {
		c := cmd(engine.CmdRunStarting)
		c.RunID, c.RunnerID = &theRun, &runner
		tk := task("active", "plan", "waiting")
		tk.Lease = 2
		ch := decide(t, tk, flow(), c)
		if ch.Task.Lease != 3 {
			t.Errorf("lease = %d", ch.Task.Lease)
		}
	})
	t.Run("a run on the runner the task already has raises the lease", func(t *testing.T) {
		c := cmd(engine.CmdRunStarting)
		c.RunID, c.RunnerID = &theRun, &runner
		tk := task("active", "plan", "waiting")
		tk.RunnerID, tk.Lease = &runner, 3
		if ch := decide(t, tk, flow(), c); ch.Task.Lease != 4 {
			t.Errorf("lease = %d", ch.Task.Lease)
		}
	})
	t.Run("a check raises the lease", func(t *testing.T) {
		// The outcome of an agent step opens the check on the runner the task has.
		tk := task("active", "build", "running")
		tk.CurrentRunID, tk.PullRequestURL = &theRun, sp("https://github.com/example/shop/pull/7")
		tk.RunnerID, tk.Lease = &runner, 3
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.RunID = "ok", &theRun
		steps := []gen.Step{agent("build", o("ok", "next")), check("ci", gen.WaitForCi, o("ok", "next"))}
		ch := decide(t, tk, steps, c)
		if ch.Effects.OpenCheck == nil || ch.Task.Lease != 4 {
			t.Errorf("check = %+v, lease = %d", ch.Effects.OpenCheck, ch.Task.Lease)
		}
	})
	t.Run("a check that binds an unbound task raises the lease once", func(t *testing.T) {
		tk := task("active", "ci", "checking")
		tk.PullRequestURL, tk.Lease = sp("https://github.com/example/shop/pull/7"), 3
		tk.PendingCheckID = nil
		c := cmd(engine.CmdOpenCheck)
		c.RunnerID = &runner
		ch := decide(t, tk, []gen.Step{check("ci", gen.WaitForCi)}, c)
		if ch.Effects.OpenCheck == nil || ch.Task.Lease != 4 || ch.Task.RunnerID == nil || *ch.Task.RunnerID != runner {
			t.Errorf("check = %+v, task = %+v", ch.Effects.OpenCheck, ch.Task)
		}
	})
	t.Run("a rebind raises the lease, to the same runner too", func(t *testing.T) {
		for _, to := range []*uuid.UUID{&other, &runner, nil} {
			c := cmd(engine.CmdRebind)
			c.RunnerID = to
			tk := task("needs_attention", "plan", "")
			tk.AttentionReason = sp("runner_lost")
			tk.RunnerID, tk.Lease = &runner, 6
			ch := decide(t, tk, flow(), c)
			if ch.Task.Lease != 7 {
				t.Errorf("rebind to %v: lease = %d", to, ch.Task.Lease)
			}
		}
	})
}

// The flag says who put the task into the backlog last.
func TestWhoPutATaskIntoTheBacklog(t *testing.T) {
	byOrchestrator := func(kind engine.CommandKind) engine.Command {
		c := cmd(kind)
		c.Orchestrator = true
		return c
	}
	parked := decide(t, task("active", "plan", "waiting"), flow(), byOrchestrator(engine.CmdDefer))
	if !parked.Task.BacklogByOrchestrator {
		t.Error("a park of the orchestrator does not count as its own")
	}
	if decide(t, task("active", "plan", "waiting"), flow(), cmd(engine.CmdDefer)).Task.BacklogByOrchestrator {
		t.Error("a park of a person counts as one of the orchestrator")
	}
	for name, c := range map[string]engine.Command{
		"start": cmd(engine.CmdActivate), "start of the orchestrator": byOrchestrator(engine.CmdActivate),
		"cancel": byOrchestrator(engine.CmdCancel),
	} {
		if decide(t, parked.Task, flow(), c).Task.BacklogByOrchestrator {
			t.Errorf("the flag stays after %s", name)
		}
	}
	canceled := decide(t, parked.Task, flow(), byOrchestrator(engine.CmdCancel))
	reopened := decide(t, canceled.Task, flow(), cmd(engine.CmdReopen))
	if reopened.Task.State != "backlog" || reopened.Task.BacklogByOrchestrator {
		t.Errorf("reopened = %s, flag %v", reopened.Task.State, reopened.Task.BacklogByOrchestrator)
	}
}

func TestARunThatCannotStartWithAReasonNeedsAttention(t *testing.T) {
	t.Parallel()
	tk := task("active", "plan", "running")
	tk.CurrentRunID = &theRun
	tk.Failures = map[string]int{"plan": 1}
	tk.Interruptions = map[string]int{"plan": 2}
	c := cmd(engine.CmdRunNotStarted)
	c.Reason, c.Detail = engine.ReasonBriefTooLarge, "too large"

	ch := decide(t, tk, flow(), c)
	got := ch.Task
	if got.State != engine.StateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != engine.ReasonBriefTooLarge ||
		got.AttentionDetail == nil || *got.AttentionDetail != "too large" {
		t.Errorf("task = %+v", got)
	}
	if !ch.Effects.Inbox || ch.Effects.StopRun != nil {
		t.Errorf("effects = %+v, want an inbox entry and no stop frame", ch.Effects)
	}
	if got.Failures["plan"] != 1 || got.Interruptions["plan"] != 2 {
		t.Errorf("counters = %v %v, want them kept", got.Failures, got.Interruptions)
	}

	other := uuid.New()
	c.RunID = &other
	if ch := decide(t, tk, flow(), c); ch.Changed {
		t.Errorf("the run of another start changed the task: %+v", ch.Task)
	}
}

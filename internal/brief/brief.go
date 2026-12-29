// SPDX-License-Identifier: Elastic-2.0

// Package brief builds the text an agent gets for a run. Every line of it
// costs tokens on every run, so it says only what the agent needs: what the
// step is, what to do, the task and its history as data, the outcomes and the
// contract of the result.
package brief

import (
	"bytes"
	_ "embed" // The template is embedded.
	"fmt"
	"slices"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

//go:embed brief.tmpl
var source string

var tmpl = template.Must(template.New("brief").Funcs(template.FuncMap{"data": data}).Parse(source))

// Limits of the history in the brief.
const (
	// FullResults is how many of the newest results appear in full. Older
	// results appear in full while they fit into MaxOlderResultChars, and
	// otherwise shrink to one line.
	FullResults = 4
	// MaxOlderResultChars is the total size of the older results that appear
	// in full.
	MaxOlderResultChars = 20000
	// MaxCommentChars cuts one comment of a person and each error text of the
	// last run. It does not cut an answer of a person.
	MaxCommentChars = 6000
	// MaxResultChars cuts one result. It equals the most characters a result
	// comment may have, so a valid result is never cut.
	MaxResultChars = 20000
	// MaxHumanChars is the total size of the comments of people. The oldest
	// are left out when it is exceeded. Answers do not count and always stay.
	MaxHumanChars = 30000
	// MaxQuestionChars is the total size of the answered questions. A question
	// is shown whole or not at all.
	MaxQuestionChars = 30000
	// MaxDescriptionChars cuts the description.
	MaxDescriptionChars = 60000
	// MaxOtherTasks is how many other open tasks of the project the brief lists.
	MaxOtherTasks = 10
	// MaxMergedTasks is how many recently merged tasks the brief lists.
	MaxMergedTasks = 5
	// MaxTaskTitleChars cuts the title of another task.
	MaxTaskTitleChars = 120
	// MaxReports is how many reports of the task the brief shows, the newest.
	MaxReports = 10
)

// codeReportedAgain is the code of the system comment that holds the facts of
// a report, as the engine writes it.
const codeReportedAgain = "reported_again"

// Outcome is an outcome of the step and where it leads.
type Outcome struct {
	Key string
	// Leads says where the task goes: the name of a step, "the next step",
	// "done" or "canceled".
	Leads string
}

// Comment is one comment of the task.
type Comment struct {
	ID   uuid.UUID
	Kind string // comment, result, response or system
	Code string // the code of a system note
	User string // the login of the person, for comment and response
	// ByOrchestrator marks a comment or answer of the orchestrator, so that an
	// agent does not take it for one of a person.
	ByOrchestrator bool
	StepKey        string
	StepName       string
	Outcome        string
	Body           string
	At             time.Time
}

// Round is a set of questions that a person answered.
type Round struct {
	// At is when the person answered.
	At        time.Time
	Questions []Question
}

// Question is one question of a round. The answer to it is in the response
// comment, under the same title.
type Question struct {
	// Number counts the questions of the round from 1.
	Number int
	ID     string
	Title  string
	Body   string
	// Kind is "text", "single" or "multiple".
	Kind               string
	Options            []Option
	RecommendedOptions []string
	// Recommended is the reason of the recommended options, or the recommended
	// answer of a text question.
	Recommended string
}

// Option is an option of a choice question.
type Option struct {
	Label       string
	Description string
}

// ReturnReason says why a step runs again: another step sent the task back.
type ReturnReason struct {
	Automatic bool
	StepName  string
	Outcome   string
	// Body is the result or answer that sent the task back.
	Body string
	At   time.Time
	// PullRequestURL is set when a check step sent the task back.
	PullRequestURL string
	// Repeated is why the last run of this step was not accepted, if it was not.
	Repeated string
}

// OrchestratorName is what stands for the orchestrator where a person is named
// by their login. No login has a space.
const OrchestratorName = "the orchestrator"

// PersonReason says that a person, or the orchestrator, chose Retry or moved the
// task, so the step runs again.
type PersonReason struct {
	Login string
	// Moved is true for a move to the step, false for a Retry.
	Moved bool
	// StepName is the step the person put the task on.
	StepName string
	At       time.Time
	// Comments are what the person wrote about it, oldest first.
	Comments []Comment
}

// OutdatedReason says that the server dropped the approvals, so the step runs
// again although no step sent the task back.
type OutdatedReason struct {
	// StepName, Outcome and At are of the result that left the changed branch.
	StepName string
	Outcome  string
	At       time.Time
	// ReviewFrom is the step where the review starts again.
	ReviewFrom string
}

// ReviewedChange names the commits between which a judging step reviews the
// difference only, after returns that counted no visit.
type ReviewedChange struct {
	// From is the commit the step reviewed, To the one the branch is at.
	From, To string
}

// CutOff says that the time limit stopped an earlier run of the step.
type CutOff struct {
	// OtherRunner is true when that run was on another runner than this one, so
	// its worktree is not here.
	OtherRunner bool
}

// Dependency is a task the task depends on.
type Dependency struct {
	Number         int64
	Title          string
	State          string
	PullRequestURL string
	// Waived means a person started the task although it was not done.
	Waived bool
}

// TaskLine is another task of the project, shown as one line.
type TaskLine struct {
	Number int64
	Title  string
	// Step is the name of the step, Status the state of the task in it, for
	// example "waiting for a person" or "needs attention".
	Step, Status   string
	Branch         string
	PullRequestURL string
	// At is when the task reached its state. Only merged tasks show it.
	At time.Time
}

// Decisions is what the brief says about the concept and the decision records.
type Decisions struct {
	// Concept says that the repository of the task has a CONCEPT.md.
	Concept bool
	// Records are the accepted records, global first, then by number. Their
	// titles come from files of a repository.
	Records []DecisionRecord
	// GlobalDir is the directory of the repository of the global records below
	// WINDKRAFT_READONLY_DIR, empty when the step has no checkout of it.
	GlobalDir string
	// OwnIsGlobal says that the repository of the task is the one of the global
	// records, so they are in its `decisions/`.
	OwnIsGlobal bool
	// At is when the list was read.
	At time.Time
	// API says that the run can read the API.
	API bool
}

// DecisionRecord is one accepted record.
type DecisionRecord struct {
	Number int
	Title  string
	Global bool
}

// HasGlobal says whether a record of the list is a global one.
func (d *Decisions) HasGlobal() bool {
	return slices.ContainsFunc(d.Records, func(r DecisionRecord) bool { return r.Global })
}

// Input is what the brief is built from.
type Input struct {
	StepName string
	StepKey  string
	// Rules are the rules of the workflow. The brief starts with them.
	Rules string
	// Instruction is what the agent of the step is told to do.
	Instruction string
	Outcomes    []Outcome
	// CanReturn says that an outcome of the step leads to an earlier step, so
	// the result also names why.
	CanReturn bool

	TaskNumber int64
	// Branch is the branch of the task.
	Branch string
	// TaskURL is the address of the task in the web app, empty when the server
	// does not know it.
	TaskURL     string
	Title       string
	Description string
	// AskLevel is how much the agent asks: "everything" or "owner_decisions".
	// Only "owner_decisions" adds a block to the brief.
	AskLevel string
	// CreatedByAgent and ParentNumber and SuggestionTarget say where the
	// task came from.
	CreatedByAgent bool
	// CreatedBySystem says that windkraft filed the task because the default
	// branch is red.
	CreatedBySystem  bool
	ParentNumber     int64
	SuggestionTarget string

	// DefaultBranch is the default branch of the repository.
	DefaultBranch string
	// PullRequestURL is the pull request of the task, when it has one.
	PullRequestURL string

	// Return is why the step runs again, when another step sent the task back.
	// It does not depend on Resume: a fresh session needs it too.
	Return *ReturnReason
	// Outdated is why the step runs again after an outdated approval. The server
	// sets it only without a Return.
	Outdated *OutdatedReason
	// Reviewed limits the review to the difference since the step reviewed the
	// change. Nil means the whole change.
	Reviewed *ReviewedChange
	// Person is the Retry or Move that started this run. It stands next to
	// Return or Outdated.
	Person *PersonReason
	// LastError is why the last run of this step failed, when no other step
	// sent the task back: a repeat, or a Retry by a person.
	LastError string
	// TimeoutSeconds is the time limit of the run. 0 prints no line.
	TimeoutSeconds int
	// CutOff is set when the time limit stopped the last finished run of the step.
	CutOff *CutOff

	// Dependencies are the tasks the task depends on.
	Dependencies []Dependency

	// Comments are the comments of the task, oldest first.
	Comments []Comment
	// Rounds are the answered rounds of questions, oldest first.
	Rounds []Round
	// ResultSchema is "work" or "judgment". A judgment cannot create tasks or
	// suggestions.
	ResultSchema string
	// ReadonlyRepositories are the URLs of the repositories of other projects
	// the agent may read. Empty when the step gets none.
	ReadonlyRepositories []string
	// Decisions are the concept and the accepted decision records that bind the
	// task, nil when there is neither.
	Decisions *Decisions
	// OtherTasks are the other open tasks of the project, newest first, at most
	// MaxOtherTasks. OtherTasksLeftOut counts those that did not fit.
	OtherTasks        []TaskLine
	OtherTasksLeftOut int
	// RecentlyMerged are the newest done tasks of the project, at most
	// MaxMergedTasks.
	RecentlyMerged []TaskLine
	// ProjectID is the project of the task, for the lookup of similar tasks.
	ProjectID string
	// Duplicate says that the step has the outcome that closes the task as a
	// duplicate, so its result names the original.
	Duplicate bool
	// Resume is true when the agent continues an earlier session of this step.
	Resume bool
}

// Build writes the brief.
func Build(in Input) (string, error) {
	view := prepare(in)
	var b bytes.Buffer
	if err := tmpl.Execute(&b, view); err != nil {
		return "", fmt.Errorf("build brief: %w", err)
	}
	return strings.TrimSpace(b.String()) + "\n", nil
}

type view struct {
	Input
	Description string
	Origin      string
	History     []line
	Humans      []line
	Skipped     int
	IsWork      bool
	TimeLimit   string
	Back        *ReturnReason
	Acted       *acted
	Outdated    *OutdatedReason
	// Reported are the newest reports of the task, oldest first.
	// ReportedLeftOut counts the older ones.
	Reported        []string
	ReportedLeftOut int
	// Asked are the answered rounds that fit, oldest first. Omitted says how
	// many questions did not.
	Asked   []round
	Omitted int
}

// acted is a PersonReason cut to its bounds.
type acted struct {
	PersonReason
	Bodies  []string
	LeftOut int
}

type round struct {
	At        time.Time
	Questions []question
}

type question struct {
	Header string
	Body   string
}

type line struct {
	Header string
	// Mark says whether a comment of a person is older or newer than the last
	// result of the step. It is empty when the step has no result yet.
	Mark string
	Body string
}

// Marks of a comment of a person against the last result of the step.
const (
	markNewer = " (newer than your last result)"
	markOlder = " (older than your last result)"
)

// prepare cuts the history to its bounds.
func prepare(in Input) view {
	in.Title = oneLine(in.Title)
	in.StepName = oneLine(in.StepName)
	in.Rules = strings.TrimSpace(in.Rules)
	if d := in.Decisions; d != nil {
		list := *d
		list.Records = slices.Clone(d.Records)
		for i := range list.Records {
			list.Records[i].Title = oneLine(list.Records[i].Title)
		}
		in.Decisions = &list
		if !list.Concept && len(list.Records) == 0 {
			in.Decisions = nil
		}
	}
	in.OtherTasks = taskLines(in.OtherTasks)
	in.RecentlyMerged = taskLines(in.RecentlyMerged)
	v := view{Input: in, Description: cut(in.Description, MaxDescriptionChars), IsWork: in.ResultSchema != "judgment", TimeLimit: timeLimit(in.TimeoutSeconds)}
	switch {
	case in.SuggestionTarget != "" && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s, from task %d.", in.SuggestionTarget, in.ParentNumber)
	case in.SuggestionTarget != "":
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s.", in.SuggestionTarget)
	case in.CreatedByAgent && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent while it worked on task %d.", in.ParentNumber)
	case in.CreatedByAgent:
		v.Origin = "Created by an agent."
	case in.CreatedBySystem:
		v.Origin = "Created by windkraft because the default branch is red."
	}

	deps := make([]Dependency, len(in.Dependencies))
	for i, d := range in.Dependencies {
		d.Title = oneLine(d.Title)
		deps[i] = d
	}
	v.Dependencies = deps

	if in.Return != nil {
		r := *in.Return
		r.StepName = oneLine(r.StepName)
		r.Outcome = oneLine(r.Outcome)
		r.Body = cut(r.Body, MaxResultChars)
		r.Repeated = cut(r.Repeated, MaxCommentChars)
		v.Back = &r
	}

	if in.Outdated != nil {
		o := *in.Outdated
		o.StepName, o.Outcome, o.ReviewFrom = oneLine(o.StepName), oneLine(o.Outcome), oneLine(o.ReviewFrom)
		v.Outdated = &o
	}
	v.Acted = actedOf(in.Person)

	v.LastError = cut(in.LastError, MaxCommentChars)

	// The time of the last result of this step, to mark the comments of people.
	var lastResult time.Time
	hasResult := false
	for _, c := range in.Comments {
		if c.Kind == "result" && c.StepKey == in.StepKey {
			lastResult, hasResult = c.At, true
		}
	}

	// Results: the newest appear in full. Older ones do too while they fit into
	// their budget, and the others are one line each.
	var results []Comment
	for _, c := range in.Comments {
		if c.Kind == "result" {
			results = append(results, c)
		}
	}
	fullFrom := max(0, len(results)-FullResults)
	budget := MaxOlderResultChars
	// From the newest to the oldest, then turned around.
	for i, c := range slices.Backward(results) {
		head := headerOf(c)
		if i < fullFrom {
			size := utf8.RuneCountInString(c.Body)
			if size > budget {
				v.History = append(v.History, line{Header: head + ": " + oneLine(firstLine(c.Body, 120))})
				continue
			}
			budget -= size
		}
		v.History = append(v.History, line{Header: head, Body: cut(c.Body, MaxResultChars)})
	}
	slices.Reverse(v.History)

	// Comments and answers of people. An answer is a decision the agent must
	// know, so it is complete and always there. Of the other comments the
	// newest stay when the total is too large.
	total := 0
	// From the newest to the oldest, then turned around.
	for _, c := range slices.Backward(in.Comments) {
		body := c.Body
		switch c.Kind {
		case "response":
		case "comment":
			body = cut(body, MaxCommentChars)
			total += len(body)
			if total > MaxHumanChars {
				v.Skipped++
				continue
			}
		default:
			continue
		}
		l := line{Header: headerOf(c), Body: body}
		if hasResult {
			l.Mark = markOlder
			if c.At.After(lastResult) {
				l.Mark = markNewer
			}
		}
		v.Humans = append(v.Humans, l)
	}
	slices.Reverse(v.Humans)

	for _, c := range in.Comments {
		if c.Kind == "system" && c.Code == codeReportedAgain {
			v.Reported = append(v.Reported, cut(c.Body, MaxCommentChars))
		}
	}
	if older := len(v.Reported) - MaxReports; older > 0 {
		v.Reported, v.ReportedLeftOut = v.Reported[older:], older
	}
	v.Asked, v.Omitted = fit(in.Rounds)
	return v
}

// Who is the login as the start of a sentence.
func (a acted) Who() string {
	if a.Login == OrchestratorName {
		return "The orchestrator"
	}
	return a.Login
}

// actedOf cuts each comment of a Retry or Move, and leaves out the oldest when
// all of them together are too large.
func actedOf(p *PersonReason) *acted {
	if p == nil {
		return nil
	}
	a := &acted{PersonReason: *p}
	a.Login, a.StepName = oneLine(a.Login), oneLine(a.StepName)
	total := 0
	for _, c := range slices.Backward(p.Comments) {
		body := cut(c.Body, MaxCommentChars)
		total += len(body)
		if total > MaxHumanChars {
			a.LeftOut++
			continue
		}
		a.Bodies = append(a.Bodies, body)
	}
	slices.Reverse(a.Bodies)
	return a
}

// timeLimit writes a time limit in minutes when it is a whole number of them,
// else in seconds. It is empty for no limit.
func timeLimit(seconds int) string {
	n, unit := seconds, "second"
	if seconds%60 == 0 {
		n, unit = seconds/60, "minute"
	}
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// fit returns the questions that fit into MaxQuestionChars. It fills from the
// newest round, inside a round from the first question on, and stops at the
// first question that does not fit. It returns the rounds oldest first and the
// number of questions it left out.
func fit(rounds []Round) (kept []round, omitted int) {
	total := 0
	for _, r := range slices.Backward(rounds) {
		k := round{At: r.At}
		for _, q := range r.Questions {
			body := questionText(q)
			// After the first question that does not fit, the total stays
			// over the limit, so every later one is left out too.
			total += len(body)
			if total > MaxQuestionChars {
				omitted++
				continue
			}
			header := fmt.Sprintf("Question %d (%s), %s:", q.Number, oneLine(q.ID), oneLine(q.Kind))
			k.Questions = append(k.Questions, question{Header: header, Body: body})
		}
		if len(k.Questions) > 0 {
			kept = append(kept, k)
		}
	}
	slices.Reverse(kept)
	return kept, omitted
}

// questionText writes what a question asked: the title, the body, the options
// and the recommendation. Empty parts are left out.
func questionText(q Question) string {
	var parts []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	add(oneLine(q.Title))
	add(q.Body)
	if len(q.Options) > 0 {
		options := "Options:"
		for _, o := range q.Options {
			options += "\n- " + oneLine(o.Label)
			if d := oneLine(o.Description); d != "" {
				options += ": " + d
			}
		}
		add(options)
	}
	reason := strings.TrimSpace(q.Recommended)
	if q.Kind == "text" {
		if reason != "" {
			add("Recommended answer: " + reason)
		}
		return strings.Join(parts, "\n\n")
	}
	var recommendation []string
	if len(q.RecommendedOptions) > 0 {
		labels := make([]string, len(q.RecommendedOptions))
		for i, l := range q.RecommendedOptions {
			labels[i] = oneLine(l)
		}
		recommendation = append(recommendation, "Recommended: "+strings.Join(labels, ", "))
	}
	if reason != "" {
		recommendation = append(recommendation, "Reason: "+reason)
	}
	add(strings.Join(recommendation, "\n"))
	return strings.Join(parts, "\n\n")
}

// taskLines makes every field of the lines safe for one line of the brief.
func taskLines(in []TaskLine) []TaskLine {
	out := make([]TaskLine, len(in))
	for i, t := range in {
		t.Title = cut(oneLine(t.Title), MaxTaskTitleChars)
		t.Step = oneLine(t.Step)
		t.Status = oneLine(t.Status)
		t.Branch = oneLine(t.Branch)
		t.PullRequestURL = oneLine(t.PullRequestURL)
		out[i] = t
	}
	return out
}

// Day is the time of the line in the form of the brief.
func (t TaskLine) Day() string { return t.At.UTC().Format("2006-01-02 15:04") }

func headerOf(c Comment) string {
	var parts []string
	author := oneLine(c.User)
	if c.ByOrchestrator {
		author = OrchestratorName
	}
	switch c.Kind {
	case "comment":
		parts = append(parts, "Comment of "+author)
	case "response":
		parts = append(parts, "Answer of "+author)
	default:
		parts = append(parts, "Result")
	}
	if c.StepName != "" {
		parts = append(parts, "step "+oneLine(c.StepName))
	}
	if c.Outcome != "" {
		parts = append(parts, "outcome "+oneLine(c.Outcome))
	}
	if !c.At.IsZero() {
		parts = append(parts, c.At.UTC().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, ", ")
}

// oneLine collapses every run of white space, newlines included, to one space,
// so a text that is data cannot start a line of the brief.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func firstLine(s string, limit int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return cut(s, limit)
}

// cut shortens s to limit characters (runes) and marks the cut.
func cut(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i] + " [cut]"
		}
		n++
	}
	return s
}

// data wraps untrusted text so that it cannot close its own block: every run
// of 3 or more "<" or ">" is split by spaces into groups of at most 2, so no
// run of 3 marker characters survives. "<" is grouped from the end of a run and
// ">" from its start. The result can be longer than the text, so a brief with a
// bound cuts after this, not before. A second call changes nothing.
func data(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c != '<' && c != '>' {
			b.WriteByte(c)
			i++
			continue
		}
		n := 1
		for i+n < len(s) && s[i+n] == c {
			n++
		}
		for j := range n {
			// Where the groups are counted from.
			at := j
			if c == '<' {
				at = n - j
			}
			if j > 0 && at%2 == 0 {
				b.WriteByte(' ')
			}
			b.WriteByte(c)
		}
		i += n
	}
	return b.String()
}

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
	"strings"
	"text/template"
	"time"
)

//go:embed brief.tmpl
var source string

var tmpl = template.Must(template.New("brief").Funcs(template.FuncMap{"data": data}).Parse(source))

// Limits of the history in the brief.
const (
	// FullResults is how many of the newest results appear in full. Older
	// results shrink to one line.
	FullResults = 4
	// MaxCommentChars cuts one comment.
	MaxCommentChars = 6000
	// MaxHumanChars is the total size of the comments of people. The oldest
	// are left out when it is exceeded.
	MaxHumanChars = 30000
	// MaxDescriptionChars cuts the description.
	MaxDescriptionChars = 60000
)

// Outcome is an outcome of the step and where it leads.
type Outcome struct {
	Key string
	// Leads says where the task goes: the name of a step, "the next step",
	// "done" or "canceled".
	Leads string
}

// Comment is one comment of the task.
type Comment struct {
	Kind     string // comment, result, response or system
	Code     string // the code of a system note
	User     string // the login of the person, for comment and response
	StepKey  string
	StepName string
	Outcome  string
	Body     string
	At       time.Time
}

// ReturnReason says why a step runs again: another step sent the task back.
type ReturnReason struct {
	StepName string
	Outcome  string
	// Body is the result or answer that sent the task back.
	Body string
	At   time.Time
	// PullRequestURL is set when a check step sent the task back.
	PullRequestURL string
	// Repeated is why the last run of this step was not accepted, if it was not.
	Repeated string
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

// Input is what the brief is built from.
type Input struct {
	StepName string
	StepKey  string
	// Rules are the rules of the workflow. The brief starts with them.
	Rules string
	// Instruction is what the agent of the step is told to do.
	Instruction string
	Outcomes    []Outcome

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
	CreatedByAgent   bool
	ParentNumber     int64
	SuggestionTarget string

	// DefaultBranch is the default branch of the repository.
	DefaultBranch string
	// PullRequestURL is the pull request of the task, when it has one.
	PullRequestURL string

	// Return is why the step runs again, when another step sent the task back.
	// It does not depend on Resume: a fresh session needs it too.
	Return *ReturnReason
	// LastError is why the last run of this step failed, when no other step
	// sent the task back: a repeat, or a Retry by a person.
	LastError string

	// Dependencies are the tasks the task depends on.
	Dependencies []Dependency

	// Comments are the comments of the task, oldest first.
	Comments []Comment
	// ResultSchema is "work" or "judgment". A judgment cannot create tasks or
	// suggestions.
	ResultSchema string
	// ReadonlyRepositories are the URLs of the repositories of other projects
	// the agent may read. Empty when the step gets none.
	ReadonlyRepositories []string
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
	Back        *ReturnReason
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
	v := view{Input: in, Description: cut(in.Description, MaxDescriptionChars), IsWork: in.ResultSchema != "judgment"}
	switch {
	case in.SuggestionTarget != "" && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s, from task %d.", in.SuggestionTarget, in.ParentNumber)
	case in.SuggestionTarget != "":
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s.", in.SuggestionTarget)
	case in.CreatedByAgent && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent while it worked on task %d.", in.ParentNumber)
	case in.CreatedByAgent:
		v.Origin = "Created by an agent."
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
		r.Body = cut(r.Body, MaxCommentChars)
		r.Repeated = cut(r.Repeated, MaxCommentChars)
		v.Back = &r
	}

	v.LastError = cut(in.LastError, MaxCommentChars)

	// The time of the last result of this step, to mark the comments of people.
	var lastResult time.Time
	hasResult := false
	for _, c := range in.Comments {
		if c.Kind == "result" && c.StepKey == in.StepKey {
			lastResult, hasResult = c.At, true
		}
	}

	// Results: the newest appear in full, older ones as one line each.
	var results []Comment
	for _, c := range in.Comments {
		if c.Kind == "result" {
			results = append(results, c)
		}
	}
	fullFrom := max(0, len(results)-FullResults)
	for i, c := range results {
		head := headerOf(c)
		if i < fullFrom {
			v.History = append(v.History, line{Header: head + ": " + oneLine(firstLine(c.Body, 120))})
			continue
		}
		v.History = append(v.History, line{Header: head, Body: cut(c.Body, MaxCommentChars)})
	}

	// Comments of people and system notes: all of the people, newest kept
	// when the total is too large.
	var humans []line
	for _, c := range in.Comments {
		if c.Kind == "comment" || c.Kind == "response" {
			l := line{Header: headerOf(c), Body: cut(c.Body, MaxCommentChars)}
			if hasResult {
				l.Mark = markOlder
				if c.At.After(lastResult) {
					l.Mark = markNewer
				}
			}
			humans = append(humans, l)
		}
	}
	total := 0
	keep := len(humans)
	for i := len(humans) - 1; i >= 0; i-- {
		total += len(humans[i].Body)
		if total > MaxHumanChars {
			break
		}
		keep = i
	}
	v.Skipped = keep
	v.Humans = humans[keep:]
	return v
}

func headerOf(c Comment) string {
	var parts []string
	switch c.Kind {
	case "comment":
		parts = append(parts, "Comment of "+oneLine(c.User))
	case "response":
		parts = append(parts, "Answer of "+oneLine(c.User))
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

func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	// Cut on a rune boundary.
	cutAt := limit
	for cutAt > 0 && !isRuneStart(s[cutAt]) {
		cutAt--
	}
	return s[:cutAt] + " [cut]"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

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

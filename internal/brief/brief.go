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
	User     string // the login of the person, for comment and response
	StepName string
	Outcome  string
	Body     string
	At       time.Time
}

// Input is what the brief is built from.
type Input struct {
	StepName string
	StepKey  string
	Prompt   string
	Outcomes []Outcome

	TaskNumber  int64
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

	// Comments are the comments of the task, oldest first.
	Comments []Comment
	// CanCreateWork is false for a step that is skipped for tasks of people:
	// its result cannot create tasks or suggestions.
	CanCreateWork bool
	// ReadonlyRepositories are the URLs of the repositories of other projects
	// the agent may read. Empty when the step gets none.
	ReadonlyRepositories []string
	// Resume is true when the agent continues an earlier session of this step.
	Resume bool
	// Initiative is true for a task of an initiative. The planner of the
	// initiative creates tasks, so the agent only proposes follow-up work.
	Initiative bool
	// Conditions are the conditions the task waited for, all satisfied.
	Conditions []Condition
}

// Condition is a condition the task waited for.
type Condition struct {
	Kind   string
	Target string
	Expect string
	// SatisfiedAt is the time it held first, as text.
	SatisfiedAt string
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
	TaskBranch  string
	Origin      string
	History     []line
	Humans      []line
	Skipped     int
}

type line struct {
	Header string
	Body   string
}

// prepare cuts the history to its bounds.
func prepare(in Input) view {
	in.Title = oneLine(in.Title)
	in.StepName = oneLine(in.StepName)
	conditions := make([]Condition, len(in.Conditions))
	for i, c := range in.Conditions {
		conditions[i] = Condition{Kind: oneLine(c.Kind), Target: oneLine(c.Target), Expect: oneLine(c.Expect), SatisfiedAt: oneLine(c.SatisfiedAt)}
	}
	in.Conditions = conditions
	v := view{Input: in, Description: cut(in.Description, MaxDescriptionChars), TaskBranch: fmt.Sprintf("windkraft/%d", in.TaskNumber)}
	switch {
	case in.SuggestionTarget != "" && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s, from task #%d.", in.SuggestionTarget, in.ParentNumber)
	case in.SuggestionTarget != "":
		v.Origin = fmt.Sprintf("Created by an agent as a suggestion for the %s.", in.SuggestionTarget)
	case in.CreatedByAgent && in.ParentNumber > 0:
		v.Origin = fmt.Sprintf("Created by an agent while it worked on task #%d.", in.ParentNumber)
	case in.CreatedByAgent:
		v.Origin = "Created by an agent."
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
			humans = append(humans, line{Header: headerOf(c), Body: cut(c.Body, MaxCommentChars)})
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

// data wraps untrusted text so that it cannot close its own block: the
// markers inside the text are changed.
func data(s string) string {
	s = strings.ReplaceAll(s, "<<<", "< <<")
	s = strings.ReplaceAll(s, ">>>", ">> >")
	return s
}

// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"bytes"
	_ "embed" // The template is embedded.
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/template"
	"time"
)

//go:embed opinion.tmpl
var opinionSource string

var opinionTmpl = template.Must(template.New("opinion").Funcs(template.FuncMap{"data": data}).Parse(opinionSource))

// The kinds of a run of an opinion round.
const (
	OpinionKindOpinion        = "opinion"
	OpinionKindSummary        = "summary"
	OpinionKindReaction       = "reaction"
	OpinionKindRecommendation = "recommendation"
)

const (
	// MaxOpinionCommentBytes is how much of the comments of a task the subject
	// of a round holds, the newest first.
	MaxOpinionCommentBytes = 40000
	// MaxOpinionBytes bounds a brief of a round, below the frame limit of 1 MiB.
	MaxOpinionBytes = 900000
)

// opinionLimit is MaxOpinionBytes. A test lowers it to reach the refusal.
var opinionLimit = MaxOpinionBytes

// OpinionSubject is what every model of a round is asked about.
type OpinionSubject struct {
	Number         int64
	Title          string
	RepositoryURL  string
	DefaultBranch  string
	Branch         string
	PullRequestURL string
	Description    string
	// Comments are the comments of the task, oldest first.
	Comments []Comment
}

// Text writes the subject. The newest comments stay: older ones are left out
// with a mark when all of them would exceed MaxOpinionCommentBytes. The text is
// data: the brief escapes it.
func (s OpinionSubject) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task #%d: %s\nRepository: %s\nDefault branch: %s\n", s.Number, oneLine(s.Title), oneLine(s.RepositoryURL), oneLine(s.DefaultBranch))
	if s.Branch != "" {
		fmt.Fprintf(&b, "Branch of the task: %s\n", oneLine(s.Branch))
	}
	if s.PullRequestURL != "" {
		fmt.Fprintf(&b, "Pull request of the task: %s\n", oneLine(s.PullRequestURL))
	}
	b.WriteString("\nDescription:\n")
	b.WriteString(orNone(strings.TrimSpace(s.Description), "None."))
	b.WriteString("\n\nComments, oldest first:\n")

	var kept []string
	used := 0
	left := 0
	for i, c := range slices.Backward(s.Comments) {
		entry := "- " + opinionCommentHead(c) + ":\n" + strings.TrimSpace(c.Body) + "\n"
		if used+len(entry) > MaxOpinionCommentBytes {
			// The newest comment alone may be larger: its start stays.
			if len(kept) == 0 {
				kept = append(kept, cutBytes(entry, MaxOpinionCommentBytes)+"\n")
				left = i
			} else {
				left = i + 1
			}
			break
		}
		used += len(entry)
		kept = append(kept, entry)
	}
	if left > 0 {
		fmt.Fprintf(&b, "(%d older comments are left out.)\n", left)
	}
	if len(kept) == 0 {
		b.WriteString("None.\n")
	}
	for _, e := range slices.Backward(kept) {
		b.WriteString(e)
	}
	return strings.TrimSpace(b.String())
}

func opinionCommentHead(c Comment) string {
	parts := []string{oneLine(c.Kind)}
	author := oneLine(c.User)
	if c.ByOrchestrator {
		author = OrchestratorName
	}
	if author != "" {
		parts = append(parts, "of "+author)
	}
	if c.StepName != "" {
		parts = append(parts, "step "+oneLine(c.StepName))
	}
	if c.Outcome != "" {
		parts = append(parts, "outcome "+oneLine(c.Outcome))
	}
	if !c.At.IsZero() {
		parts = append(parts, c.At.UTC().Format(time.DateTime))
	}
	return strings.Join(parts, ", ")
}

// OpinionText is the answer of one model, named by its number only.
type OpinionText struct {
	Number int
	Text   string
}

// OpinionPosition is what one opinion says on a point, and the reaction of its
// model to it, when it reacted.
type OpinionPosition struct {
	Number   int
	Position string
	Reaction string
	Reason   string
}

// OpinionPoint is a disputed statement.
type OpinionPoint struct {
	ID        string
	Statement string
	Positions []OpinionPosition
}

// OpinionInput is what the brief of one run of a round is built from. A run of
// the kind opinion gets the subject only: it never sees another answer.
type OpinionInput struct {
	Kind    string
	Subject string
	// Number is the number of the model, for a reaction.
	Number int
	// Opinions are the answers, for the summary, and the own answer of a
	// reaction.
	Opinions []OpinionText
	// Missing counts the models without an answer.
	Missing int
	// Points are the disputed points, for a reaction and the recommendation.
	Points []OpinionPoint
	// Agreed, Recommendation and Decision are those of the summary, for the
	// recommendation after round 2.
	Agreed         []string
	Recommendation string
	Decision       string
}

type opinionView struct {
	OpinionInput
	PointsText string
	AgreedText string
}

// ErrOverBound says the input of a run is larger than its bound.
var ErrOverBound = errors.New("input over the bound")

// BuildOpinion writes the brief of a run of a round. It returns ErrOverBound
// when the text exceeds MaxOpinionBytes.
func BuildOpinion(in OpinionInput) (string, error) {
	v := opinionView{OpinionInput: in, PointsText: opinionPoints(in), AgreedText: opinionAgreed(in.Agreed)}
	var b bytes.Buffer
	if err := opinionTmpl.Execute(&b, v); err != nil {
		return "", fmt.Errorf("build opinion brief: %w", err)
	}
	out := strings.TrimSpace(b.String()) + "\n"
	if len(out) > opinionLimit {
		return "", ErrOverBound
	}
	return out, nil
}

func opinionPoints(in OpinionInput) string {
	var b strings.Builder
	for _, p := range in.Points {
		fmt.Fprintf(&b, "Point %s: %s\n", oneLine(p.ID), oneLine(p.Statement))
		for _, pos := range p.Positions {
			fmt.Fprintf(&b, "- Opinion %d: %s\n", pos.Number, oneLine(pos.Position))
			if pos.Reaction != "" {
				fmt.Fprintf(&b, "  Reaction: %s. %s\n", oneLine(pos.Reaction), oneLine(pos.Reason))
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func opinionAgreed(agreed []string) string {
	if len(agreed) == 0 {
		return "- nothing"
	}
	var b strings.Builder
	for _, a := range agreed {
		fmt.Fprintf(&b, "- %s\n", oneLine(a))
	}
	return strings.TrimSpace(b.String())
}

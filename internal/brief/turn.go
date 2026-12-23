// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"bytes"
	_ "embed" // The template is embedded.
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"
)

//go:embed turn.tmpl
var turnSource string

var turnTmpl = template.Must(template.New("turn").Funcs(template.FuncMap{"data": data}).Parse(turnSource))

// The hard cuts of the sections of a turn, in bytes. The sum of the cuts and of
// the fixed text stays below MaxTurnBytes, so the input of a turn is bounded
// whatever the initiative holds.
const (
	MaxTurnIdeaBytes      = 4000
	MaxTurnConceptBytes   = 6000
	MaxTurnStateBytes     = 6000
	MaxTurnDecisionBytes  = 6000
	MaxTurnLookupBytes    = 4000
	MaxTurnNewestBytes    = 8000
	MaxTurnBytes          = 40000
	maxTurnMessageBytes   = 4000
	maxTurnAnswerBytes    = 1500
	maxTurnQuestionBytes  = 600
	maxTurnLookupInitiats = 10
	maxTurnLookupProjects = 50
)

// turnLimit is MaxTurnBytes. A test lowers it to reach the refusal.
var turnLimit = MaxTurnBytes

// ErrOverBound says the input of a turn is larger than MaxTurnBytes.
var ErrOverBound = errors.New("input over the bound")

// TurnProject is a project of the installation.
type TurnProject struct {
	ID            string
	Name          string
	RepositoryURL string
}

// TurnInitiative is another initiative, for the lookup.
type TurnInitiative struct {
	Number int64
	Title  string
	State  string
}

// TurnDecision is the short form of a decision that applies.
type TurnDecision struct {
	ID    string
	Scope string
	Short string
	Link  string
}

// TurnAnswer is a question of the newest answered round with its answer.
type TurnAnswer struct {
	Title          string
	Body           string
	Recommended    string
	Answer         string
	Selected       []string
	DecideYourself bool
}

// TurnMessage is a free message of a person.
type TurnMessage struct {
	User string
	At   time.Time
	Body string
}

// TurnInput is what a turn is built from.
type TurnInput struct {
	Number  int64
	Title   string
	Idea    string
	Trigger string

	// ConceptVersion is 0 while there is no concept.
	ConceptVersion     int
	Concept            string
	AcceptanceCriteria []string
	OutOfScope         []string
	ConceptProjects    []string

	WorkingState string
	Decisions    []TurnDecision
	Others       []TurnInitiative
	Projects     []TurnProject

	// The newest input: the answers of the newest answered round, a change
	// request on the newest concept, and the messages since the last turn.
	AnswerRound   int
	Answers       []TurnAnswer
	ChangeRequest string
	Messages      []TurnMessage
	// MoreMessages is true when messages older than those given were left out
	// before they reached the brief.
	MoreMessages bool
}

type turnView struct {
	Number       int64
	Idea         string
	Concept      string
	WorkingState string
	Decisions    string
	Lookup       string
	Newest       string
	Trigger      string
}

// BuildTurn writes the brief of a turn. Every section has its own cut, marked
// "[cut]", and is cut after its markers are escaped. It returns ErrOverBound when the whole text still exceeds MaxTurnBytes.
func BuildTurn(in TurnInput) (string, error) {
	v := turnView{
		Number:       in.Number,
		Idea:         cutBytes(data(oneLine(in.Title)+"\n\n"+in.Idea), MaxTurnIdeaBytes),
		Concept:      cutBytes(data(turnConcept(in)), MaxTurnConceptBytes),
		WorkingState: cutBytes(data(orNone(in.WorkingState, "Empty: this is the first turn.")), MaxTurnStateBytes),
		Decisions:    cutBytes(data(turnDecisions(in.Decisions)), MaxTurnDecisionBytes),
		Lookup:       cutBytes(data(turnLookup(in)), MaxTurnLookupBytes),
		Newest:       cutBytes(data(turnNewest(in)), MaxTurnNewestBytes),
		Trigger:      oneLine(in.Trigger),
	}
	var b bytes.Buffer
	if err := turnTmpl.Execute(&b, v); err != nil {
		return "", fmt.Errorf("build turn brief: %w", err)
	}
	out := strings.TrimSpace(b.String()) + "\n"
	if len(out) > turnLimit {
		return "", ErrOverBound
	}
	return out, nil
}

func orNone(s, none string) string {
	if strings.TrimSpace(s) == "" {
		return none
	}
	return s
}

func turnConcept(in TurnInput) string {
	if in.ConceptVersion == 0 {
		return "There is no concept yet."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Version %d.\nAcceptance criteria:\n", in.ConceptVersion)
	for _, c := range in.AcceptanceCriteria {
		fmt.Fprintf(&b, "- %s\n", oneLine(c))
	}
	b.WriteString("Out of scope:\n")
	if len(in.OutOfScope) == 0 {
		b.WriteString("- nothing named\n")
	}
	for _, c := range in.OutOfScope {
		fmt.Fprintf(&b, "- %s\n", oneLine(c))
	}
	b.WriteString("Projects: " + strings.Join(in.ConceptProjects, ", ") + "\n")
	return b.String()
}

func turnDecisions(ds []TurnDecision) string {
	if len(ds) == 0 {
		return "No decision records are configured."
	}
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "- %s (%s): %s %s\n", oneLine(d.ID), oneLine(d.Scope), oneLine(d.Short), oneLine(d.Link))
	}
	b.WriteString("The full text of a decision is available through the read token of this run.\n")
	return b.String()
}

func turnLookup(in TurnInput) string {
	var b strings.Builder
	b.WriteString("Other initiatives:\n")
	if len(in.Others) == 0 {
		b.WriteString("- none\n")
	}
	for i, o := range in.Others {
		if i >= maxTurnLookupInitiats {
			break
		}
		fmt.Fprintf(&b, "- #%d %s (%s)\n", o.Number, oneLine(o.Title), oneLine(o.State))
	}
	b.WriteString("Projects (ID, name, repository):\n")
	if len(in.Projects) == 0 {
		b.WriteString("- none\n")
	}
	for i, p := range in.Projects {
		if i >= maxTurnLookupProjects {
			break
		}
		fmt.Fprintf(&b, "- %s %s %s\n", oneLine(p.ID), oneLine(p.Name), oneLine(p.RepositoryURL))
	}
	return b.String()
}

// turnNewest writes the newest input. The messages come last and the oldest
// ones go first when the section is too large, so the newest words stay.
func turnNewest(in TurnInput) string {
	var head strings.Builder
	switch in.Trigger {
	case "created":
		head.WriteString("The initiative was created. The idea is above.\n")
	case "retry":
		head.WriteString("The turn before failed. Read the input again.\n")
	}
	if len(in.Answers) > 0 {
		fmt.Fprintf(&head, "\nAnswers to your questions of round %d:\n", in.AnswerRound)
		for _, a := range in.Answers {
			fmt.Fprintf(&head, "- Question: %s\n", cutBytes(data(oneLine(a.Title+" "+a.Body)), maxTurnQuestionBytes))
			switch {
			case a.DecideYourself:
				head.WriteString("  Answer: the person leaves it to you (decide yourself).\n")
			case len(a.Selected) > 0:
				fmt.Fprintf(&head, "  Answer: %s\n", cutBytes(data(oneLine(strings.Join(a.Selected, "; ")+" "+a.Answer)), maxTurnAnswerBytes))
			default:
				fmt.Fprintf(&head, "  Answer: %s\n", cutBytes(data(oneLine(a.Answer)), maxTurnAnswerBytes))
			}
		}
	}
	if strings.TrimSpace(in.ChangeRequest) != "" {
		head.WriteString("\nThe person asks for changes to the concept:\n" + cutBytes(data(in.ChangeRequest), maxTurnMessageBytes) + "\n")
	}
	var msgs []string
	for _, m := range in.Messages {
		msgs = append(msgs, fmt.Sprintf("Message of %s, %s:\n%s\n", data(oneLine(m.User)), m.At.UTC().Format("2006-01-02 15:04"), cutBytes(data(m.Body), maxTurnMessageBytes)))
	}
	room := MaxTurnNewestBytes - head.Len() - 200
	keep := len(msgs)
	used := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		used += len(msgs[i])
		if used > room {
			break
		}
		keep = i
	}
	out := head.String()
	if keep > 0 || in.MoreMessages {
		out += "\n(Older messages are left out.)\n"
	}
	for _, m := range msgs[keep:] {
		out += "\n" + m
	}
	if strings.TrimSpace(out) == "" {
		return "Nothing new."
	}
	return strings.TrimSpace(out)
}

// cutBytes cuts a text to at most limit bytes on a rune boundary and marks the cut.
func cutBytes(s string, limit int) string {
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

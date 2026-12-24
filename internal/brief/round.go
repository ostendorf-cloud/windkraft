// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// The limits of an ended round in the new input. What the server says about it
// comes first, so what the models wrote cannot push it out.
const (
	// MaxRoundBytes bounds one round, below MaxTurnInputBytes, so it always
	// fits into a turn.
	MaxRoundBytes = 6000
	// maxRoundAnswerBytes cuts the recommendation and the decision.
	maxRoundAnswerBytes = 1500
	// maxRoundPointChars cuts a statement and a position.
	maxRoundPointChars = 300
	maxRoundNameBytes  = 100
	maxRoundWhyBytes   = 150
	maxRoundCauseBytes = 400
)

// OpinionModels is what a round of opinions can ask.
type OpinionModels struct {
	// Authority is the authority of the orchestrator for rounds.
	Authority string
	// Setting holds the models asked without names, one JSON choice each.
	Setting []string
	// Known holds the model names of each agent program.
	Known map[string][]string
}

func modelText(m OpinionModels) string {
	lines := []string{"Your authority for opinions: " + m.Authority}
	if len(m.Setting) == 0 {
		lines = append(lines, "The setting holds no model.")
	}
	for _, s := range m.Setting {
		lines = append(lines, data("Setting: "+oneLine(s)))
	}
	var programs []string
	for _, program := range slices.Sorted(maps.Keys(m.Known)) {
		known := "no list"
		if len(m.Known[program]) > 0 {
			known = strings.Join(m.Known[program], ", ")
		}
		programs = append(programs, data("Program "+program+", known models: "+known))
	}
	// The shortest first: one long list costs its own program only.
	slices.SortStableFunc(programs, func(a, b string) int { return len(a) - len(b) })
	lines = append(lines, programs...)
	return cutLines(lines, MaxTurnModelsBytes, "the rest does not fit")
}

// RoundModel is one model of an ended round.
type RoundModel struct {
	Number int
	Name   string
	// LeftOut is why the model gave no opinion, empty when it gave one.
	LeftOut string
	Detail  string
}

// RoundPosition is what one opinion says on a disputed point.
type RoundPosition struct {
	Number   int
	Position string
	// Reaction is empty when the model did not react.
	Reaction string
}

// RoundPoint is a disputed statement.
type RoundPoint struct {
	Statement string
	Positions []RoundPosition
}

// EndedRound is a round of opinions the orchestrator asked for and that ended.
type EndedRound struct {
	TaskID string
	Number int64
	Title  string
	// Link is the address of the task in the web app, empty without one.
	Link  string
	State string
	// Reason is the one of the log entry that started the round.
	Reason  string
	Failure string
	Models  []RoundModel
	// What the models wrote.
	Recommendation string
	Decision       string
	Disputed       []RoundPoint
	Agreed         int
}

// cutChars cuts a text to at most limit characters and marks the cut.
func cutChars(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + " [cut]"
}

// roundText writes an ended round. Every text becomes one line, so that none of
// a model reads like a line of the server.
func roundText(r EndedRound) string {
	var b strings.Builder
	line := func(format string, args ...any) { b.WriteString(data(fmt.Sprintf(format, args...)) + "\n") }
	// Escaped before the cut: escaping can make a text longer.
	bounded := func(s string, limit int) string { return cutBytes(data(oneLine(s)), limit) }

	line("- A round of opinions ended: #%d %s (task %s)", r.Number, bounded(r.Title, maxStateTitle), r.TaskID)
	if r.Link != "" {
		line("  Link to the task: %s", r.Link)
	}
	line("  State of the round: %s", r.State)
	if r.Reason != "" {
		line("  You asked for it because: %s", bounded(r.Reason, maxRoundCauseBytes))
	}
	if r.Failure != "" {
		line("  Why it failed or what is missing: %s", bounded(r.Failure, maxRoundCauseBytes))
	}
	for _, m := range r.Models {
		text := fmt.Sprintf("  Opinion %d is of %s", m.Number, bounded(m.Name, maxRoundNameBytes))
		if m.LeftOut != "" {
			text += ", left out (" + m.LeftOut + "): " + bounded(m.Detail, maxRoundWhyBytes)
		}
		line("%s", text)
	}
	if r.Recommendation != "" {
		line("  Recommendation: %s", bounded(r.Recommendation, maxRoundAnswerBytes))
	}
	if r.Decision != "" {
		line("  Decision to take: %s", bounded(r.Decision, maxRoundAnswerBytes))
	}
	line("  Agreed points: %d", r.Agreed)
	line("  Disputed points: %d", len(r.Disputed))

	missing := func(n int) string {
		return fmt.Sprintf("  [cut: %d disputed points are missing, GET /v1/tasks/%s/opinions has them]\n", n, r.TaskID)
	}
	for i, p := range r.Disputed {
		var point strings.Builder
		point.WriteString(data("  Point: "+cutChars(oneLine(p.Statement), maxRoundPointChars)) + "\n")
		for _, pos := range p.Positions {
			reaction := ""
			if pos.Reaction != "" {
				reaction = ", reaction: " + pos.Reaction
			}
			point.WriteString(data(fmt.Sprintf("    Opinion %d%s: %s", pos.Number, reaction,
				cutChars(oneLine(pos.Position), maxRoundPointChars))) + "\n")
		}
		// A point is added whole, and the mark for the rest keeps its place.
		need := point.Len()
		if rest := len(r.Disputed) - i - 1; rest > 0 {
			need += len(missing(rest))
		}
		// One byte stays for the line break that follows the input.
		if b.Len()+need >= MaxRoundBytes {
			b.WriteString(missing(len(r.Disputed) - i))
			break
		}
		b.WriteString(point.String())
	}
	return b.String()
}

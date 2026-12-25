// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// The limits of the API that the command and the MCP tools check before a call.
const (
	// MaxDescription is the most characters of a description.
	MaxDescription = 100000
	// MaxComment is the most characters of a comment.
	MaxComment = 20000
	// MaxMessage is the most characters of a message to the orchestrator.
	MaxMessage = 100000
	// MaxTargetTasks is the most tasks one change of the target release takes.
	MaxTargetTasks = 200
)

// CheckLength refuses a text of more than limit characters. what names the text.
func CheckLength(what, text string, limit int) error {
	if utf8.RuneCountInString(text) > limit {
		return fmt.Errorf("the %s has more than %d characters", what, limit)
	}
	return nil
}

// word is the form in which every value is compared: without the spaces around
// it and in lower case.
func word(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// ParsePriority reads the priority of a task.
func ParsePriority(v string) (gen.Priority, error) {
	p := gen.Priority(word(v))
	if !p.Valid() {
		return "", fmt.Errorf("%q is not a priority: use urgent, high, normal or low", v)
	}
	return p, nil
}

// ParseAskLevel reads how much an agent asks.
func ParseAskLevel(v string) (gen.AskLevel, error) {
	l := gen.AskLevel(word(v))
	if !l.Valid() {
		return "", fmt.Errorf("%q is not an ask level: use everything or owner_decisions", v)
	}
	return l, nil
}

// ParseState reads one state of a task.
func ParseState(v string) (gen.TaskState, error) {
	s := gen.TaskState(word(v))
	if !s.Valid() {
		return "", fmt.Errorf("%q is not a state of a task: use backlog, new, active, needs_attention, done or canceled", v)
	}
	return s, nil
}

// ParseStepStatus reads one step status of a task.
func ParseStepStatus(v string) (gen.StepStatus, error) {
	s := gen.StepStatus(word(v))
	if !s.Valid() {
		return "", fmt.Errorf("%q is not a step status: use waiting, running, waiting_for_person or checking", v)
	}
	return s, nil
}

// ParseLevel reads a level of urgency.
func ParseLevel(v string) (gen.NotificationLevel, error) {
	l := gen.NotificationLevel(word(v))
	if !l.Valid() {
		return "", fmt.Errorf("%q is not a level: use normal, important or urgent", v)
	}
	return l, nil
}

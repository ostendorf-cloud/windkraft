// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bufio"
	"crypto/sha256"
	_ "embed" // The lists of what the releases shipped are embedded.
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// legacyPrompts lists the SHA-256 of the default prompt of every step of every
// release before the rules came from a skills repository, one line each:
// the key of the step, a space and the hash. The prompts themselves are not
// kept. scripts/legacy_prompts.py writes the file.
//
//go:embed legacy_prompts.txt
var legacyPrompts string

// legacyStructures lists the SHA-256 of the structure of every default workflow
// a release up to 0.8 shipped, one line each: the key of the built-in workflow,
// a space and the hash. The test of the file computes them from the documents
// in testdata/releases, which the releases wrote.
//
//go:embed legacy_structures.txt
var legacyStructures string

var (
	legacyPromptSet    = sync.OnceValue(func() map[string]bool { return lineSet(legacyPrompts) })
	legacyStructureSet = sync.OnceValue(func() map[string]bool { return lineSet(legacyStructures) })
)

func lineSet(text string) map[string]bool {
	set := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" && !strings.HasPrefix(line, "#") {
			set[line] = true
		}
	}
	return set
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isDefaultPrompt(stepKey, prompt string) bool {
	return legacyPromptSet()[stepKey+" "+hashOf([]byte(strings.TrimSpace(prompt)))]
}

// isReleaseHumanText reports whether a release shipped this instruction for the
// human step with this key.
func isReleaseHumanText(stepKey, text string) bool {
	if stepKey == "answers" && text == "Answer the questions of the agent. A recommended answer is filled in: change it where you disagree." {
		return true // Up to 0.2.
	}
	all, err := Builtins()
	if err != nil {
		return false
	}
	for _, s := range all[0].Steps {
		if s.Key == stepKey && s.Human != nil && s.Human.Instruction != nil {
			return *s.Human.Instruction == text
		}
	}
	return false
}

// structureHash hashes everything about the steps but the instruction texts and
// the run settings of agent steps: what runs them and their time limit.
func structureHash(steps []gen.Step) string {
	type part struct {
		Key          string        `json:"key"`
		Name         string        `json:"name"`
		Type         gen.StepType  `json:"type"`
		Outcomes     []gen.Outcome `json:"outcomes"`
		MaxVisits    *int          `json:"max_visits,omitempty"`
		SkipUser     bool          `json:"skip_for_user_tasks,omitempty"`
		Independent  bool          `json:"independent,omitempty"`
		ResultSchema string        `json:"result_schema,omitempty"`
		ReadOthers   bool          `json:"read_other_repositories,omitempty"`
		Timeout      int           `json:"timeout_seconds,omitempty"`
		HumanKind    string        `json:"kind,omitempty"`
		SkipNoQ      bool          `json:"skip_without_questions,omitempty"`
		Action       string        `json:"action,omitempty"`
	}
	set := func(b *bool) bool { return b != nil && *b }
	var parts []part
	for _, s := range Normalize(steps) {
		p := part{Key: s.Key, Name: s.Name, Type: s.Type, Outcomes: s.Outcomes, MaxVisits: s.MaxVisits, SkipUser: set(s.SkipForUserTasks)}
		if a := s.Agent; a != nil {
			p.Independent, p.ReadOthers = set(a.Independent), set(a.ReadOtherRepositories)
			p.ResultSchema = string(*a.ResultSchema)
		}
		if h := s.Human; h != nil {
			p.HumanKind, p.SkipNoQ = string(h.Kind), set(h.SkipWithoutQuestions)
		}
		if c := s.Check; c != nil {
			p.Action, p.Timeout = string(c.Action), *c.TimeoutSeconds
		}
		parts = append(parts, p)
	}
	data, err := json.Marshal(parts)
	if err != nil {
		return "" // Strings, numbers and booleans always encode.
	}
	return hashOf(data)
}

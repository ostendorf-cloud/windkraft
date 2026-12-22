// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// CurrentShape is the version of the stored document. A change of the shape of
// a step raises it, and Load converts every older shape to the current one,
// so a reader never sees an old shape. Never reuse a number.
//
// Shape 2: an agent step names skills, a result schema and an optional
// instruction in place of a prompt.
//
// Shape 3: the workflow has rules, and an agent step has an instruction and no
// skills.
const CurrentShape = 3

type document struct {
	Shape int             `json:"shape"`
	Rules string          `json:"rules"`
	Steps json.RawMessage `json:"steps"`
	// ReleaseTimeouts is in the document of a built-in workflow only: the time
	// limit of each agent step, by key, as the release wrote it. A stored limit
	// that differs was set by a person.
	ReleaseTimeouts map[string]int `json:"release_timeouts,omitempty"`
}

// Marshal writes the rules and the steps as the document the database stores.
func Marshal(rules string, steps []gen.Step) ([]byte, error) {
	return marshal(rules, steps, nil)
}

func marshal(rules string, steps []gen.Step, releaseTimeouts map[string]int) ([]byte, error) {
	raw, err := json.Marshal(steps)
	if err != nil {
		return nil, fmt.Errorf("encode steps: %w", err)
	}
	return json.Marshal(document{Shape: CurrentShape, Rules: rules, Steps: raw, ReleaseTimeouts: releaseTimeouts})
}

// ShapeOf returns the shape a stored document has.
func ShapeOf(raw []byte) (int, error) {
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return 0, fmt.Errorf("read workflow document: %w", err)
	}
	return doc.Shape, nil
}

// Load reads a stored document, converts an older shape and checks the
// structure of the steps. Every reader of a stored workflow uses it. A
// document that fails here is damaged or newer than this program.
func Load(raw []byte) (string, []gen.Step, error) {
	s, err := load(raw)
	return s.rules, s.steps, err
}

// stored is a document that was read and, when it had to be, converted.
type stored struct {
	shape int
	rules string
	steps []gen.Step
	// releaseTimeouts is empty for a workflow of a person and for an older shape.
	releaseTimeouts map[string]int
	// own are the keys of the steps of an older shape that had a text or skills
	// of their own.
	own []string
	// leftOut says, per step, what did not fit into the instruction of a step
	// of an older shape.
	leftOut []string
}

func load(raw []byte) (stored, error) {
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return stored{}, fmt.Errorf("read workflow document: %w", err)
	}
	out := stored{shape: doc.Shape, rules: doc.Rules, releaseTimeouts: doc.ReleaseTimeouts}
	switch doc.Shape {
	case CurrentShape:
		// Lenient: a field this program does not know is ignored, so a newer
		// program can add one without breaking an older reader.
		if err := json.Unmarshal(doc.Steps, &out.steps); err != nil {
			return stored{}, fmt.Errorf("read steps of shape %d: %w", doc.Shape, err)
		}
	case 1, 2:
		rules, err := ReleaseRules()
		if err != nil {
			return stored{}, err
		}
		out.rules = rules
		if err := out.convert(doc.Steps); err != nil {
			return stored{}, err
		}
	default:
		// A newer shape is refused. An older one converts above.
		return stored{}, fmt.Errorf("workflow document has shape %d, this program reads shape %d", doc.Shape, CurrentShape)
	}
	if fields := ValidateStructure(out.steps); len(fields) > 0 {
		return stored{}, fmt.Errorf("workflow document is invalid at %s", fields[0].Field)
	}
	return out, nil
}

// oldStep is what the steps of shape 1 and 2 held beyond the ones of today.
type oldStep struct {
	Agent *struct {
		// Prompt is of shape 1.
		Prompt string `json:"prompt"`
		// Skills and Instruction are of shape 2.
		Skills      []string `json:"skills"`
		Instruction string   `json:"instruction"`
	} `json:"agent"`
}

// convert maps the steps of shape 1 or 2 to the current shape.
func (out *stored) convert(raw json.RawMessage) error {
	if err := json.Unmarshal(raw, &out.steps); err != nil {
		return fmt.Errorf("read steps of shape %d: %w", out.shape, err)
	}
	var old []oldStep
	if err := json.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("read steps of shape %d: %w", out.shape, err)
	}
	for i := range out.steps {
		s := &out.steps[i]
		if s.Type == gen.StepTypeHuman && s.Human != nil && s.Human.Instruction != nil && !isReleaseHumanText(s.Key, *s.Human.Instruction) {
			out.own = append(out.own, s.Key)
		}
		if s.Type != gen.StepTypeAgent || s.Agent == nil || old[i].Agent == nil {
			continue
		}
		skills, instruction := old[i].Agent.Skills, strings.TrimSpace(old[i].Agent.Instruction)
		a := *s.Agent
		if out.shape == 1 {
			// An agent step of shape 1 has a prompt and is skipped for tasks
			// of people when it cannot create work.
			skills, instruction = nil, strings.TrimSpace(old[i].Agent.Prompt)
			schema := gen.Work
			if s.SkipForUserTasks != nil && *s.SkipForUserTasks {
				schema = gen.Judgment
			}
			a.ResultSchema = &schema
		}
		// A default prompt of a release is not a text of the person. A step
		// without any text names the skill of its key, as a default step does.
		if instruction != "" && isDefaultPrompt(s.Key, instruction) {
			instruction = ""
		}
		if instruction == "" && len(skills) == 0 {
			skills = []string{defaultSkill(s.Key)}
		}
		if instruction != "" || !slices.Equal(skills, []string{defaultSkill(s.Key)}) {
			out.own = append(out.own, s.Key)
		}
		var leftOut []string
		a.Instruction, leftOut = compose(skills, instruction)
		if len(leftOut) > 0 {
			out.leftOut = append(out.leftOut, fmt.Sprintf("step %s: %s", s.Key, strings.Join(leftOut, ", ")))
		}
		s.Agent = &a
	}
	return nil
}

// defaultSkill returns the name of the skill that held the rules of a default
// step up to shape 2: windkraft- and the key of the step, with a dash in place
// of an underscore.
func defaultSkill(key string) string { return "windkraft-" + strings.ReplaceAll(key, "_", "-") }

// coreSkill held the rules of every step. They are the rules of the workflow now.
const coreSkill = "windkraft-core"

// compose builds the instruction of a step that named skills: the built-in
// text of each windkraft skill, a sentence that names the other skills, then
// the own instruction. The own instruction wins when the result is over the
// limit. It returns what was left out.
func compose(skills []string, own string) (string, []string) {
	type part struct {
		text  string
		names []string
	}
	var parts []part
	var others []string
	for _, name := range skills {
		if name == coreSkill {
			continue
		}
		key, ok := strings.CutPrefix(name, "windkraft-")
		if ok {
			if text, found := builtinInstruction(strings.ReplaceAll(key, "-", "_")); found {
				parts = append(parts, part{strings.TrimSpace(text), []string{name}})
				continue
			}
		}
		others = append(others, name)
	}
	if len(others) > 0 {
		parts = append(parts, part{fmt.Sprintf("Use these skills when a plugin has them: %s.", strings.Join(others, ", ")), others})
	}
	const separator = "\n\n"
	size := len(own)
	var texts, leftOut []string
	for _, p := range parts {
		add := len(p.text)
		if size > 0 {
			add += len(separator)
		}
		if size+add > maxInstructionLength {
			leftOut = append(leftOut, p.names...)
			continue
		}
		size += add
		texts = append(texts, p.text)
	}
	if own != "" {
		texts = append(texts, own)
	}
	return strings.Join(texts, separator), leftOut
}

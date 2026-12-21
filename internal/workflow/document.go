// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// CurrentShape is the version of the stored document. A change of the shape of
// a step raises it, and Load converts every older shape to the current one,
// so a reader never sees an old shape. Never reuse a number.
//
// Shape 2: an agent step names skills, a result schema and an optional
// instruction in place of a prompt.
const CurrentShape = 2

type document struct {
	Shape int             `json:"shape"`
	Steps json.RawMessage `json:"steps"`
}

// Marshal writes the steps as the document the database stores.
func Marshal(steps []gen.Step) ([]byte, error) {
	raw, err := json.Marshal(steps)
	if err != nil {
		return nil, fmt.Errorf("encode steps: %w", err)
	}
	return json.Marshal(document{Shape: CurrentShape, Steps: raw})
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
func Load(raw []byte) ([]gen.Step, error) {
	steps, _, err := load(raw)
	return steps, err
}

// load is Load and also returns the keys of the steps that kept a prompt of
// shape 1 as their own instruction.
func load(raw []byte) ([]gen.Step, []string, error) {
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, fmt.Errorf("read workflow document: %w", err)
	}
	var steps []gen.Step
	var kept []string
	switch doc.Shape {
	case CurrentShape:
		// Lenient: a field this program does not know is ignored, so a newer
		// program can add one without breaking an older reader.
		if err := json.Unmarshal(doc.Steps, &steps); err != nil {
			return nil, nil, fmt.Errorf("read steps of shape %d: %w", doc.Shape, err)
		}
	case 1:
		var err error
		if steps, kept, err = convertShape1(doc.Steps); err != nil {
			return nil, nil, err
		}
	default:
		// A newer shape is refused. An older one converts above.
		return nil, nil, fmt.Errorf("workflow document has shape %d, this program reads shape %d", doc.Shape, CurrentShape)
	}
	if fields := ValidateStructure(steps); len(fields) > 0 {
		return nil, nil, fmt.Errorf("workflow document is invalid at %s", fields[0].Field)
	}
	return steps, kept, nil
}

// convertShape1 maps the steps of shape 1 to shape 2. An agent step of shape 1
// has a prompt and is skipped for tasks of people when it cannot create work.
//
//   - The result schema is judgment for a step skipped for tasks of people,
//     else work.
//   - A prompt that is the default prompt of a release, or empty, is replaced
//     by the skill of the step.
//   - Any other prompt stays as the instruction of the step, without skills.
func convertShape1(raw json.RawMessage) ([]gen.Step, []string, error) {
	var steps []gen.Step
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, nil, fmt.Errorf("read steps of shape 1: %w", err)
	}
	var old []struct {
		Agent *struct {
			Prompt string `json:"prompt"`
		} `json:"agent"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return nil, nil, fmt.Errorf("read steps of shape 1: %w", err)
	}
	var kept []string
	for i := range steps {
		s := &steps[i]
		if s.Type != gen.StepTypeAgent || s.Agent == nil {
			continue
		}
		a := *s.Agent
		schema := gen.Work
		if s.SkipForUserTasks != nil && *s.SkipForUserTasks {
			schema = gen.Judgment
		}
		a.ResultSchema = &schema
		prompt := ""
		if old[i].Agent != nil {
			prompt = strings.TrimSpace(old[i].Agent.Prompt)
		}
		// A step without any text names the skill of its key, as a default step does.
		if prompt == "" || isDefaultPrompt(s.Key, prompt) {
			skills := []gen.SkillName{DefaultSkill(s.Key)}
			a.Skills, a.Instruction = &skills, nil
		} else {
			skills := []gen.SkillName{}
			a.Skills = &skills
			if prompt != "" {
				a.Instruction = &prompt
			}
			kept = append(kept, s.Key)
		}
		s.Agent = &a
	}
	return steps, kept, nil
}

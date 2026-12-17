// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"encoding/json"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// CurrentShape is the version of the stored document. A change of the shape of
// a step raises it, and Load converts every older shape to the current one,
// so a reader never sees an old shape. Never reuse a number.
const CurrentShape = 1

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

// Load reads a stored document, converts an older shape and checks the
// structure of the steps. Every reader of a stored workflow uses it. A
// document that fails here is damaged or newer than this program.
func Load(raw []byte) ([]gen.Step, error) {
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("read workflow document: %w", err)
	}
	var steps []gen.Step
	switch doc.Shape {
	case CurrentShape:
		// Lenient: a field this program does not know is ignored, so a newer
		// program can add one without breaking an older reader.
		if err := json.Unmarshal(doc.Steps, &steps); err != nil {
			return nil, fmt.Errorf("read steps of shape %d: %w", doc.Shape, err)
		}
	default:
		// An older shape converts here: decode it, map it to the current
		// shape and carry on. A newer one is refused.
		return nil, fmt.Errorf("workflow document has shape %d, this program reads shape %d", doc.Shape, CurrentShape)
	}
	if fields := ValidateStructure(steps); len(fields) > 0 {
		return nil, fmt.Errorf("workflow document is invalid at %s", fields[0].Field)
	}
	return steps, nil
}

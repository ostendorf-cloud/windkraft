// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"encoding/json"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ChoiceFromJSON reads a choice a column of the settings holds. An empty value
// is no choice.
func ChoiceFromJSON(raw []byte) (*gen.RunChoice, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var c gen.RunChoice
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("read a run choice: %w", err)
	}
	return &c, nil
}

// ChoiceToJSON writes a choice for a column of the settings. No choice is nil.
func ChoiceToJSON(c *gen.RunChoice) ([]byte, error) {
	if c == nil {
		return nil, nil
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("write a run choice: %w", err)
	}
	return raw, nil
}

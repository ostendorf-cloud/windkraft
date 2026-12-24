// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
)

// renderNotes writes the notes as the next turn reads them.
func renderNotes(n gen.OrchestratorNotes) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(n.Text))
	if len(n.Open) > 0 {
		b.WriteString("\nOpen:")
		for _, o := range n.Open {
			fmt.Fprintf(&b, "\n- %s: %s", o.Id, strings.Join(strings.Fields(o.Text), " "))
		}
	}
	return strings.TrimSpace(b.String())
}

func decodeNotes(raw []byte) (gen.OrchestratorNotes, error) {
	var n gen.OrchestratorNotes
	if len(raw) == 0 {
		return n, nil
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return n, fmt.Errorf("read the notes: %w", err)
	}
	return n, nil
}

// checkNotes refuses notes that are too long or that drop an open point of the
// notes before without a reason. It returns what is wrong, or "".
func checkNotes(before, next gen.OrchestratorNotes) string {
	if n := len(renderNotes(next)); n > brief.MaxTurnNotesBytes {
		return fmt.Sprintf("The notes have %d bytes, more than %d.", n, brief.MaxTurnNotesBytes)
	}
	known := map[string]bool{}
	for _, o := range next.Open {
		if known[o.Id] {
			return "Two open points of the notes have the same id."
		}
		known[o.Id] = true
	}
	for _, c := range next.Closed {
		if known[c.Id] {
			return "An id of the notes is both open and closed."
		}
		known[c.Id] = true
	}
	var missing []string
	for _, o := range before.Open {
		if !known[o.Id] {
			missing = append(missing, o.Id)
		}
	}
	if len(missing) > 0 {
		return "The notes drop open points without a reason: put each of these ids into open or closed: " + strings.Join(missing, ", ") + "."
	}
	return ""
}

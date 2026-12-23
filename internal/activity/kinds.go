// SPDX-License-Identifier: Elastic-2.0

package activity

import "github.com/ostendorf-cloud/windkraft/internal/api/gen"

// reasonNoAudience is the reason of a wait for a person whose stay does not say
// who must act.
const reasonNoAudience = "no_audience"

// The waiting reasons that belong to a kind of their own. They are the values
// internal/engine records. Every other one is of the kind other.
var waitingKinds = map[string]gen.TaskActivityKind{
	"no_slot":          gen.TaskActivityKindRunner,
	"runner_refused":   gen.TaskActivityKindRunner,
	"runner_not_ready": gen.TaskActivityKindRunner,
	"no_runner":        gen.TaskActivityKindRunner,
	"limit_pause":      gen.TaskActivityKindLimit,
	"below_reserve":    gen.TaskActivityKindLimit,
	"budget_spent":     gen.TaskActivityKindLimit,
	"dependency":       gen.TaskActivityKindDependency,
}

// kindOf puts an open task, or a stay of it, into exactly one kind and names
// the reason within the kind. It is not for a task in the backlog, done or
// canceled.
func kindOf(state, stepStatus, audience, reason string) (gen.TaskActivityKind, string) {
	switch {
	case state == "new":
		return gen.TaskActivityKindOther, "new"
	case state == "needs_attention" || stepStatus == "waiting_for_person":
		switch audience {
		case "person":
			return gen.TaskActivityKindPerson, ""
		case "orchestrator":
			return gen.TaskActivityKindOrchestrator, ""
		}
		return gen.TaskActivityKindOther, reasonNoAudience
	case stepStatus == "running":
		return gen.TaskActivityKindRunning, ""
	case stepStatus == "checking":
		return gen.TaskActivityKindChecking, ""
	case stepStatus == "waiting":
		if k, ok := waitingKinds[reason]; ok {
			return k, reason
		}
		return gen.TaskActivityKindOther, reason
	}
	return gen.TaskActivityKindOther, ""
}

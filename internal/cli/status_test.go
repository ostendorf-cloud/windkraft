// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A caught secret cannot be held, so its row does not show the hold of the task
// that printed it.
func TestNeedsItemLeavesTheHoldOfTheTaskOffASecret(t *testing.T) {
	task := &gen.TaskSummary{Number: 7, Hold: &gen.TaskHold{Reason: "Waits for the release."}}

	secret := NeedsItem(gen.InboxItem{Kind: gen.InboxKindSecret, Task: task, Secret: &gen.CaughtSecret{Source: gen.SecretSourceVariable}})
	if secret.Hold != nil {
		t.Errorf("hold of a secret = %q, want none", secret.Hold.Reason)
	}
	if waiting := NeedsItem(gen.InboxItem{Kind: gen.InboxKindTask, Task: task}); waiting.Hold == nil {
		t.Error("hold of a waiting task is missing")
	}
}

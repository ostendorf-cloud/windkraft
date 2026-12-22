// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A program without an account takes no run, so a sign-in alone is not enough.
func TestSignInMessageNamesTheNeedOfAnAccount(t *testing.T) {
	list := []gen.HostSignIn{{AgentType: "codex", Command: "codex login"}}
	msg := SignInMessage(list)
	if !strings.Contains(msg, "without an account on the page Providers") {
		t.Errorf("message = %q", msg)
	}
	if got := SignInFromMessage(msg); !slices.Equal(got, list) {
		t.Errorf("commands = %v", got)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A program without an account takes no run, so a sign-in alone is not enough.
func TestSignInMessageNamesTheSectionOfTheHost(t *testing.T) {
	list := []gen.HostSignIn{{AgentType: "codex", Command: "codex login"}}
	msg := SignInMessage(list)
	for _, want := range []string{"the section Accounts and sign-in", "without an account"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message = %q, want %q", msg, want)
		}
	}
	if got := SignInFromMessage(msg); !slices.Equal(got, list) {
		t.Errorf("commands = %v", got)
	}
}

// An operation that ran before the section existed keeps its message.
func TestSignInFromMessageReadsAnOldMessage(t *testing.T) {
	old := "Sign in to each agent on the host, as the user windkraft. A signed-out agent gets no run, and neither does one without an account on the page Providers.\n" +
		"claude: sudo -u windkraft -i claude auth login"
	want := []gen.HostSignIn{{AgentType: "claude", Command: "sudo -u windkraft -i claude auth login"}}
	if got := SignInFromMessage(old); !slices.Equal(got, want) {
		t.Errorf("commands = %v", got)
	}
}

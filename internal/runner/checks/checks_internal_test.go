// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"strings"
	"testing"
)

func TestGitHubCutsAtCharacters(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("a", 999)
	got := ghError("gh api", Output{ExitCode: 1, Stderr: prefix + "🌍"}).Error()
	if got != "gh api failed with exit code 1: "+prefix+"..." {
		t.Errorf("got %q", got)
	}
}

func TestMergeBody(t *testing.T) {
	t.Parallel()
	const sign = "Signed-off-by: Me <me@example.com>"
	tests := []struct{ name, body, want string }{
		{"empty", "", sign},
		{"plain", "Why.", "Why.\n\n" + sign},
		{"keeps people", "Why.\n\nCo-authored-by: Alice <a@example.com>\nSigned-off-by: Bob <b@example.com>", "Why.\n\nCo-authored-by: Alice <a@example.com>\nSigned-off-by: Bob <b@example.com>\n" + sign},
		{"drops AI trailers", "Why.\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nco-authored-by: GitHub Copilot <c@example.com>", "Why.\n\n" + sign},
		{"keeps a person whose name holds a short word", "Why.\n\nCo-authored-by: Rai Kowalski <rai@example.com>\nCo-authored-by: Ali <ali@example.com>", "Why.\n\nCo-authored-by: Rai Kowalski <rai@example.com>\nCo-authored-by: Ali <ali@example.com>\n\n" + sign},
		{"keeps text that mentions AI and generated", "This AI feature generated with care a report.\nGenerated tests were added.", "This AI feature generated with care a report.\nGenerated tests were added.\n\n" + sign},
		{"drops a robot line", "Why.\n🤖 Made by a bot", "Why.\n\n" + sign},
		{"drops generated lines", "Why.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)", "Why.\n\n" + sign},
		{"keeps emoji of people", "Why 🤖 robots.", "Why 🤖 robots.\n\n" + sign},
		{"own sign-off once", "Why.\n\n" + sign, "Why.\n\n" + sign},
		{"own sign-off once with CRLF", "Why.\r\n\r\n" + sign + " \r\n", "Why.\n\n" + sign},
		{"keeps a person named Claude as author line in text", "Claude wrote this chapter.", "Claude wrote this chapter.\n\n" + sign},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mergeBody(tt.body, sign); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRepeatCleansInvalidInputBeforeTheCut(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("x", maxReason-2)
	c := Checker{Exec: func(context.Context, string, ...string) (Output, error) {
		return Output{ExitCode: 1, Stderr: "gh: \xff" + prefix + "界"}, nil
	}}
	_, failure := c.request(t.Context(), "repos/example/shop")
	if failure == nil || failure.text != prefix {
		t.Errorf("got %v", failure)
	}
}

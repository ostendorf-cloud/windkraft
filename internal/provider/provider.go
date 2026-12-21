// SPDX-License-Identifier: Elastic-2.0

// Package provider holds what the server knows about the model families of
// the agent programs and the accounts they sign in with.
package provider

// Model families of an account.
const (
	Anthropic = "anthropic"
	OpenAI    = "openai"
	Google    = "google"
	Other     = "other"
)

// DefaultFamily is the family an account gets when a runner names it before an
// admin did: the family the agent type belongs to.
func DefaultFamily(agentType string) string {
	switch agentType {
	case "claude":
		return Anthropic
	case "codex":
		return OpenAI
	case "antigravity":
		return Google
	default:
		return Other
	}
}

// Fits reports whether an account of the family can sign in an agent type.
// Claude Code, Codex and Antigravity each speak to one family. OpenCode takes
// any provider, so it fits every family.
func Fits(agentType, family string) bool {
	if agentType == "opencode" {
		return true
	}
	return DefaultFamily(agentType) == family
}

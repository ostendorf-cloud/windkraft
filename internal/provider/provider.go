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

// AgentType is the agent program an account of a family signs in with: the
// inverse of DefaultFamily.
func AgentType(family string) string {
	switch family {
	case Anthropic:
		return "claude"
	case OpenAI:
		return "codex"
	case Google:
		return "antigravity"
	default:
		return "opencode"
	}
}

// SignInCommand is the command a person runs on the host to sign the program of an agent type in.
// It is empty for a program without a login of its own.
func SignInCommand(agentType string) string {
	switch agentType {
	case "claude":
		return "claude auth login"
	case "codex":
		return "codex login --device-auth"
	case "antigravity":
		return "agy login --no-browser"
	default:
		return ""
	}
}

// SPDX-License-Identifier: Elastic-2.0

package provider

import (
	"regexp"
	"strings"
)

// models maps a model name to its family. A session stores the name it was
// started with, so it holds the aliases of the workflow defaults next to the
// ids. A model that is not here has no family: there is no prefix rule, so a
// new name shows as unknown until it is added.
//
// A new model also needs a price in prices.go, or a reason in unpriced there. A
// test fails without one.
//
// Sources: the Anthropic ids and aliases of the workflow defaults, the OpenAI
// ids on developers.openai.com, and the Google ids that the pinned Antigravity
// CLI (agy 1.6.1) names in its model list.
var models = buildModels()

// knownModels are the names offered for a choice, per agent type, in the order
// the app shows them. The API accepts any other name that fits its pattern.
//
// Sources, per program:
//   - Claude Code 2.1.354: the aliases its `--model` help names (fable, opus,
//     sonnet) and haiku.
//   - Codex 0.179.0: the slugs with the visibility "list" of `codex debug
//     models`, in its own priority order.
//   - Antigravity agy 1.6.1: the list of `agy models`, which needs a login. The
//     names are the ones that list held when the table above was built.
//   - OpenCode: no list. It takes the name of any provider the user set up, as
//     provider/model, so a person types it.
var knownModels = map[string][]string{
	"claude": {"opus", "sonnet", "haiku", "fable"},
	"codex": {
		"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6-astra", "gpt-6.1-sol", "gpt-6.1-terra",
		"gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5",
	},
	"antigravity": antigravityModels(),
	"opencode":    {},
}

func antigravityModels() []string {
	var out []string
	for _, name := range []string{"carbon", "argon", "neon", "hydrogen"} {
		out = append(out, "gemini-4-"+name)
		for _, effort := range []string{"low", "medium", "high", "xhigh"} {
			out = append(out, "gemini-4-"+name+"-"+effort)
		}
	}
	for _, v := range []string{"3.8", "3.7", "3.6", "3.5"} {
		out = append(out, "gemini-"+v+"-flash-low", "gemini-"+v+"-flash-high")
	}
	out = append(out,
		"gemini-3.5-flash-lite", "gemini-3.1-pro-preview", "gemini-3.1-pro-low", "gemini-3.1-flash-lite",
		"gemini-3.1-flash-lite-preview", "gemini-3-pro-preview", "gemini-3-flash-preview",
	)
	for _, base := range []string{"claude-opus-5-5", "claude-sonnet-5-5"} {
		for _, effort := range []string{"low", "medium", "high", "max"} {
			out = append(out, base+"-"+effort)
		}
	}
	return out
}

// thinkingLevels are the thinking levels a choice may name, per agent type. A
// level passes to the program as the level of the same name.
//
// Sources, per program, checked with the versions pinned in mise.toml:
//   - Claude Code 2.1.354: `--effort <level>` takes low, medium, high, xhigh and
//     max.
//   - Codex 0.179.0: `-c model_reasoning_effort=<level>`, the only switch that
//     `codex exec --help` names. `codex debug models` lists low, medium and high
//     for every model in knownModels.
//   - Antigravity agy 1.6.1: `--effort <level>` takes none, low, medium, high,
//     xhigh and max.
//   - OpenCode: no switch is checked for the pinned version, so it has none.
//
// The contract stops at high: the higher levels of the programs stay out.
var thinkingLevels = map[string][]string{
	"claude":      {"low", "medium", "high"},
	"codex":       {"low", "medium", "high"},
	"antigravity": {"low", "medium", "high"},
	"opencode":    {},
}

// levelSuffix matches a model name that already ends in a level.
var levelSuffix = regexp.MustCompile(`-(low|medium|high|xhigh|max)$`)

// ThinkingLevels returns the thinking levels a choice with this agent type and
// model may name. The list is a copy. Antigravity models whose name ends in a
// level have none: the name is the switch there, and a second one would
// contradict it.
func ThinkingLevels(agentType, model string) []string {
	if agentType == "antigravity" && levelSuffix.MatchString(strings.ToLower(strings.TrimSpace(model))) {
		return []string{}
	}
	return append([]string{}, thinkingLevels[agentType]...)
}

// AllThinkingLevels returns the thinking levels of every agent type, for a
// choice without a model.
func AllThinkingLevels() map[string][]string {
	out := make(map[string][]string, len(thinkingLevels))
	for k := range thinkingLevels {
		out[k] = ThinkingLevels(k, "")
	}
	return out
}

// KnownModels returns the model names offered for an agent type. The list is
// a copy. An agent type without a list gets an empty one.
func KnownModels(agentType string) []string {
	return append([]string{}, knownModels[agentType]...)
}

// AllKnownModels returns the offered model names of every agent type.
func AllKnownModels() map[string][]string {
	out := make(map[string][]string, len(knownModels))
	for k := range knownModels {
		out[k] = KnownModels(k)
	}
	return out
}

func buildModels() map[string]string {
	m := map[string]string{}
	add := func(family string, names ...string) {
		for _, n := range names {
			m[n] = family
		}
	}
	add(Anthropic,
		"fable", "opus", "sonnet", "haiku",
		"claude-fable-5-2",
		"claude-opus-5-5", "claude-opus-5-6",
		"claude-sonnet-5-5", "claude-sonnet-5-6",
		"claude-haiku-5-5",
	)
	// Antigravity offers the Claude models with an effort suffix.
	for _, base := range []string{"claude-opus-5-5", "claude-sonnet-5-5"} {
		for _, effort := range []string{"low", "medium", "high", "max"} {
			add(Anthropic, base+"-"+effort)
		}
	}
	add(OpenAI,
		"gpt-6-astra", "gpt-6.2-astra", "gpt-6.3-astra", "gpt-6.2-sol",
		"gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-sol", "gpt-6-luna",
		"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5",
	)
	add(Google,
		"gemini-3-pro-preview", "gemini-3-flash-preview",
		"gemini-3.1-pro-preview", "gemini-3.1-pro-low",
		"gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview",
	)
	for _, v := range []string{"3.5", "3.6", "3.7", "3.8"} {
		add(Google, "gemini-"+v+"-flash-low", "gemini-"+v+"-flash-high")
	}
	add(Google, "gemini-3.5-flash-lite")
	for _, name := range []string{"carbon", "argon", "neon", "hydrogen"} {
		add(Google, "gemini-4-"+name)
		for _, effort := range []string{"low", "medium", "high", "xhigh"} {
			add(Google, "gemini-4-"+name+"-"+effort)
		}
	}
	return m
}

var (
	bracketSuffix = regexp.MustCompile(`\[[^\]]*\]$`)
	dateSuffix    = regexp.MustCompile(`-\d{8}$`)
)

// FamilyOfModel returns the family of a model name. A trailing [...] such as
// [1m] and a trailing -YYYYMMDD date are removed before the match. ok is false
// for an empty name and for a model that is not in the table.
func FamilyOfModel(model string) (family string, ok bool) {
	family, ok = models[normalizeModel(model)]
	return family, ok
}

// normalizeModel returns the name the tables of this package use: in lower case,
// without a trailing [...] and without a trailing date.
func normalizeModel(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	name = bracketSuffix.ReplaceAllString(name, "")
	return dateSuffix.ReplaceAllString(name, "")
}

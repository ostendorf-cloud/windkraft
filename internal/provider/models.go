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
// Sources: the Anthropic ids and aliases of the workflow defaults, the OpenAI
// ids on developers.openai.com, and the Google ids that the pinned Antigravity
// CLI (agy 1.6.1) names in its model list.
var models = buildModels()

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
	name := strings.ToLower(strings.TrimSpace(model))
	name = bracketSuffix.ReplaceAllString(name, "")
	name = dateSuffix.ReplaceAllString(name, "")
	family, ok = models[name]
	return family, ok
}

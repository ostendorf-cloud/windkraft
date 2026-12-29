// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The limits of a RunContext. The runner leaves out an entry outside them, the
// server stores a value outside them as unknown.
const (
	MaxRunPlugins         = 100
	MaxPluginIDBytes      = 200
	MaxPluginVersionBytes = 100
	MaxRunSkills          = 100
	MaxSkillNameBytes     = 200
)

// RunContext is what a run was started with and what of it the agent used. A
// nil value is unknown, an empty list is none.
type RunContext struct {
	Reading *Reading `json:"reading,omitempty"`
	// BriefBytes is the size of the brief file as the agent gets it.
	BriefBytes *int64 `json:"brief_bytes"`
	// Plugins are the plugins the session loads, without built-in ones.
	Plugins []RunPlugin `json:"plugins"`
	// Skills are the names of the used skills, each once, sorted.
	Skills []string `json:"skills"`
}

// RunPlugin is one loaded plugin.
type RunPlugin struct {
	// ID is name@marketplace.
	ID string `json:"id"`
	// Version can be empty.
	Version string `json:"version"`
}

// Valid tells whether the plugin is inside the limits.
func (p RunPlugin) Valid() bool {
	return p.ID != "" && validText(p.ID, MaxPluginIDBytes) && validText(p.Version, MaxPluginVersionBytes)
}

// ValidSkillName tells whether a name of a skill is inside the limits.
func ValidSkillName(name string) bool { return name != "" && validText(name, MaxSkillNameBytes) }

// ValidBriefBytes tells whether the size is unknown or possible.
func ValidBriefBytes(n *int64) bool { return n == nil || *n >= 0 }

// ValidPlugins tells whether the list is inside the limits.
func ValidPlugins(plugins []RunPlugin) bool {
	return len(plugins) <= MaxRunPlugins && !slices.ContainsFunc(plugins, func(p RunPlugin) bool { return !p.Valid() })
}

// ValidSkills tells whether the list is inside the limits.
func ValidSkills(names []string) bool {
	return len(names) <= MaxRunSkills && !slices.ContainsFunc(names, func(n string) bool { return !ValidSkillName(n) })
}

func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

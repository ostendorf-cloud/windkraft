// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"regexp"
	"slices"
	"strings"
)

// Reading contains only bounded observations. Nil collections mean unknown.
type Reading struct {
	AvailableSkills  []string                `json:"available_skills"`
	ExpectedSkills   []string                `json:"expected_skills"`
	MissingSkills    []string                `json:"missing_skills"`
	AvailablePartial bool                    `json:"available_partial,omitempty"`
	ExpectedPartial  bool                    `json:"expected_partial,omitempty"`
	OfferedPartial   bool                    `json:"offered_partial,omitempty"`
	Owners           map[string]string       `json:"owners,omitempty"`
	Sections         map[string]int64        `json:"sections,omitempty"`
	Commands         map[string]CommandStats `json:"commands"`
	Expected         []string                `json:"expected"`
	Available        []string                `json:"available"`
	Missing          []string                `json:"missing"`
	Offered          []string                `json:"offered"`
	Read             []string                `json:"read"`
}

// CommandStats counts command starts and the subset with observed output.
type CommandStats struct {
	Count    int64 `json:"count"`
	Measured int64 `json:"measured"`
	Bytes    int64 `json:"bytes"`
	Largest  int64 `json:"largest"`
	Partial  bool  `json:"partial"`
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*([@:][a-zA-Z0-9][a-zA-Z0-9_.-]*){0,2}$`)

// ValidIdentifiers accepts bounded inventory names without paths or control characters.
func ValidIdentifiers(names []string) bool {
	if len(names) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || len(name) > 200 || !identifier.MatchString(name) {
			return false
		}
		seen[name] = true
	}
	return true
}

// Valid checks group keys, coverage and consistency with the reported brief.
func (r Reading) Valid(size *int64) bool {
	var total int64
	for key, n := range r.Sections {
		if !slices.Contains([]string{"rules", "instruction", "task", "context", "history", "result", "skills"}, key) || n < 0 || n > 1<<30 {
			return false
		}
		total += n
	}
	if r.Sections != nil && (size == nil || total != *size) {
		return false
	}
	for key, c := range r.Commands {
		if !slices.Contains([]string{"brief", "skills", "search", "git", "checks", "files", "other"}, key) ||
			c.Count < 1 || c.Count > 1_000_000 || c.Measured < 0 || c.Measured > c.Count ||
			c.Largest < 0 || c.Largest > 4<<20 || c.Bytes < c.Largest || c.Bytes > c.Measured*c.Largest ||
			(!c.Partial && c.Count != c.Measured) {
			return false
		}
	}
	for _, names := range [][]string{r.Expected, r.Available, r.Missing, r.Offered, r.Read, r.ExpectedSkills, r.AvailableSkills, r.MissingSkills} {
		if !ValidIdentifiers(names) {
			return false
		}
	}
	if r.ExpectedSkills != nil && r.Expected == nil || r.AvailableSkills != nil && r.Available == nil || r.OfferedPartial && len(r.Owners) > 0 {
		return false
	}
	if r.MissingSkills != nil {
		if r.ExpectedSkills == nil || r.Offered == nil || r.OfferedPartial || r.ExpectedPartial {
			return false
		}
		for _, name := range r.MissingSkills {
			if !slices.Contains(r.ExpectedSkills, name) {
				return false
			}
		}
		for _, name := range r.ExpectedSkills {
			if slices.Contains(r.Offered, name) == slices.Contains(r.MissingSkills, name) {
				return false
			}
		}
	}
	if r.Missing != nil && (r.Expected == nil || r.Available == nil) {
		return false
	}
	for _, id := range r.Missing {
		if !slices.Contains(r.Expected, id) {
			return false
		}
	}
	for skill, owner := range r.Owners {
		if !slices.Contains(r.Offered, skill) || !slices.Contains(r.Available, owner) {
			return false
		}
	}
	for _, id := range r.Read {
		if !slices.Contains(r.Offered, id) {
			return false
		}
	}
	return true
}

// Consistent verifies missing observations against the active session inventory.
// A native program can report only the name without the marketplace.
func (r Reading) Consistent(loaded []RunPlugin) bool {
	for _, owner := range r.Owners {
		if !slices.ContainsFunc(loaded, func(p RunPlugin) bool { return p.ID == owner }) {
			return false
		}
	}
	if r.Missing == nil {
		return true
	}
	if loaded == nil {
		return false
	}
	for _, expected := range r.Expected {
		name, _, _ := strings.Cut(expected, "@")
		found := slices.ContainsFunc(loaded, func(p RunPlugin) bool { return p.ID == expected || p.ID == name })
		if found == slices.Contains(r.Missing, expected) {
			return false
		}
	}
	return true
}

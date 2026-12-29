// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type observations struct {
	readonly   string
	files      map[string]string
	candidates map[string]string
	started    map[string]string
	ended      map[string]bool
	stats      map[string]wire.CommandStats
	skills     []string
}

func classify(line string) (string, string) {
	if _, body, ok := strings.Cut(line, " -lc "); ok {
		line = strings.Trim(body, "'\"")
	}
	fields := strings.Fields(line)
	if len(fields) == 0 || strings.ContainsAny(line, "|;&\n`><()") {
		return "other", ""
	}
	switch filepath.Base(fields[0]) {
	case "rg", "grep", "find", "git-grep", "ag":
		return "search", ""
	case "git", "diff":
		return "git", ""
	case "task", "pytest", "golangci-lint":
		return "checks", ""
	case "go", "pnpm", "npm":
		if len(fields) > 1 && slices.Contains([]string{"test", "vet", "lint", "check"}, fields[1]) {
			return "checks", ""
		}
	case "cat", "sed", "head", "tail", "less", "awk", "wc":
		if strings.Contains(line, "WINDKRAFT_BRIEF_FILE") {
			return "brief", ""
		}
		if strings.Contains(line, "SKILL.md") {
			path := strings.Trim(fields[len(fields)-1], "'\"")
			if filepath.Base(fields[0]) == "cat" && len(fields) == 2 && filepath.Base(path) == "SKILL.md" {
				return "skills", path
			}
			return "skills", ""
		}
		return "files", ""
	}
	return "other", ""
}

// A read-only copy can group its skills by category. Resolve only files
// under that copy, without following a link out of the read-only tree.
func (o *observations) skill(path string) string {
	if o.readonly == "" || path == "" {
		return ""
	}
	path = strings.Replace(path, "$WINDKRAFT_READONLY_DIR/", o.readonly+"/", 1)
	rel, err := filepath.Rel(o.readonly, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if (len(parts) != 4 && len(parts) != 5) || parts[1] != "skills" {
		return ""
	}
	name := parts[len(parts)-2]
	if o.files[name] != rel {
		return ""
	}
	root, err := os.OpenRoot(o.readonly)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
			return ""
		}
	}
	if info, err := root.Lstat(rel); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return name
}

func (o *observations) take(e agent.Event) {
	if !e.Final && e.CommandStarted == nil && e.CommandEnded == "" {
		return
	}
	if o.stats == nil {
		o.stats = map[string]wire.CommandStats{}
		o.started = map[string]string{}
		o.candidates = map[string]string{}
		o.ended = map[string]bool{}
	}
	if start := e.CommandStarted; start != nil && !o.ended[start.ID] && o.started[start.ID] == "" && len(o.started) < 100000 {
		group, path := classify(start.Line)
		o.started[start.ID] = group
		if skill := o.skill(path); skill != "" {
			o.candidates[start.ID] = skill
		}
		c := o.stats[group]
		c.Count++
		o.stats[group] = c
	}
	id := e.CommandEnded
	group := o.started[id]
	if id == "" || o.ended[id] {
		return
	}
	o.ended[id] = true
	if group == "" {
		c := o.stats["other"]
		c.Count++
		c.Partial = true
		o.stats["other"] = c
		return
	}
	if skill := o.candidates[id]; skill != "" && e.CommandSucceeded && e.CommandBytes != nil && *e.CommandBytes > 0 && !slices.Contains(o.skills, skill) {
		o.skills = append(o.skills, skill)
	}
	c := o.stats[group]
	if e.CommandBytes != nil {
		c.Measured++
		c.Bytes += *e.CommandBytes
		c.Largest = max(c.Largest, *e.CommandBytes)
	}
	c.Partial = c.Partial || e.CommandTruncated
	o.stats[group] = c
}

func (o *observations) save(m *runMeta) {
	if o.stats == nil {
		return
	}
	r := wire.Reading{}
	if m.Reading != nil {
		r = *m.Reading
	}
	if r.Commands == nil {
		r.Commands = map[string]wire.CommandStats{}
	}
	for key, c := range o.stats {
		prev := r.Commands[key]
		c.Partial = c.Partial || prev.Partial || c.Measured < c.Count
		c.Count += prev.Count
		c.Measured += prev.Measured
		c.Bytes += prev.Bytes
		c.Largest = max(c.Largest, prev.Largest)
		r.Commands[key] = c
	}
	if r.Offered != nil {
		if r.Read == nil && o.stats["skills"].Count == 0 {
			r.Read = []string{}
		}
		for _, name := range o.skills {
			if slices.Contains(r.Offered, name) && !slices.Contains(r.Read, name) {
				r.Read = append(r.Read, name)
			}
		}
	}
	if r.Valid(m.BriefBytes) {
		m.Reading = &r
	}
}

func skillSet(list []plugins.Plugin) ([]string, bool) {
	names := []string{}
	partial := false
	for _, p := range list {
		partial = partial || p.Skills == nil
		names = append(names, p.Skills...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if !wire.ValidIdentifiers(names) || partial && len(names) == 0 {
		return nil, true
	}
	return names, partial
}

func recordInventory(r *wire.Reading, installed []plugins.Plugin) []plugins.Plugin {
	available := []string{}
	var loaded []plugins.Plugin
	for _, p := range installed {
		available = append(available, p.ID)
		if !p.Disabled {
			loaded = append(loaded, p)
		}
	}
	if !wire.ValidIdentifiers(available) {
		return loaded
	}
	r.Available = available
	r.AvailableSkills, r.AvailablePartial = skillSet(installed)
	r.Offered, r.OfferedPartial = skillSet(loaded)
	if r.Expected != nil {
		r.Missing = append([]string{}, plugins.Missing(r.Expected, loaded)...)
		expected := plugins.Enabling(r.Expected, installed)
		r.ExpectedSkills, r.ExpectedPartial = skillSet(expected)
		if len(plugins.Missing(r.Expected, installed)) > 0 {
			r.ExpectedPartial = true
			if len(r.ExpectedSkills) == 0 {
				r.ExpectedSkills = nil
			}
		}
		if !r.ExpectedPartial && !r.OfferedPartial {
			r.MissingSkills = []string{}
			for _, skill := range r.ExpectedSkills {
				if !slices.Contains(r.Offered, skill) {
					r.MissingSkills = append(r.MissingSkills, skill)
				}
			}
		}
	}
	if !r.OfferedPartial {
		owners := map[string]string{}
		for _, p := range loaded {
			for _, skill := range p.Skills {
				if prior, ok := owners[skill]; ok && prior != p.ID {
					owners[skill] = ""
				} else {
					owners[skill] = p.ID
				}
			}
		}
		maps.DeleteFunc(owners, func(_, id string) bool { return id == "" })
		r.Owners = owners
	}
	return loaded
}

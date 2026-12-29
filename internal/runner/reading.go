// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type observations struct {
	started map[string]string
	ended   map[string]bool
	stats   map[string]wire.CommandStats
	skills  []string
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
			if filepath.Base(path) != "SKILL.md" || filepath.Base(filepath.Dir(filepath.Dir(path))) != "skills" {
				return "skills", ""
			}
			return "skills", filepath.Base(filepath.Dir(path))
		}
		return "files", ""
	}
	return "other", ""
}

func (o *observations) take(e agent.Event) {
	if !e.Final && e.CommandStarted == nil && e.CommandEnded == "" {
		return
	}
	if o.stats == nil {
		o.stats = map[string]wire.CommandStats{}
		o.started = map[string]string{}
		o.ended = map[string]bool{}
	}
	if start := e.CommandStarted; start != nil && o.started[start.ID] == "" && len(o.started) < 100000 {
		group, skill := classify(start.Line)
		o.started[start.ID] = group
		if skill != "" && !slices.Contains(o.skills, skill) {
			o.skills = append(o.skills, skill)
		}
		c := o.stats[group]
		c.Count++
		o.stats[group] = c
	}
	id := e.CommandEnded
	group := o.started[id]
	if group == "" || o.ended[id] {
		return
	}
	o.ended[id] = true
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
		if r.Read == nil {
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

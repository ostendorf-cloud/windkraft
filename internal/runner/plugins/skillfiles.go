// SPDX-License-Identifier: Elastic-2.0

package plugins

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// SkillFiles ties inventory names to local paths before the agent starts.
// Only root plugins with a known marketplace source can be matched here.
func SkillFiles(work, readonly string, owners map[string]string) map[string]string {
	if readonly == "" || work == "" || len(owners) == 0 {
		return nil
	}
	var settings struct {
		ExtraKnownMarketplaces map[string]struct {
			Source struct{ Source, Repo string }
		}
	}
	data, err := readInside(work, filepath.Join(".claude", "settings.json"))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		return nil
	}
	files := map[string]string{}
	seen := map[string]bool{}
	for _, id := range owners {
		if seen[id] {
			continue
		}
		seen[id] = true
		name, market, ok := strings.Cut(id, "@")
		source := settings.ExtraKnownMarketplaces[market].Source
		if !ok || source.Source != "github" {
			continue
		}
		repo, err := wire.ParseRepository("https://github.com/" + source.Repo)
		if err != nil {
			continue
		}
		key := repo.Key()
		dirs, ok := skillDirectories(filepath.Join(readonly, key), market, name)
		if !ok {
			continue
		}
		for skill, owner := range owners {
			if owner != id {
				continue
			}
			dir := filepath.Join("skills", skill)
			if dirs != nil {
				dir = dirs[skill]
				if dir == "" {
					continue
				}
			}
			files[skill] = filepath.Join(key, dir, "SKILL.md")
		}
	}
	return files
}

// A missing skills field uses the default flat layout. Explicit directories
// must identify a single location for each name, including its category.
func skillDirectories(copyDir, market, name string) (map[string]string, bool) {
	var catalog struct {
		Name    string
		Plugins []struct {
			Name   string
			Source json.RawMessage
		}
	}
	data, err := readInside(copyDir, filepath.Join(".claude-plugin", "marketplace.json"))
	if err != nil || json.Unmarshal(data, &catalog) != nil || catalog.Name != market {
		return nil, false
	}
	found := false
	for _, entry := range catalog.Plugins {
		if entry.Name != name {
			continue
		}
		var source string
		if found || json.Unmarshal(entry.Source, &source) != nil || (source != "." && source != "./") {
			return nil, false
		}
		found = true
	}
	if !found {
		return nil, false
	}
	var manifest struct {
		Name   string
		Skills []string
	}
	data, err = readInside(copyDir, filepath.Join(".claude-plugin", "plugin.json"))
	if err != nil || json.Unmarshal(data, &manifest) != nil || manifest.Name != name {
		return nil, false
	}
	if manifest.Skills == nil {
		return nil, true
	}
	dirs := map[string]string{}
	for _, path := range manifest.Skills {
		dir := filepath.Clean(path)
		if !filepath.IsLocal(dir) {
			continue
		}
		skill := filepath.Base(dir)
		if _, ok := dirs[skill]; ok {
			dir = ""
		}
		dirs[skill] = dir
	}
	return dirs, true
}

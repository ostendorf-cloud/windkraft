// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
)

// A login sync has no form. Use the same installed programs as an update.
func (st *state) pluginPrograms(ctx context.Context) error {
	if !st.sync.gitOnly || st.body.Agents.Claude != nil {
		return nil
	}
	claude, err := st.hasClaude(ctx)
	if err != nil {
		return err
	}
	links, err := st.linksIntoOpt(ctx)
	if err != nil {
		return err
	}
	st.body.Agents.Claude = &claude
	st.body.Agents.Codex = new(slices.Contains(links, st.agent("codex").link()))
	st.body.Agents.Antigravity = new(slices.Contains(links, st.agent("antigravity").link()))
	return nil
}

func (st *state) wantedPlugins() []gen.HostSetupPlugin {
	if st.sync.on && st.sync.fromList {
		return st.sync.login.Login.Plugins
	}
	return st.plugins()
}

func (st *state) nativeList(ctx context.Context, a download) ([]plugins.Plugin, error) {
	cmd := a.Binary + " plugin list --json"
	if a.name == "codex" {
		cmd += " --disable remote_plugin"
	}
	res, err := st.h.user(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("%s cannot list plugins (exit %d)", a.name, res.ExitCode)
	}
	return plugins.ParseInstalled(a.name, res.Stdout)
}

func (st *state) pluginsCheck(ctx context.Context) (bool, string, error) {
	if err := st.pluginPrograms(ctx); err != nil {
		return false, "", err
	}
	wanted := st.wantedPlugins()
	if len(st.chosenAgents()) == 0 || len(wanted)+len(st.sync.installed) == 0 {
		return st.claudePluginsCheck(ctx)
	}
	if st.body.Agents.Antigravity != nil && *st.body.Agents.Antigravity {
		// Antigravity installs by name alone, regardless of marketplace.
		first := map[string]string{}
		for _, p := range wanted {
			name, _, _ := strings.Cut(p.Plugin, "@")
			if prev := first[name]; prev != "" && prev != p.Plugin {
				return false, "", fmt.Errorf("antigravity plugins %s and %s have the same name", prev, p.Plugin)
			}
			first[name] = p.Plugin
		}
	}
	var notes []string
	ready := true
	if claudeChosen(st.body.Agents) {
		ok, note, err := st.claudePluginsCheck(ctx)
		if err != nil {
			return false, "", err
		}
		ready = ok
		notes = append(notes, note)
	}
	for _, a := range st.chosenAgents() {
		if a.name == "codex" {
			first := map[string]gen.HostSetupPlugin{}
			for _, p := range wanted {
				name := marketplaceName(p.Plugin)
				if prev, ok := first[name]; ok && !sourceOf(prev).is(sourceOf(p)) {
					return false, "", fmt.Errorf("codex plugins %s and %s need different sources for marketplace %s (%s and %s)", prev.Plugin, p.Plugin, name, sourceOf(prev), sourceOf(p))
				}
				first[name] = p
			}
		}
		loaded, err := st.nativeList(ctx, a)
		if err != nil {
			return false, "", err
		}
		for _, p := range wanted {
			i := slices.IndexFunc(loaded, func(v plugins.Plugin) bool { return v.Matches(p.Plugin) })
			if i < 0 {
				ready = false
				notes = append(notes, a.name+" lacks "+p.Plugin)
				continue
			}
			if loaded[i].Disabled {
				return false, "", fmt.Errorf("%s plugin %s is disabled. Enable it as the runner user", a.name, p.Plugin)
			}
			notes = append(notes, a.name+" "+loaded[i].Label())
			if st.sync.fromList && !slices.Contains(st.sync.installed, p.Plugin) && !slices.Contains(st.sync.personal, p.Plugin) {
				st.sync.personal = append(st.sync.personal, p.Plugin)
			}
			if st.nativeApplied {
				continue
			}
			current, err := st.nativeCurrent(ctx, a, p, loaded[i])
			if err != nil {
				return false, "", fmt.Errorf("%s %s: %w", a.name, p.Plugin, err)
			}
			if !current {
				ready = false
				notes = append(notes, a.name+" needs the selected source for "+p.Plugin)
			}
		}
		for _, id := range st.nativeRemovals(loaded) {
			ready = false
			notes = append(notes, a.name+" still has "+id)
		}
	}
	return ready, strings.Join(notes, ". "), nil
}

func (st *state) nativeRemovals(loaded []plugins.Plugin) []string {
	if !st.sync.fromList {
		return nil
	}
	var out []string
	for _, id := range st.sync.installed {
		for _, v := range loaded {
			if v.Matches(id) && !slices.ContainsFunc(st.wantedPlugins(), func(p gen.HostSetupPlugin) bool { return v.Matches(p.Plugin) }) {
				out = append(out, v.ID)
			}
		}
	}
	return out
}

func (st *state) pluginsApply(ctx context.Context) error {
	if st.sync.fromList && claudeChosen(st.body.Agents) && len(st.chosenAgents()) > 0 && len(st.wantedPlugins()) > 0 {
		f, err := st.readInstalled(ctx)
		if err != nil {
			return err
		}
		for _, p := range st.wantedPlugins() {
			if userInstalled(f, p.Plugin) && !slices.Contains(st.sync.installed, p.Plugin) {
				st.sync.personal = append(st.sync.personal, p.Plugin)
			}
		}
	}
	for _, a := range st.chosenAgents() {
		if len(st.wantedPlugins())+len(st.sync.installed) == 0 {
			continue
		}
		if err := st.nativeApply(ctx, a); err != nil {
			return fmt.Errorf("%s plugins: %w", a.name, err)
		}
	}
	st.nativeApplied = true
	if claudeChosen(st.body.Agents) {
		if err := st.claudePluginsApply(ctx); err != nil {
			return fmt.Errorf("claude plugins: %w", err)
		}
	}
	return nil
}

func (st *state) nativeApply(ctx context.Context, a download) error {
	loaded, err := st.nativeList(ctx, a)
	if err != nil {
		return err
	}
	removed := st.nativeRemovals(loaded)
	for _, id := range removed {
		cmd := "agy plugin uninstall "
		if a.name == "codex" {
			cmd = "codex plugin remove "
		}
		if _, err := st.pluginCommand(ctx, cmd+ops.Quote(id)); err != nil {
			return fmt.Errorf("remove %s: %w", id, err)
		}
	}
	// Each Codex marketplace has one HEAD. Snapshot every replacement
	// before the first install advances it for the other cached plugins.
	var pending []gen.HostSetupPlugin
	for _, p := range st.wantedPlugins() {
		i := slices.IndexFunc(loaded, func(v plugins.Plugin) bool { return v.Matches(p.Plugin) })
		if i >= 0 {
			if loaded[i].Disabled {
				return fmt.Errorf("plugin %s is disabled", p.Plugin)
			}
			current, err := st.nativeCurrent(ctx, a, p, loaded[i])
			if err != nil {
				return err
			}
			if current {
				continue
			}
		}
		pending = append(pending, p)
	}
	for _, p := range pending {
		i := slices.IndexFunc(loaded, func(v plugins.Plugin) bool { return v.Matches(p.Plugin) })
		if st.sync.fromList && i < 0 && !slices.Contains(st.sync.personal, p.Plugin) && !slices.Contains(st.sync.installed, p.Plugin) {
			st.sync.installed = append(st.sync.installed, p.Plugin)
			if err := st.s.opt.Registrar.SetLoginPlugins(ctx, st.hostID, st.sync.installed); err != nil {
				return err
			}
		}
		if err := st.installNative(ctx, a, p, loaded, removed); err != nil {
			return fmt.Errorf("install %s: %w", p.Plugin, err)
		}
	}
	return nil
}

func (st *state) pluginCommand(ctx context.Context, cmd string) (string, error) {
	res, err := st.h.user(ctx, cmd)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		// Without a login snapshot we cannot redact stored values in tool output.
		if st.sync.pluginsOnly {
			return "", fmt.Errorf("plugin command failed (exit %d)", res.ExitCode)
		}
		return "", fmt.Errorf("plugin command failed (exit %d): %s", res.ExitCode, st.h.output(res))
	}
	return strings.TrimSpace(res.Stdout), nil
}

var checkoutPath = regexp.MustCompile(`^/tmp/windkraft-plugin\.[a-zA-Z0-9]+$`)

// Read the selected manifest from a temporary checkout. Both installers use
// that revision, even if a branch moves before the install.
func (st *state) withSource(ctx context.Context, p gen.HostSetupPlugin, use func(dir, revision, version string) error) error {
	tmp, err := st.pluginCommand(ctx, "mktemp -d /tmp/windkraft-plugin.XXXXXXXXXX")
	if err != nil {
		return err
	}
	if !checkoutPath.MatchString(tmp) {
		return errors.New("invalid temporary checkout path")
	}
	defer func() { _, _ = st.h.user(context.WithoutCancel(ctx), "rm -rf -- "+ops.Quote(tmp)) }()
	ref := str(p.Ref)
	if ref == "" {
		ref = "HEAD"
	}
	git := "git -C " + ops.Quote(tmp)
	revision, err := st.pluginCommand(ctx, git+" init -q && "+git+" fetch -q --depth=1 -- "+ops.Quote("https://github.com/"+p.Marketplace+".git")+" "+ops.Quote(ref)+" && "+git+" checkout -q --detach FETCH_HEAD && "+git+" rev-parse HEAD")
	if err != nil {
		return fmt.Errorf("cannot verify %s at %s: %w", p.Marketplace, ref, err)
	}
	if !fullCommit.MatchString(revision) || fullCommit.MatchString(ref) && revision != ref {
		return fmt.Errorf("cannot verify %s at %s", p.Marketplace, ref)
	}
	raw, err := st.pluginCommand(ctx, "cat "+ops.Quote(tmp+"/.claude-plugin/marketplace.json"))
	if err != nil {
		return err
	}
	var catalog struct {
		Name    string
		Plugins []struct {
			Name   string
			Source json.RawMessage
		}
	}
	if json.Unmarshal([]byte(raw), &catalog) != nil || catalog.Name != marketplaceName(p.Plugin) {
		return errors.New("marketplace name does not match")
	}
	for _, entry := range catalog.Plugins {
		if entry.Name+"@"+catalog.Name != p.Plugin {
			continue
		}
		var rel string
		if json.Unmarshal(entry.Source, &rel) != nil || !strings.HasPrefix(rel, "./") || strings.Contains(rel, "..") {
			return errors.New("cannot verify a plugin outside the pinned marketplace")
		}
		dir := path.Join(tmp, rel)
		raw, err = st.pluginCommand(ctx, "test \"$(realpath "+ops.Quote(dir)+")\" = "+ops.Quote(dir)+" && cat "+ops.Quote(dir+"/.claude-plugin/plugin.json"))
		if err != nil {
			return err
		}
		var manifest struct{ Name, Version string }
		if json.Unmarshal([]byte(raw), &manifest) != nil || manifest.Name != entry.Name {
			return errors.New("plugin name does not match")
		}
		return use(dir, revision, manifest.Version)
	}
	return errors.New("plugin absent from marketplace")
}

// codexDiff succeeds when the cache holds the files of the temporary checkout.
// Codex leaves links out of its cache, so they leave the checkout first.
func codexDiff(checkout, cache string) string {
	return "find " + ops.Quote(checkout) + " -type l -delete && diff -qr --no-dereference --exclude=.git " + ops.Quote(checkout) + " " + ops.Quote(cache)
}

func (st *state) nativeCurrent(ctx context.Context, a download, p gen.HostSetupPlugin, v plugins.Plugin) (bool, error) {
	current := false
	err := st.withSource(ctx, p, func(dir, revision, version string) error {
		if a.name == "codex" {
			if version == "" {
				version = "local"
			}
			if v.Version != version {
				return nil
			}
			_, matches, err := st.codexSource(ctx, p, revision)
			if err != nil || !matches {
				return err
			}
			name, market, _ := strings.Cut(p.Plugin, "@")
			cache := path.Join(homeDir, ".codex/plugins/cache", market, name, version)
			have, err := st.h.user(ctx, codexDiff(dir, cache))
			current = have.ExitCode == 0
			return err
		}
		if v.Version != version {
			return nil
		}
		// Converted plugins retain the source files, even for an unversioned manifest.
		have, err := st.h.user(ctx, "diff -qr --exclude=.git --exclude=plugin.json "+ops.Quote(dir)+" "+ops.Quote(homeDir+"/.gemini/config/plugins/"+v.ID))
		current = have.ExitCode == 0
		return err
	})
	return current, err
}

// A marketplace remains registered after its last plugin is removed.
func (st *state) codexSource(ctx context.Context, p gen.HostSetupPlugin, revision string) (registered, current bool, err error) {
	raw, err := st.pluginCommand(ctx, "codex plugin marketplace list --json")
	if err != nil {
		return false, false, err
	}
	var list struct {
		Marketplaces []struct {
			Name, Root        string
			MarketplaceSource struct{ SourceType, Source string }
		}
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return false, false, fmt.Errorf("read codex marketplaces: %w", err)
	}
	for _, m := range list.Marketplaces {
		if m.Name != marketplaceName(p.Plugin) {
			continue
		}
		if m.MarketplaceSource.SourceType != "git" || !strings.EqualFold(m.MarketplaceSource.Source, "https://github.com/"+p.Marketplace+".git") || m.Root != homeDir+"/.codex/.tmp/marketplaces/"+m.Name {
			return true, false, nil
		}
		head, err := st.pluginCommand(ctx, "git -C "+ops.Quote(m.Root)+" rev-parse HEAD")
		return true, head == revision, err
	}
	return false, false, nil
}

func (st *state) codexMarketplace(ctx context.Context, p gen.HostSetupPlugin, revision string, loaded []plugins.Plugin, removed []string) error {
	registered, current, err := st.codexSource(ctx, p, revision)
	if err != nil || current {
		return err
	}
	if registered {
		market := marketplaceName(p.Plugin)
		for _, other := range loaded {
			if strings.HasSuffix(other.ID, "@"+market) && !slices.Contains(removed, other.ID) && !slices.ContainsFunc(st.wantedPlugins(), func(w gen.HostSetupPlugin) bool { return w.Plugin == other.ID }) {
				return fmt.Errorf("cannot change the marketplace of %s because %s uses it", p.Plugin, other.ID)
			}
		}
		if _, err := st.pluginCommand(ctx, "codex plugin marketplace remove "+ops.Quote(market)); err != nil {
			return err
		}
	}
	_, err = st.pluginCommand(ctx, "codex plugin marketplace add "+ops.Quote("https://github.com/"+p.Marketplace+".git")+" --ref "+ops.Quote(revision))
	return err
}

func (st *state) installNative(ctx context.Context, a download, p gen.HostSetupPlugin, loaded []plugins.Plugin, removed []string) error {
	return st.withSource(ctx, p, func(dir, revision, version string) error {
		cmd := "agy plugin install " + ops.Quote(dir)
		if a.name == "codex" {
			if version == "" {
				version = "local"
			}
			if err := st.codexMarketplace(ctx, p, revision, loaded, removed); err != nil {
				return err
			}
			cmd = "codex plugin add " + ops.Quote(p.Plugin)
		}
		if _, err := st.pluginCommand(ctx, cmd); err != nil {
			return err
		}
		loaded, err := st.nativeList(ctx, a)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(loaded, func(v plugins.Plugin) bool { return !v.Disabled && v.Matches(p.Plugin) && v.Version == version }) {
			return fmt.Errorf("installed name or version differs from the manifest (expected %q)", version)
		}
		return nil
	})
}

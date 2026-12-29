// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

const (
	installedPlugins  = claudeDir + "/plugins/installed_plugins.json"
	knownMarketplaces = claudeDir + "/plugins/known_marketplaces.json"
)

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

type installedFile struct {
	Version int                          `json:"version"`
	Plugins map[string][]json.RawMessage `json:"plugins"`
}

type install struct {
	Scope string `json:"scope"`
	Sha   string `json:"gitCommitSha"`
	// Version and Updated are what Claude Code notes at each install and update.
	Version string `json:"version"`
	Updated string `json:"lastUpdated"`
}

// versions says for a message which version of the plugins the runner user has, and since when.
func (f installedFile) versions(plugins []gen.HostSetupPlugin) string {
	var out []string
	for _, p := range plugins {
		for _, raw := range f.Plugins[p.Plugin] {
			var in install
			if json.Unmarshal(raw, &in) != nil || in.Scope != "user" || in.Version == "" {
				continue
			}
			s := p.Plugin + " " + in.Version
			if at, err := time.Parse(time.RFC3339, in.Updated); err == nil {
				s += " (installed or updated on " + at.UTC().Format(time.DateOnly) + ")"
			}
			out = append(out, s)
			break
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " Versions: " + strings.Join(out, ", ") + "."
}

// readInstalled reads which plugins the runner user has installed. A missing file is an empty list.
func (st *state) readInstalled(ctx context.Context) (installedFile, error) {
	res, err := st.h.user(ctx, "cat "+installedPlugins+" 2>/dev/null; true")
	if err != nil {
		return installedFile{}, err
	}
	f := installedFile{Version: 2, Plugins: map[string][]json.RawMessage{}}
	if strings.TrimSpace(res.Stdout) == "" {
		return f, nil
	}
	if err := json.Unmarshal([]byte(res.Stdout), &f); err != nil {
		return installedFile{}, fmt.Errorf("read installed_plugins.json: %w", err)
	}
	return f, nil
}

// marketSource is where a marketplace of the user comes from. A source that is no repository of
// GitHub has no repo, so it differs from every one that a list or a form names.
type marketSource struct {
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
}

func sourceOf(p gen.HostSetupPlugin) marketSource {
	return marketSource{Repo: p.Marketplace, Ref: str(p.Ref)}
}

// is reports whether both name one source. GitHub ignores the case of a repository.
func (m marketSource) is(o marketSource) bool {
	return strings.EqualFold(m.Repo, o.Repo) && m.Ref == o.Ref
}

// String names the source for a message.
func (m marketSource) String() string {
	if m.Repo == "" {
		return "another source"
	}
	return m.Repo + " at " + refName(m.Ref)
}

// where says for a message how m differs from other: by the ref, or by the repository too.
func (m marketSource) where(other marketSource) string {
	switch {
	case strings.EqualFold(m.Repo, other.Repo):
		return "at " + refName(m.Ref)
	case m.Repo == "":
		return "from another source"
	}
	return "from " + m.Repo + " at " + refName(m.Ref)
}

// marketplace is what known_marketplaces.json says about one marketplace.
type marketplace struct {
	Source          marketSource `json:"source"`
	InstallLocation string       `json:"installLocation"`
}

// readMarketplaces reads the marketplaces of the user by name. A missing file is an empty map.
func (st *state) readMarketplaces(ctx context.Context) (map[string]marketplace, error) {
	res, err := st.h.user(ctx, "cat "+knownMarketplaces+" 2>/dev/null; true")
	if err != nil {
		return nil, err
	}
	out := map[string]marketplace{}
	if strings.TrimSpace(res.Stdout) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		return nil, fmt.Errorf("read known_marketplaces.json: %w", err)
	}
	return out, nil
}

// pinnedCommit is the commit an install of the plugin records when its marketplace is
// at the full commit ref. A plugin from the repository of the marketplace records ref.
// A plugin from another repository records the sha of its marketplace entry, and without
// one nothing pins it. A problem says why no commit can be expected.
func (st *state) pinnedCommit(ctx context.Context, plugin, ref string, markets map[string]marketplace) (commit, problem string, err error) {
	name := marketplaceName(plugin)
	m, ok := markets[name]
	if !ok {
		return "", "the marketplace " + name + " is not in known_marketplaces.json", nil
	}
	if m.InstallLocation == "" {
		return "", "known_marketplaces.json names no install location for the marketplace " + name, nil
	}
	res, err := st.h.user(ctx, "cat "+ops.Quote(m.InstallLocation+"/.claude-plugin/marketplace.json")+" 2>/dev/null")
	if err != nil {
		return "", "", err
	}
	if res.ExitCode != 0 {
		return "", "marketplace.json of the marketplace " + name + " is missing or cannot be read", nil
	}
	var catalog struct {
		Plugins []struct {
			Name   string          `json:"name"`
			Source json.RawMessage `json:"source"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &catalog); err != nil {
		return "", "marketplace.json of the marketplace " + name + " is not valid: " + err.Error(), nil
	}
	for _, entry := range catalog.Plugins {
		if entry.Name+"@"+name != plugin {
			continue
		}
		// A string is a path in the marketplace.
		var path string
		if json.Unmarshal(entry.Source, &path) == nil && path != "" {
			return ref, "", nil
		}
		var source struct {
			Sha string `json:"sha"`
		}
		if json.Unmarshal(entry.Source, &source) == nil && fullCommit.MatchString(source.Sha) {
			return source.Sha, "", nil
		}
		return "", plugin + ` comes from another repository and its marketplace pins no commit for it, so "ref" cannot be a commit. ` +
			`Use a marketplace that sets "sha" for the plugin, or remove "ref"`, nil
	}
	return "", "the marketplace " + name + " has no entry for " + plugin, nil
}

// refuseUnpinnable fails for a commit that cannot pin the plugin, before its install. The
// marketplace must be added.
func (st *state) refuseUnpinnable(ctx context.Context, p gen.HostSetupPlugin) error {
	if !fullCommit.MatchString(str(p.Ref)) {
		return nil
	}
	known, err := st.readMarketplaces(ctx)
	if err != nil {
		return err
	}
	_, problem, err := st.pinnedCommit(ctx, p.Plugin, str(p.Ref), known)
	if err != nil {
		return err
	}
	if problem != "" {
		return errors.New(problem)
	}
	return nil
}

// marketplaceName is the part of a plugin id after the @.
func marketplaceName(plugin string) string { return plugin[strings.IndexByte(plugin, '@')+1:] }

// refName names the ref of a marketplace for a message.
func refName(ref string) string {
	if ref == "" {
		return "the default branch"
	}
	return `"` + ref + `"`
}

// problems lists what is wrong with the installs of the wanted plugins.
func (st *state) pluginProblems(ctx context.Context, f installedFile, markets map[string]marketplace) ([]string, error) {
	var out []string
	for _, p := range st.plugins() {
		list := f.Plugins[p.Plugin]
		want := sourceOf(p)
		if m, ok := markets[marketplaceName(p.Plugin)]; ok && !m.Source.is(want) {
			out = append(out, fmt.Sprintf("the marketplace %s is %s, not %s", marketplaceName(p.Plugin), m.Source.where(want), want.where(m.Source)))
			continue
		}
		if len(list) == 0 {
			out = append(out, p.Plugin+" is not installed")
			continue
		}
		var user []install
		for _, raw := range list {
			var in install
			_ = json.Unmarshal(raw, &in)
			if in.Scope == "user" {
				user = append(user, in)
			}
		}
		switch {
		case len(list) > 1:
			out = append(out, fmt.Sprintf("%s is installed %d times", p.Plugin, len(list)))
		case len(user) != 1:
			out = append(out, p.Plugin+" is not installed for the user")
		case fullCommit.MatchString(str(p.Ref)):
			commit, problem, err := st.pinnedCommit(ctx, p.Plugin, str(p.Ref), markets)
			if err != nil {
				return nil, err
			}
			if problem != "" {
				out = append(out, problem)
			} else if user[0].Sha != commit {
				out = append(out, p.Plugin+" is not at the pinned commit")
			}
		}
	}
	return out, nil
}

func (st *state) claudePluginsCheck(ctx context.Context) (bool, string, error) {
	if st.sync.on && st.sync.fromList {
		return st.listCheck(ctx)
	}
	if len(st.plugins()) == 0 {
		if st.body.Plugins != nil && len(*st.body.Plugins) > 0 {
			return true, "Claude Code was not chosen, so no plugins are installed.", nil
		}
		return true, "No plugins were named, so none are installed.", nil
	}
	f, err := st.readInstalled(ctx)
	if err != nil {
		return false, "", err
	}
	markets, err := st.readMarketplaces(ctx)
	if err != nil {
		return false, "", err
	}
	problems, err := st.pluginProblems(ctx, f, markets)
	if err != nil {
		return false, "", err
	}
	if len(problems) > 0 {
		return false, strings.Join(problems, "; ") + ".", nil
	}
	return true, "Each plugin is installed once for the user windkraft, at its ref or on the default branch (already done)." + f.versions(st.plugins()), nil
}

func (st *state) claudePluginsApply(ctx context.Context) error {
	if st.sync.on && st.sync.fromList {
		return st.listApply(ctx)
	}
	markets, err := st.readMarketplaces(ctx)
	if err != nil {
		return err
	}
	for _, p := range st.plugins() {
		if m, ok := markets[marketplaceName(p.Plugin)]; ok && !m.Source.is(sourceOf(p)) {
			// A new pin or repository: take the marketplace and the plugin away, then add them again.
			// A failure here is not final: the add and the install below say what is wrong.
			_, _ = st.h.user(ctx, "claude plugin uninstall "+ops.Quote(p.Plugin)+" --scope user")
			_, _ = st.h.user(ctx, "claude plugin marketplace remove "+ops.Quote(marketplaceName(p.Plugin)))
		}
		// The next plugin of the same marketplace must not remove it again.
		added := markets[marketplaceName(p.Plugin)]
		added.Source = sourceOf(p)
		markets[marketplaceName(p.Plugin)] = added
		source := p.Marketplace
		if ref := str(p.Ref); ref != "" {
			source += "#" + ref
		}
		res, err := st.h.user(ctx, "claude plugin marketplace add "+ops.Quote(source)+" --scope user")
		if err != nil {
			return err
		}
		if res.ExitCode != 0 && !strings.Contains(strings.ToLower(st.h.output(res)), "already") {
			return fmt.Errorf("add the marketplace %s failed (exit %d): %s", p.Marketplace, res.ExitCode, st.h.output(res))
		}
		if err := st.refuseUnpinnable(ctx, p); err != nil {
			return err
		}
		res, err = st.h.user(ctx, "claude plugin install "+ops.Quote(p.Plugin)+" --scope user")
		if err != nil {
			return err
		}
		if res.ExitCode != 0 && !strings.Contains(strings.ToLower(st.h.output(res)), "already") {
			return fmt.Errorf("install %s failed (exit %d): %s", p.Plugin, res.ExitCode, st.h.output(res))
		}
	}
	// A plugin that is installed more than once, or for a project, is reduced to the install of the user.
	f, err := st.readInstalled(ctx)
	if err != nil {
		return err
	}
	changed := false
	for _, p := range st.plugins() {
		var keep []json.RawMessage
		for _, raw := range f.Plugins[p.Plugin] {
			var in install
			_ = json.Unmarshal(raw, &in)
			if in.Scope == "user" && len(keep) == 0 {
				keep = append(keep, raw)
			}
		}
		if len(keep) != len(f.Plugins[p.Plugin]) {
			f.Plugins[p.Plugin], changed = keep, true
		}
	}
	if !changed {
		return nil
	}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return st.h.writeFile(ctx, installedPlugins, "0644", runnerUser, runnerUser, append(out, '\n'))
}

// --- service ---

type unitFile struct {
	path    string
	content []byte
}

const pluginsUpdatePath = optDir + "/plugins-update"

// pluginsUpdateScript updates the marketplaces, then each installed plugin by its name, which
// `claude plugin update` requires. The built in plugins of Claude Code have no update. One plugin
// that fails does not stop the others, and the unit fails. It is a file, not a line of the unit:
// systemd would expand the variables of the line.
const pluginsUpdateScript = `#!/bin/sh
# Written by the setup of windkraft.
rc=0
claude plugin marketplace update || rc=1
for plugin in $(claude plugin list --json | sed -n 's/^ *"id": *"\([A-Za-z0-9_.@-]*\)",\{0,1\}$/\1/p' | grep -v '@builtin$' | sort -u); do
	claude plugin update "$plugin" --scope user </dev/null || rc=1
done
exit $rc
`

// serviceEnvironment are the lines of the unit of the runner that say as whom it runs and with
// which variables. The smoke run takes them too, so that it sees what a run sees.
func serviceEnvironment() []string {
	return []string{
		"User=" + runnerUser,
		"EnvironmentFile=" + claudeEnvPath,
		"EnvironmentFile=" + miseEnvPath,
		"Environment=PATH=" + runnerPath,
		"Environment=MISE_TRUSTED_CONFIG_PATHS=" + miseTrusted,
	}
}

// serviceRestrictions are the lines of the unit of the runner that say what it may not do. The
// smoke run and the test box of an agent take them too. RestrictSUIDSGID and ProtectKernelTunables
// are not among them: bwrap cannot build a box under either.
func serviceRestrictions() []string {
	return []string{
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"ProtectSystem=strict",
		"ReadWritePaths=" + homeDir,
		"ProtectControlGroups=true",
	}
}

func (st *state) units() []unitFile {
	service := fmt.Sprintf(`[Unit]
Description=windkraft runner
After=network-online.target
Wants=network-online.target

[Service]
%[1]s
ExecStart=%[2]s/current/windkraft-runner run --config %[3]s
Restart=on-failure
RestartSec=5
OOMPolicy=continue
TimeoutStopSec=60
%[4]s

[Install]
WantedBy=multi-user.target
`, strings.Join(serviceEnvironment(), "\n"), optDir, configPath, strings.Join(serviceRestrictions(), "\n"))
	userService := func(description, command string) string {
		return fmt.Sprintf("[Unit]\nDescription=%s\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\nUser=%s\nEnvironment=HOME=%s\nEnvironment=PATH=%s\nExecStart=%s\n", description, runnerUser, homeDir, runnerPath, command)
	}
	timer := func(description, calendar, delay string) string {
		return fmt.Sprintf("[Unit]\nDescription=%s\n\n[Timer]\nOnCalendar=%s\nPersistent=true\nRandomizedDelaySec=%s\n\n[Install]\nWantedBy=timers.target\n", description, calendar, delay)
	}
	out := []unitFile{{"/etc/systemd/system/windkraft-runner.service", []byte(service)}}
	if claudeChosen(st.body.Agents) {
		out = append(out,
			unitFile{pluginsUpdatePath, []byte(pluginsUpdateScript)},
			unitFile{"/etc/systemd/system/windkraft-plugins-update.service", []byte(userService("Update the plugins of the runner user", "/bin/sh "+pluginsUpdatePath))},
			unitFile{"/etc/systemd/system/windkraft-plugins-update.timer", []byte(timer("Update the plugins of the runner user hourly", "hourly", "5m"))})
	}
	return append(out,
		unitFile{"/etc/systemd/system/windkraft-mise-prune.service", []byte(userService("Remove the unused tools of mise", "/bin/sh -c "+ops.Quote("mise prune --yes")))},
		unitFile{"/etc/systemd/system/windkraft-mise-prune.timer", []byte(timer("Remove the unused tools of mise daily", "daily", "1h"))})
}

const pluginsTimer = "windkraft-plugins-update.timer"

// timers are the timers of the runner user.
func (st *state) timers() []string {
	if claudeChosen(st.body.Agents) {
		return []string{pluginsTimer, "windkraft-mise-prune.timer"}
	}
	return []string{"windkraft-mise-prune.timer"}
}

func (st *state) serviceCheck(ctx context.Context) (bool, string, error) {
	units := st.units()
	paths := make([]string, len(units))
	for i, u := range units {
		paths[i] = u.path
	}
	sums, err := st.h.fileSums(ctx, paths...)
	if err != nil {
		return false, "", err
	}
	for _, u := range units {
		if sums[u.path] != sum(u.content) {
			return false, u.path + " is missing or differs.", nil
		}
	}
	enabled := append([]string{"windkraft-runner.service"}, st.timers()...)
	res, err := st.h.sudo(ctx, "systemctl is-enabled "+strings.Join(enabled, " ")+" 2>&1; true", nil)
	if err != nil {
		return false, "", err
	}
	if got := strings.Fields(res.Stdout); len(got) != len(enabled) || strings.Count(res.Stdout, "enabled") != len(enabled) {
		return false, "The units are not enabled.", nil
	}
	if !claudeChosen(st.body.Agents) {
		res, err := st.h.sudo(ctx, "systemctl is-enabled "+pluginsTimer+" 2>&1; true", nil)
		if err != nil {
			return false, "", err
		}
		if strings.TrimSpace(res.Stdout) == "enabled" {
			return false, "The update of the plugins is still enabled.", nil
		}
	}
	return true, "The service and its timers are installed and enabled (already done). The service is started after the check of the runner.", nil
}

func (st *state) serviceApply(ctx context.Context) error {
	for _, u := range st.units() {
		if err := st.h.writeFile(ctx, u.path, "0644", "root", "root", u.content); err != nil {
			return err
		}
	}
	if _, err := st.h.run(ctx, "reload systemd", "systemctl daemon-reload"); err != nil {
		return err
	}
	if !claudeChosen(st.body.Agents) {
		if _, err := st.h.run(ctx, "disable the update of the plugins", "if systemctl is-enabled --quiet "+pluginsTimer+"; then systemctl disable --now "+pluginsTimer+"; fi"); err != nil {
			return err
		}
	}
	_, err := st.h.run(ctx, "enable the units", "systemctl enable windkraft-runner.service && systemctl enable --now "+strings.Join(st.timers(), " "))
	return err
}

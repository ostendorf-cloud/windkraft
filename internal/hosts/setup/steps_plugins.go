// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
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

// readMarketplaceRefs reads the ref each marketplace of the user is at. A missing file is an empty map.
func (st *state) readMarketplaceRefs(ctx context.Context) (map[string]string, error) {
	res, err := st.h.user(ctx, "cat "+knownMarketplaces+" 2>/dev/null; true")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if strings.TrimSpace(res.Stdout) == "" {
		return out, nil
	}
	var known map[string]struct {
		Source struct {
			Ref string `json:"ref"`
		} `json:"source"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &known); err != nil {
		return nil, fmt.Errorf("read known_marketplaces.json: %w", err)
	}
	for name, m := range known {
		out[name] = m.Source.Ref
	}
	return out, nil
}

// marketplaceName is the part of a plugin id after the @.
func marketplaceName(plugin string) string { return plugin[strings.IndexByte(plugin, '@')+1:] }

// problems lists what is wrong with the installs of the wanted plugins.
func (st *state) pluginProblems(f installedFile, refs map[string]string) []string {
	var out []string
	if st.body.Plugins == nil {
		return nil
	}
	for _, p := range *st.body.Plugins {
		list := f.Plugins[p.Plugin]
		if ref, ok := refs[marketplaceName(p.Plugin)]; ok && ref != p.Ref {
			out = append(out, fmt.Sprintf("the marketplace %s is at %q, not at the pinned %q", marketplaceName(p.Plugin), ref, p.Ref))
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
		case fullCommit.MatchString(p.Ref) && user[0].Sha != p.Ref:
			out = append(out, p.Plugin+" is not at the pinned commit")
		}
	}
	return out
}

func (st *state) pluginsCheck(ctx context.Context) (bool, string, error) {
	if st.body.Plugins == nil || len(*st.body.Plugins) == 0 {
		return true, "No plugins were chosen.", nil
	}
	f, err := st.readInstalled(ctx)
	if err != nil {
		return false, "", err
	}
	refs, err := st.readMarketplaceRefs(ctx)
	if err != nil {
		return false, "", err
	}
	if problems := st.pluginProblems(f, refs); len(problems) > 0 {
		return false, strings.Join(problems, "; ") + ".", nil
	}
	return true, "Each plugin is installed once for the user windkraft, at its pinned ref (already done).", nil
}

func (st *state) pluginsApply(ctx context.Context) error {
	refs, err := st.readMarketplaceRefs(ctx)
	if err != nil {
		return err
	}
	for _, p := range *st.body.Plugins {
		if ref, ok := refs[marketplaceName(p.Plugin)]; ok && ref != p.Ref {
			// A new pin: take the marketplace and the plugin away, then add them at the new ref.
			// A failure here is not final: the add and the install below say what is wrong.
			_, _ = st.h.user(ctx, "claude plugin uninstall "+hosts.Quote(p.Plugin)+" --scope user")
			_, _ = st.h.user(ctx, "claude plugin marketplace remove "+hosts.Quote(marketplaceName(p.Plugin)))
		}
		res, err := st.h.user(ctx, "claude plugin marketplace add "+hosts.Quote(p.Marketplace+"#"+p.Ref)+" --scope user")
		if err != nil {
			return err
		}
		if res.ExitCode != 0 && !strings.Contains(strings.ToLower(st.h.output(res)), "already") {
			return fmt.Errorf("add the marketplace %s failed (exit %d): %s", p.Marketplace, res.ExitCode, st.h.output(res))
		}
		res, err = st.h.user(ctx, "claude plugin install "+hosts.Quote(p.Plugin)+" --scope user")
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
	for _, p := range *st.body.Plugins {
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

const pluginsUpdateScript = `claude plugin marketplace update && claude plugin update --scope user`

func (st *state) units() []unitFile {
	service := fmt.Sprintf(`[Unit]
Description=windkraft runner
After=network-online.target
Wants=network-online.target

[Service]
User=%[1]s
EnvironmentFile=%[2]s
EnvironmentFile=%[3]s
Environment=PATH=%[4]s
Environment=MISE_TRUSTED_CONFIG_PATHS=%[5]s
ExecStart=%[6]s/current/windkraft-runner run --config %[7]s
Restart=on-failure
RestartSec=5
OOMPolicy=continue
TimeoutStopSec=60
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=%[8]s
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true

[Install]
WantedBy=multi-user.target
`, runnerUser, claudeEnvPath, miseEnvPath, runnerPath, miseTrusted, optDir, configPath, homeDir)
	userService := func(description, command string) string {
		return fmt.Sprintf("[Unit]\nDescription=%s\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\nUser=%s\nEnvironment=HOME=%s\nEnvironment=PATH=%s\nExecStart=/bin/sh -c %s\n", description, runnerUser, homeDir, runnerPath, hosts.Quote(command))
	}
	timer := func(description string) string {
		return fmt.Sprintf("[Unit]\nDescription=%s\n\n[Timer]\nOnCalendar=daily\nPersistent=true\nRandomizedDelaySec=1h\n\n[Install]\nWantedBy=timers.target\n", description)
	}
	return []unitFile{
		{"/etc/systemd/system/windkraft-runner.service", []byte(service)},
		{"/etc/systemd/system/windkraft-plugins-update.service", []byte(userService("Update the plugins of the runner user", pluginsUpdateScript))},
		{"/etc/systemd/system/windkraft-plugins-update.timer", []byte(timer("Update the plugins of the runner user daily"))},
		{"/etc/systemd/system/windkraft-mise-prune.service", []byte(userService("Remove the unused tools of mise", "mise prune --yes"))},
		{"/etc/systemd/system/windkraft-mise-prune.timer", []byte(timer("Remove the unused tools of mise daily"))},
	}
}

var enabledUnits = []string{"windkraft-runner.service", "windkraft-plugins-update.timer", "windkraft-mise-prune.timer"}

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
	res, err := st.h.sudo(ctx, "systemctl is-enabled "+strings.Join(enabledUnits, " ")+" 2>&1; true", nil)
	if err != nil {
		return false, "", err
	}
	if got := strings.Fields(res.Stdout); len(got) != len(enabledUnits) || strings.Count(res.Stdout, "enabled") != len(enabledUnits) {
		return false, "The units are not enabled.", nil
	}
	return true, "The service and the two timers are installed and enabled (already done). The service is started after the check of the runner.", nil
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
	_, err := st.h.run(ctx, "enable the units", "systemctl enable windkraft-runner.service && systemctl enable --now windkraft-plugins-update.timer windkraft-mise-prune.timer")
	return err
}

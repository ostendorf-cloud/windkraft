// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

const (
	tokenPath  = configDir + "/token"
	configPath = configDir + "/config.yaml"
)

// slotsOf are the slots of a chosen program: 1 when the form gives none.
func (st *state) slotsOf(agent gen.AgentType) int {
	p := st.body.ClaudeSlots
	switch agent {
	case gen.Codex:
		p = st.body.CodexSlots
	case gen.Antigravity:
		p = st.body.AntigravitySlots
	case gen.Claude, gen.Opencode:
		// The form has no OpenCode, so what is left are the slots of Claude Code.
	}
	if p != nil {
		return *p
	}
	return 1
}

// runnerName is the name of the runner. The handler sets it to the name of the host when the form gives none.
func (st *state) runnerName() string { return str(st.body.RunnerName) }

// repositoryList is the list config.yaml gets. An empty one means every repository. A request
// without the field keeps the list of the host: the list limits what can run there, so only an
// explicit empty one removes it.
func (st *state) repositoryList(ctx context.Context) ([]string, error) {
	if st.body.AllowedRepositories != nil {
		return *st.body.AllowedRepositories, nil
	}
	states, err := st.h.fileStates(ctx, configPath)
	if err != nil {
		return nil, err
	}
	if _, in := states[configPath]; !in {
		return nil, nil
	}
	res, err := st.h.run(ctx, "read the configuration of the runner", "cat "+hosts.Quote(configPath))
	if err != nil {
		return nil, err
	}
	var file config.File
	if err := yaml.Unmarshal([]byte(res.Stdout), &file); err != nil {
		return nil, fmt.Errorf("%s cannot be read, so its list of allowed repositories would be lost. Repair the file, or set the host up with allowed_repositories: %w", configPath, err)
	}
	for _, r := range file.AllowedRepositories {
		if !hosts.ValidRepository(r) {
			return nil, fmt.Errorf("%s allows %q, which is not \"owner\" or \"owner/repository\". Repair the file, or set the host up with allowed_repositories", configPath, r)
		}
	}
	return file.AllowedRepositories, nil
}

// maxNamed is how many repositories a message names.
const maxNamed = 20

// repositoryNote says which repositories the runner takes work for.
func repositoryNote(list []string) string {
	switch {
	case len(list) == 0:
		return "It has no list of allowed repositories: it takes work for every repository its GitHub token reaches."
	case len(list) > maxNamed:
		return fmt.Sprintf("It takes work for these repositories only: %s and %d more.", strings.Join(list[:maxNamed], ", "), len(list)-maxNamed)
	}
	return "It takes work for these repositories only: " + strings.Join(list, ", ") + "."
}

// plugins are the plugins the setup installs. They are plugins of Claude Code.
func (st *state) plugins() []gen.HostSetupPlugin {
	if st.body.Plugins == nil || !claudeChosen(st.body.Agents) {
		return nil
	}
	return *st.body.Plugins
}

// pluginIDs are the plugin ids the runner requires.
func (st *state) pluginIDs() []string {
	var out []string
	for _, p := range st.plugins() {
		out = append(out, p.Plugin)
	}
	return out
}

// config is config.yaml of the runner. It holds no secret.
func (st *state) config(repositories []string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "server: %s\ntoken_file: %s\nwork_dir: %s\n", st.s.opt.ServerURL, tokenPath, workDir)
	if len(repositories) > 0 {
		b.WriteString("allowed_repositories:\n")
		for _, r := range repositories {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	// An empty value turns Claude Code off: without the key the runner looks for claude.
	if claudeChosen(st.body.Agents) {
		b.WriteString("claude_binary: claude\n")
	} else {
		b.WriteString("claude_binary: \"\"\n")
	}
	for _, a := range st.chosenAgents() {
		fmt.Fprintf(&b, "%s_binary: %s\n", a.name, a.Binary)
	}
	if ids := st.pluginIDs(); len(ids) > 0 {
		b.WriteString("required_plugins:\n")
		for _, id := range ids {
			fmt.Fprintf(&b, "  - %s\n", id)
		}
	}
	return []byte(b.String())
}

func (st *state) registerCheck(ctx context.Context) (bool, string, error) {
	// A runner deleted in the app leaves its token on the host: the service could not sign in.
	has, err := st.s.opt.Registrar.HasRunner(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if !has {
		return false, "This host has no runner in windkraft (yet, or it was deleted). The setup registers one.", nil
	}
	states, err := st.h.fileStates(ctx, tokenPath, configPath)
	if err != nil {
		return false, "", err
	}
	if states[tokenPath] != "600 "+runnerUser+":"+runnerUser {
		return false, "The token file of the runner is missing.", nil
	}
	sums, err := st.h.fileSums(ctx, configPath)
	if err != nil {
		return false, "", err
	}
	repositories, err := st.repositoryList(ctx)
	if err != nil {
		return false, "", err
	}
	if sums[configPath] != sum(st.config(repositories)) || states[configPath] != "640 root:"+runnerUser {
		return false, "The configuration of the runner is missing or differs.", nil
	}
	return true, "The runner is registered and configured (already done). " + repositoryNote(repositories), nil
}

func (st *state) registerApply(ctx context.Context) error {
	// Read before anything changes: a list that cannot be kept stops the step here.
	repositories, err := st.repositoryList(ctx)
	if err != nil {
		return err
	}
	var capacity []hosts.Capacity
	if claudeChosen(st.body.Agents) {
		capacity = append(capacity, hosts.Capacity{AgentType: gen.Claude, Slots: st.slotsOf(gen.Claude)})
	}
	// The scheduler starts nothing on a program that is signed out.
	for _, a := range st.chosenAgents() {
		capacity = append(capacity, hosts.Capacity{AgentType: gen.AgentType(a.name), Slots: st.slotsOf(gen.AgentType(a.name))})
	}
	res, err := st.s.opt.Registrar.Register(ctx, st.hostID, hosts.RegisterParams{
		Name: st.runnerName(), Capacity: capacity,
	})
	if err != nil {
		return fmt.Errorf("register the runner: %w", err)
	}
	st.token = res.Token
	// The runner stays registered when a later step fails, and a repeat reuses it.
	if err := st.h.writeFile(ctx, tokenPath, "0600", runnerUser, runnerUser, []byte(st.token+"\n")); err != nil {
		return fmt.Errorf("the runner %s is registered, but its token could not be written: %w", st.runnerName(), err)
	}
	st.h.secrets = append(st.h.secrets, st.token)
	if err := st.h.writeFile(ctx, configPath, "0640", "root", runnerUser, st.config(repositories)); err != nil {
		return fmt.Errorf("the runner %s is registered, but its configuration could not be written: %w", st.runnerName(), err)
	}
	// A running service holds the old token after a rotation. A unit that does not exist yet needs no restart.
	_, err = st.h.sudo(ctx, "systemctl try-restart windkraft-runner; true", nil)
	return err
}

// --- runner check ---

const runnerPath = homeDir + "/.local/share/mise/shims:/usr/local/bin:/usr/bin:/bin"

func (st *state) runnerActive(ctx context.Context) (bool, error) {
	res, err := st.h.sudo(ctx, "systemctl is-active windkraft-runner", nil)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(res.Stdout) == "active", nil
}

// runnerCheckStep keeps the message of its check: the apply runs every time and notes itself
// whether the service was already running.
func (st *state) runnerCheckStep() hosts.Step {
	s := st.step("runner-check", st.runnerCheckCheck, st.runnerCheckApply)
	s.KeepMessage = true
	return s
}

// runnerCheckCheck never counts a running service as a passed check: every setup and every
// update runs the check once, so a login or a version that broke shows here and not in a task.
func (st *state) runnerCheckCheck(context.Context) (bool, string, error) {
	if st.checked {
		return true, st.checkNote, nil
	}
	return false, "The check of the runner did not run yet.", nil
}

// runnerCheckApply runs the check and starts the service when it is not running. It never stops
// a service, so a failed check ends no live run.
func (st *state) runnerCheckApply(ctx context.Context) error {
	active, err := st.runnerActive(ctx)
	if err != nil {
		return err
	}
	cmd := fmt.Sprintf("env PATH=%s MISE_TRUSTED_CONFIG_PATHS=%s %s/current/windkraft-runner check --config %s", runnerPath, miseTrusted, optDir, configPath)
	res, err := st.h.sudo(ctx, asUser(cmd), nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		state := "the service stays stopped"
		if active {
			state = "the service keeps running"
		}
		return fmt.Errorf("the check of the runner failed, %s: %s", state, st.h.output(res))
	}
	note := "The check of the runner passed and the service is running (already done)."
	if !active {
		if _, err := st.h.run(ctx, "start the runner", "systemctl enable --now windkraft-runner"); err != nil {
			return err
		}
		note = "The check of the runner passed and the service is started."
	}
	var warnings []string
	for line := range strings.SplitSeq(st.h.output(res), "\n") {
		if strings.HasPrefix(line, "warning:") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) > 0 {
		note += "\n" + strings.Join(warnings, "\n")
	}
	st.checked, st.checkNote = true, note
	return nil
}

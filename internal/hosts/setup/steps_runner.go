// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/runner"

	"go.yaml.in/yaml/v4"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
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
	file, err := st.fileConfig(ctx)
	if errors.Is(err, errBrokenConfig) {
		return nil, fmt.Errorf("%s cannot be read, so its list of allowed repositories would be lost. Repair the file, or set the host up with allowed_repositories: %w", configPath, err)
	}
	if err != nil {
		return nil, err
	}
	for _, r := range file.AllowedRepositories {
		if !ops.ValidRepository(r) {
			return nil, fmt.Errorf("%s allows %q, which is not \"owner\" or \"owner/repository\". Repair the file, or set the host up with allowed_repositories", configPath, r)
		}
	}
	return file.AllowedRepositories, nil
}

// errBrokenConfig is a config.yaml of the host that is not YAML.
var errBrokenConfig = errors.New("it is not valid YAML")

// fileConfig is config.yaml as the host has it. A missing file is an empty one.
func (st *state) fileConfig(ctx context.Context) (config.File, error) {
	var file config.File
	states, err := st.h.fileStates(ctx, configPath)
	if err != nil {
		return file, err
	}
	if _, in := states[configPath]; !in {
		return file, nil
	}
	res, err := st.h.run(ctx, "read the configuration of the runner", "cat "+ops.Quote(configPath))
	if err != nil {
		return file, err
	}
	if err := yaml.Unmarshal([]byte(res.Stdout), &file); err != nil {
		return config.File{}, fmt.Errorf("%w: %w", errBrokenConfig, err)
	}
	return file, nil
}

// keptSettings are the settings a person wrote into config.yaml of the host. The setup never sets
// them itself and keeps them: allow_without_boundary and require_enabled_plugins. A broken file has none.
func (st *state) keptSettings(ctx context.Context) (config.File, error) {
	file, err := st.fileConfig(ctx)
	if errors.Is(err, errBrokenConfig) {
		return config.File{}, nil
	}
	return file, err
}

// allowsWithoutBox reports whether config.yaml of the host allows work without a box.
func (st *state) allowsWithoutBox(ctx context.Context) (bool, error) {
	file, err := st.keptSettings(ctx)
	return file.AllowWithoutBoundary, err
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

// plugins are the plugins the setup installs.
func (st *state) plugins() []gen.HostSetupPlugin {
	if st.body.Plugins == nil || (!claudeChosen(st.body.Agents) && len(st.chosenAgents()) == 0) {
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
func (st *state) config(repositories []string, kept config.File) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "server: %s\ntoken_file: %s\nwork_dir: %s\n", st.s.opt.ServerURL, tokenPath, workDir)
	if len(repositories) > 0 {
		b.WriteString("allowed_repositories:\n")
		for _, r := range repositories {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	if kept.AllowWithoutBoundary {
		b.WriteString("allow_without_boundary: true\n")
	}
	if kept.RequireEnabledPlugins != nil && !*kept.RequireEnabledPlugins {
		b.WriteString("require_enabled_plugins: false\n")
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
		return false, "This host has no runner in Windkraft (yet, or it was deleted). The setup registers one.", nil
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
	kept, err := st.keptSettings(ctx)
	if err != nil {
		return false, "", err
	}
	if sums[configPath] != sum(st.config(repositories, kept)) || states[configPath] != "640 root:"+runnerUser {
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
	kept, err := st.keptSettings(ctx)
	if err != nil {
		return err
	}
	var capacity []ops.Capacity
	if claudeChosen(st.body.Agents) {
		capacity = append(capacity, ops.Capacity{AgentType: gen.Claude, Slots: st.slotsOf(gen.Claude)})
	}
	// The scheduler starts nothing on a program that is signed out.
	for _, a := range st.chosenAgents() {
		capacity = append(capacity, ops.Capacity{AgentType: gen.AgentType(a.name), Slots: st.slotsOf(gen.AgentType(a.name))})
	}
	res, err := st.s.opt.Registrar.Register(ctx, st.hostID, ops.RegisterParams{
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
	if err := st.h.writeFile(ctx, configPath, "0640", "root", runnerUser, st.config(repositories, kept)); err != nil {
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
func (st *state) runnerCheckStep() ops.Step {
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
	var inventory string
	if st.plan != nil {
		ok, msg, err := st.verifyPlugins(ctx, true)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New(msg)
		}
		if msg != "" {
			inventory = "\n" + msg
		}
	}
	active, err := st.runnerActive(ctx)
	if err != nil {
		return err
	}
	if err := st.hideEnvValues(ctx); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, checkLimit+st.s.smoke.grace)
	defer cancel()
	res, err := st.h.sudo(cctx, serviceCommand(checkLimit, "check", "--config", configPath), nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		state := "the service stays stopped"
		if active {
			state = "the service keeps running"
		}
		return fmt.Errorf("the check of the runner failed, %s: %s", state, st.h.output(res)+inventory)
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
	st.checked, st.checkNote = true, note+inventory
	return nil
}

// checkLimit is how long systemd lets the check of the runner run.
const checkLimit = 10 * time.Minute

// hideEnvValues reads the environment files of the service and keeps their values out of the
// messages: the check and the smoke run see them, and an update does not get them in its request.
func (st *state) hideEnvValues(ctx context.Context) error {
	res, err := st.h.sudo(ctx, "cat "+claudeEnvPath+" "+miseEnvPath+" 2>/dev/null; true", nil)
	if err != nil {
		// Never with the output: it holds the values.
		return fmt.Errorf("read the environment files of the runner: %w", err)
	}
	st.h.secrets = append(st.h.secrets, envValues(res.Stdout)...)
	return nil
}

// serviceCommand starts the installed runner with args in a unit of its own, with the user, the
// environment and the restrictions of the service. systemd reads the environment files itself, so
// no login gets into a command line, and ends the command after limit, also when the connection of
// windkraft is gone.
func serviceCommand(limit time.Duration, args ...string) string {
	return serviceProgram(limit, optDir+"/current/windkraft-runner", args...)
}

func serviceProgram(limit time.Duration, program string, args ...string) string {
	cmd := []string{"systemd-run", "--quiet", "--collect", "--wait", "--pipe"}
	properties := append(serviceEnvironment(), serviceRestrictions()...)
	properties = append(properties, fmt.Sprintf("RuntimeMaxSec=%d", int(limit.Seconds())), "TimeoutStopSec=30")
	for _, p := range properties {
		cmd = append(cmd, "--property="+ops.Quote(p))
	}
	cmd = append(cmd, program)
	cmd = append(cmd, args...)
	return strings.Join(cmd, " ")
}

// --- smoke run ---

// smokeConfig is how long the smoke run of the agent programs may take.
type smokeConfig struct {
	// program is the time for each chosen program, extra the time for what runs before them.
	program, extra time.Duration
	// grace is how much longer windkraft waits than systemd, so that systemd ends the run first.
	grace time.Duration
	// now is the clock that tells whether the time limit ended the run.
	now func() time.Time
}

var defaultSmoke = smokeConfig{program: 3 * time.Minute, extra: time.Minute, grace: time.Minute, now: time.Now}

// smokeRunStep keeps the message of its check, as runnerCheckStep does.
func (st *state) smokeRunStep() ops.Step {
	s := st.step("smoke-run", st.smokeRunCheck, st.smokeRunApply)
	s.KeepMessage = true
	return s
}

func (st *state) smokeRunCheck(context.Context) (bool, string, error) {
	if st.smokeNote != "" {
		return true, st.smokeNote, nil
	}
	return false, "The smoke run did not run yet.", nil
}

// smokeRunCommand starts the check with the smoke run as the service would.
func smokeRunCommand(limit time.Duration) string {
	return serviceCommand(limit, "check", "--run", "--signed-in-only", "--config", configPath)
}

// smokeRunApply starts every chosen agent program once. A failure is a warning in the message:
// the step fails only when the time of the whole operation has ended.
func (st *state) smokeRunApply(ctx context.Context) error {
	programs := len(st.chosenAgents())
	if claudeChosen(st.body.Agents) {
		programs++
	}
	if programs == 0 {
		st.smokeNote = "There is no agent program, so no smoke run ran."
		return nil
	}
	cfg := st.s.smoke
	limit := time.Duration(programs)*cfg.program + cfg.extra
	cctx, cancel := context.WithTimeout(ctx, limit+cfg.grace)
	defer cancel()
	start := cfg.now()
	res, err := st.h.sudo(cctx, smokeRunCommand(limit), nil)
	if ctx.Err() != nil {
		return fmt.Errorf("the smoke run was stopped: %w", ctx.Err())
	}
	st.smokeNote = st.h.smokeMessage(res, err, limit, cfg.now().Sub(start) >= limit)
	return nil
}

const (
	// smokeScreen is how many screen lines of a failed program a message keeps.
	smokeScreen = 5
	// smokeProblemRunes and smokeLineRunes cut a problem line and a screen line.
	smokeProblemRunes = 200
	smokeLineRunes    = 80
)

// smokeReport is what check --run printed about the smoke run.
type smokeReport struct {
	// passed counts the programs that passed, leftOut names the ones that are not signed in.
	passed  int
	leftOut []string
	// warnings hold a line for each problem, each followed by the last screen lines of its program.
	warnings []string
	// old says that the runner does not know a flag of the command.
	old bool
}

// readSmokeReport reads the output of check --run. The screen lines of a problem are the indented
// lines below it.
func readSmokeReport(out string) smokeReport {
	var r smokeReport
	var screen []string
	inProblem := false
	flush := func() {
		r.warnings = append(r.warnings, screen[max(0, len(screen)-smokeScreen):]...)
		screen, inProblem = nil, false
	}
	for line := range strings.SplitSeq(out, "\n") {
		if inProblem && strings.HasPrefix(line, "  ") {
			screen = append(screen, "  "+clip(line[2:], smokeLineRunes))
			continue
		}
		flush()
		if problem, ok := strings.CutPrefix(line, "problem: "); ok {
			r.warnings = append(r.warnings, clip("warning: "+problem, smokeProblemRunes))
			inProblem = true
			continue
		}
		if strings.HasPrefix(line, "error: unknown flag:") {
			r.old = true
		}
		rest, ok := strings.CutPrefix(line, "smoke run of ")
		if !ok {
			continue
		}
		if name, ok := strings.CutSuffix(rest, " left out: it is not signed in"); ok {
			r.leftOut = append(r.leftOut, name)
		} else if strings.HasSuffix(rest, " passed") {
			r.passed++
		}
	}
	flush()
	return r
}

// clip cuts a text after n characters.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// smokeMessage is the message of the step for how the command ended. It reads the whole output
// and not only the end that other messages keep, which would drop the problem lines.
func (h host) smokeMessage(res ops.Result, err error, limit time.Duration, timedOut bool) string {
	out := h.hide(res.Stderr + "\n" + res.Stdout)
	r := readSmokeReport(out)
	leftOut := ""
	if len(r.leftOut) > 0 {
		leftOut = "Not tried, because not signed in: " + strings.Join(r.leftOut, ", ") +
			`. Sign in, then run Update, or "windkraft-runner check --run" on the host as the user ` + runnerUser + "."
	}
	var lines []string
	switch {
	case err == nil && res.ExitCode == 0:
		switch {
		case leftOut == "":
			return "Each agent program passed its smoke run."
		case r.passed == 0:
			return leftOut
		}
		return "The other agent programs passed their smoke run.\n" + leftOut
	case timedOut:
		lines = append([]string{fmt.Sprintf("warning: the smoke run took longer than %d minutes", int(limit.Minutes()))}, r.warnings...)
	case err != nil:
		lines = []string{"warning: the smoke run could not run: " + tail(h.hide(err.Error()))}
	case len(r.warnings) > 0:
		lines = r.warnings
	case r.old:
		return "The installed runner has no smoke run yet, so none ran."
	default:
		lines = []string{"warning: the smoke run could not run: " + tail(out)}
	}
	if leftOut != "" {
		lines = append(lines, leftOut)
	}
	lines = append(lines, `The service keeps running. Fix the cause, then run "windkraft-runner check --run" as the user `+runnerUser+", or run Update.")
	return strings.Join(lines, "\n")
}

// PluginCheckStep inspects a linked runner without starting its service.
func (s *Setup) PluginCheckStep(plan *hostwire.PluginPlan) ops.Step {
	st := &state{body: gen.HostSetup{Agents: &gen.HostSetupAgents{}}, s: s, plan: plan}
	st.sync.gitOnly = true
	return st.step("runner-check", func(ctx context.Context) (bool, string, error) {
		if err := st.pluginPrograms(ctx); err != nil {
			return false, "", err
		}
		ok, msg, err := st.verifyPlugins(ctx, false)
		if ok && msg == "" {
			msg = "The installed programs have the required plugins."
		}
		return ok, msg, err
	}, nil)
}

const pluginRetry = " Check the plugin settings, then use Send login and retry Update."

func (st *state) verifyPlugins(ctx context.Context, prepare bool) (bool, string, error) {
	c := runner.PluginCheck{Accounts: st.plan.Accounts, Required: st.plan.Required, Prepare: prepare}
	for _, p := range st.plan.Entries {
		c.Required = append(c.Required, p.Plugin)
	}
	if claudeChosen(st.body.Agents) {
		c.Programs = append(c.Programs, gen.Claude)
	}
	for _, a := range st.chosenAgents() {
		c.Programs = append(c.Programs, gen.AgentType(a.name))
	}
	if len(c.Programs) == 0 {
		return true, "", nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return false, "", fmt.Errorf("encode plugin check: %w", err)
	}
	// Run the verified service binary. The installed runner may predate this check.
	cmd := serviceProgram(checkLimit, ops.Quote(st.s.opt.SelfProgram), "host-service", "plugin-check")
	res, err := st.h.sudo(ctx, cmd, data)
	if err != nil {
		return false, "", fmt.Errorf("check plugins: %w.%s", err, pluginRetry)
	}
	var report runner.PluginReport
	if res.ExitCode != 0 || json.Unmarshal([]byte(res.Stdout), &report) != nil {
		return false, "The runner could not check plugins." + pluginRetry, nil
	}
	var lines []string
	for _, warning := range report.Warnings {
		lines = append(lines, "warning: "+warning)
	}
	lines = append(lines, report.Problems...)
	msg := strings.Join(lines, "\n")
	if len(report.Problems) > 0 {
		return false, msg + pluginRetry, nil
	}
	return true, msg, nil
}

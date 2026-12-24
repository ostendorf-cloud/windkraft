// SPDX-License-Identifier: Elastic-2.0

// Command runner is the windkraft runner: it connects to the server and runs
// agent sessions and checks on its host. `run` is the default, `check` verifies the host.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Set at build time: -ldflags "-X main.version=1.2.3 -X main.revision=<commit>".
var (
	version  = "dev"
	revision = "unknown"
)

func main() {
	os.Exit(execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv))
}

// exitError carries an exit code through cobra.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit code %d", e.code) }

func execute(ctx context.Context, args []string, stdout, stderr io.Writer, lookup config.Lookup) int {
	app := &app{stdout: stdout, stderr: stderr, lookup: lookup}
	root := app.command() //nolint:contextcheck // cobra hands every command its context when it runs.
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.ExecuteContext(ctx); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			return exit.code
		}
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	return 0
}

type app struct {
	stdout, stderr io.Writer
	lookup         config.Lookup

	configFile string
	// mergeWithoutChecks is the value of the flag, used only when the flag was given.
	mergeWithoutChecks bool
	// usage is the value of the flag, used only when the flag was given.
	usage bool
	// requirePlugins is the value of the flag, used only when the flag was given.
	requirePlugins bool
	// withoutBoundary is the value of the flag, used only when the flag was given.
	withoutBoundary bool
	// repositoryDir is the flag of check.
	repositoryDir string
	// smoke is the flag --run of check.
	smoke bool
	// signedInOnly is the flag --signed-in-only of check.
	signedInOnly bool
	flags        config.Sources
}

func (a *app) command() *cobra.Command {
	root := &cobra.Command{
		Use:     "runner",
		Short:   "The windkraft runner",
		Long:    "The windkraft runner connects to the windkraft server and runs agent sessions and checks on this host.\nWithout a command it runs. The token comes from " + config.Prefix + "TOKEN or the file named in " + config.Prefix + "TOKEN_FILE, never from the command line.",
		Version: version + " (" + revision + ")",
		Args:    cobra.NoArgs,
		RunE:    a.run,
	}
	// The flag --version and the command version print the same line.
	root.SetVersionTemplate("windkraft-runner {{.Version}}\n")
	f := root.PersistentFlags()
	f.StringVar(&a.configFile, "config", "", "path of the config file (env "+config.Prefix+"CONFIG)")
	f.StringVar(&a.flags.ServerURL, "server", "", "base URL of the server (env "+config.Prefix+"SERVER)")
	f.StringVar(&a.flags.TokenFile, "token-file", "", "file that holds the token (env "+config.Prefix+"TOKEN_FILE)")
	f.StringVar(&a.flags.WorkDir, "work-dir", "", "directory for mirrors, worktrees, run directories and the spool (env "+config.Prefix+"WORK_DIR)")
	f.StringVar(&a.flags.LogLevel, "log-level", "", "debug, info, warn or error (env "+config.Prefix+"LOG_LEVEL)")
	f.StringVar(&a.flags.ClaudeBinary, "claude-binary", "", "the claude program; claude_binary: \"\" in the config file turns the agent type off (env "+config.Prefix+"CLAUDE_BINARY)")
	f.StringVar(&a.flags.CodexBinary, "codex-binary", "", "the codex program, empty turns the agent type off (env "+config.Prefix+"CODEX_BINARY)")
	f.StringVar(&a.flags.AntigravityBinary, "antigravity-binary", "", "the antigravity program (agy), empty turns the agent type off (env "+config.Prefix+"ANTIGRAVITY_BINARY)")
	f.StringVar(&a.flags.OpenCodeBinary, "opencode-binary", "", "the opencode program, empty turns the agent type off (env "+config.Prefix+"OPENCODE_BINARY)")

	f.BoolVar(&a.mergeWithoutChecks, "allow-merge-without-checks", false, "let the merge check merge a pull request that has no check (env "+config.Prefix+"ALLOW_MERGE_WITHOUT_CHECKS)")
	f.BoolVar(&a.usage, "usage", true, "collect the tokens and the estimated cost of agent runs; sets the OTEL_* variables of the agent (env "+config.Prefix+"USAGE)")
	f.BoolVar(&a.requirePlugins, "require-enabled-plugins", true, "fail a run whose repository enables a plugin that is not loaded; false logs a warning instead (env "+config.Prefix+"REQUIRE_ENABLED_PLUGINS)")
	f.StringSliceVar(&a.flags.AllowedRepositories, "allowed-repository", nil, "owner or owner/repository this runner serves, repeatable, empty means all (env "+config.Prefix+"ALLOWED_REPOSITORIES)")

	f.StringSliceVar(&a.flags.RequiredPlugins, "required-plugin", nil, "plugin the host must have loaded before a run starts, name@marketplace or name@marketplace:version, repeatable (env "+config.Prefix+"REQUIRED_PLUGINS)")

	f.StringSliceVar(&a.flags.AgentEnv, "agent-env", nil, "name of a variable an agent gets besides the ones every agent gets, repeatable (env "+config.Prefix+"AGENT_ENV)")

	f.BoolVar(&a.withoutBoundary, "allow-without-boundary", false, "start runs without the box around an agent when none can be built: the agent can then read the logins of the runner (env "+config.Prefix+"ALLOW_WITHOUT_BOUNDARY)")
	f.StringSliceVar(&a.flags.BoundaryReadPaths, "boundary-read-path", nil, "path the box of an agent reads besides the system, for programs in unusual places, repeatable (env "+config.Prefix+"BOUNDARY_READ_PATHS)")

	f.IntVar(&a.flags.MaxOutputMiB, "max-output-mib", 0, "most terminal output a run keeps, default 256 (env "+config.Prefix+"MAX_OUTPUT_MIB)")

	checkCmd := &cobra.Command{
		Use:   "check",
		Short: "Verify the host: git, gh login, the agent program, the plugins, a read of a repository over HTTPS and SSH and the checks of the allowed repositories; with --run also one run of each agent program",
		Args:  cobra.NoArgs,
		RunE:  a.check,
	}
	checkCmd.Flags().StringVar(&a.repositoryDir, "repository-dir", "", "a clone of a repository: also verify that the plugins it enables are loaded")
	checkCmd.Flags().BoolVar(&a.smoke, "run", false, "also start every agent program that was found once and check that it can work, which spends quota")
	checkCmd.Flags().BoolVar(&a.signedInOnly, "signed-in-only", false, "with --run, leave out an agent program that says it is not signed in")
	root.AddCommand(&cobra.Command{
		Use:   "run",
		Short: "Connect to the server and run work (the default)",
		Args:  cobra.NoArgs,
		RunE:  a.run,
	}, checkCmd, a.signInCommand(), a.statusLineCommand(), a.hostServiceCommand(), &cobra.Command{
		Use:   "version",
		Short: "Print the version and the revision",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			_, _ = fmt.Fprintf(a.stdout, "windkraft-runner %s (%s)\n", version, revision)
		},
	})
	return root
}

func (a *app) file() (config.File, error) {
	path := a.configFile
	if path == "" {
		path, _ = a.lookup(config.Prefix + "CONFIG")
	}
	a.flags.ConfigFile = path
	return config.LoadFile(path)
}

func (a *app) run(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("allow-merge-without-checks") {
		a.flags.AllowMergeWithoutChecks = &a.mergeWithoutChecks
	}
	if cmd.Flags().Changed("usage") {
		a.flags.Usage = &a.usage
	}
	if cmd.Flags().Changed("require-enabled-plugins") {
		a.flags.RequireEnabledPlugins = &a.requirePlugins
	}
	if cmd.Flags().Changed("allow-without-boundary") {
		a.flags.AllowWithoutBoundary = &a.withoutBoundary
	}
	file, err := a.file()
	if err != nil {
		return a.fail(err)
	}
	cfg, err := config.Resolve(a.flags, file, a.lookup)
	if err != nil {
		return a.fail(err)
	}
	config.ScrubEnvironment() // the token must not reach git, gh or an agent
	if err := keepProgramVersions(); err != nil {
		return a.fail(err)
	}
	logger := slog.New(slog.NewJSONHandler(a.stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	url, err := cfg.ConnectURL()
	if err != nil {
		return a.fail(err)
	}
	if err := runner.PlatformProblem(); err != nil {
		return a.fail(err)
	}
	ws, err := workspace.New(cfg.WorkDir)
	if err != nil {
		return a.fail(err)
	}
	adapters := adaptersFor(config.Binaries{Claude: cfg.ClaudeBinary, Codex: cfg.CodexBinary, OpenCode: cfg.OpenCodeBinary, Antigravity: cfg.AntigravityBinary})
	for i, ad := range adapters {
		if claude, ok := ad.(agent.Claude); ok {
			claude.StatusLineCommand, claude.StatusLineFile = statusLineFor(cfg.WorkDir)
			claude.StatusLineFor = statusLineFor
			adapters[i] = claude
		}
	}
	exec := checks.OSExec(cfg.WorkDir)
	pre := preflight{required: cfg.RequiredPlugins, exec: exec, install: checks.OSExecTimeout(cfg.WorkDir, host.MiseTimeout)}
	r := runner.New(runner.Options{
		ConnectURL: url, AgentEnv: cfg.AgentEnv, ServerURL: strings.TrimRight(cfg.ServerURL, "/"), Token: cfg.Token, Policy: cfg.Policy, SpoolLimit: int64(cfg.MaxOutputMiB) << 20, Version: version, Workspace: ws, Adapters: adapters, Usage: cfg.Usage, RequireEnabledPlugins: cfg.RequireEnabledPlugins,
		Checker: &checks.Checker{Exec: exec, Opts: checksOptions(cfg), Logger: logger},
		HostProblems: func(ctx context.Context) []string {
			return append(host.Problems(ctx, exec), pre.helloProblems(ctx, adapters)...)
		},
		Boundary:             newBoundary(),
		AllowWithoutBoundary: cfg.AllowWithoutBoundary,
		BoundaryReadPaths:    cfg.BoundaryReadPaths,
		HidePaths:            hidden(cfg.SecretFiles),
		HostPreflight:        pre.host,
		RepositoryPreflight:  pre.repository,
		Logger:               logger,
	})

	ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	logger.Info("runner starting", "version", version, "server", cfg.ServerURL, "work_dir", cfg.WorkDir)
	if err := r.Run(ctx); err != nil {
		logger.Error("runner ended", "error", err.Error())
		_, _ = fmt.Fprintln(a.stderr, "runner stopped:", err)
		return exitError{code: 1}
	}
	logger.Info("runner stopped")
	return nil
}

func (a *app) check(cmd *cobra.Command, _ []string) error {
	if a.signedInOnly && !a.smoke {
		return errors.New("--signed-in-only works only together with --run")
	}
	if a.smoke {
		if err := runner.PlatformProblem(); err != nil {
			return a.fail(err)
		}
	}
	if err := keepProgramVersions(); err != nil {
		return a.fail(err)
	}
	file, err := a.file()
	if err != nil {
		return a.fail(err)
	}
	binaries := config.ResolveBinaries(a.flags, file, a.lookup)
	adapters := adaptersFor(binaries)
	required, err := config.RequiredPlugins(a.flags, file, a.lookup)
	if err != nil {
		return a.fail(err)
	}
	smoke := smokeSettings{signedInOnly: a.signedInOnly}
	if a.smoke {
		if smoke.workDir, err = config.ResolveWorkDir(a.flags, file, a.lookup); err != nil {
			return a.fail(err)
		}
		if smoke.agentEnv, err = config.AgentEnv(a.flags, file, a.lookup); err != nil {
			return a.fail(err)
		}
		if smoke.readPaths, smoke.secretFiles, err = config.BoxPaths(a.flags, file, a.lookup, smoke.workDir); err != nil {
			return a.fail(err)
		}
	}
	pre := preflight{required: required, exec: checks.OSExec(os.TempDir())}
	types, problems := runner.Probe(cmd.Context(), adapters, func(ctx context.Context) []string {
		return append(host.Problems(ctx, pre.exec), pre.preflightProblems(ctx, adapters)...)
	})
	for _, t := range types {
		_, _ = fmt.Fprintf(a.stdout, "found agent type %s\n", t)
	}
	// A version that differs from the verified one is a warning: the program may still work.
	// A signed-out agent never refuses a run, so it is a warning here too.
	warnings := pre.signInProblems(cmd.Context(), adapters)
	if cmd.Flags().Changed("allow-without-boundary") {
		a.flags.AllowWithoutBoundary = &a.withoutBoundary
	}
	boxProblems, boxWarnings := a.checkBoundary(cmd.Context(), file)
	warnings = append(warnings, boxWarnings...)
	problems = slices.DeleteFunc(problems, func(p string) bool {
		if strings.HasPrefix(p, agent.WarningPrefix) {
			warnings = append(warnings, strings.TrimPrefix(p, agent.WarningPrefix))
			return true
		}
		return false
	})
	// Only a host that passed the other checks can have its repositories probed: gh must work.
	if len(problems) == 0 {
		allowed := config.AllowedRepositories(a.flags, file, a.lookup)
		warnings = append(warnings, host.RepositoryWarnings(cmd.Context(), pre.exec, allowed)...)
		access := host.CheckRepositoryAccess(cmd.Context(), pre.exec, workspace.ReadBranches, allowed)
		if access.Read != "" {
			_, _ = fmt.Fprintln(a.stdout, access.Read)
		}
		problems = append(problems, access.Problems...)
		warnings = append(warnings, access.Warnings...)
	}
	problems = append(problems, a.checkPlugins(cmd.Context(), binaries.Claude, slices.Contains(types, gen.Claude))...)
	problems = append(problems, boxProblems...)
	// screens holds the last output of a failed smoke run, below the line of its problem.
	screens := map[string]string{}
	switch {
	case !a.smoke:
	// No quota is spent on a host that is not ready.
	case len(problems) > 0:
		_, _ = fmt.Fprintln(a.stdout, "smoke run skipped: fix the problems first")
	case len(types) == 0:
		problems = append(problems, "no agent program was found, so the smoke run started nothing")
	default:
		smoke.allowWithoutBoundary = a.allowsWithoutBoundary(file)
		problems = append(problems, a.smokeRuns(cmd.Context(), smoke, adapters, screens)...)
	}
	if len(problems) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "the host is ready")
	}
	for _, p := range problems {
		_, _ = fmt.Fprintln(a.stdout, "problem:", p)
		if screen := screens[p]; screen != "" {
			for _, line := range strings.Split(screen, "\n") {
				_, _ = fmt.Fprintln(a.stdout, "  "+line)
			}
		}
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintln(a.stdout, "warning:", w)
	}
	if len(problems) > 0 {
		return exitError{code: 1}
	}
	return nil
}

// hidden are what no box sees: the directories of the config file and the token
// file, which hold the environment files of the runner too. A file that lies in
// a directory of the system or in a home is hidden alone.
func hidden(files []string) []string {
	home, _ := os.UserHomeDir()
	var out []string
	for _, file := range files {
		dir := filepath.Dir(file)
		if dir == home || slices.Contains([]string{"/", "/etc", "/usr", "/opt"}, dir) {
			dir = file
		}
		out = append(out, dir)
		// A link is hidden with the file it names, which may lie elsewhere.
		if st, err := os.Lstat(file); err == nil && dir != file && st.Mode()&os.ModeSymlink != 0 {
			out = append(out, file)
		}
	}
	return out
}

// checkBoundary reports whether an agent can run in a box.
func (a *app) checkBoundary(ctx context.Context, file config.File) (problems, warnings []string) {
	sandbox := boundary.Select(newBoundary(), a.allowsWithoutBoundary(file))
	if err := sandbox.Probe(ctx); err != nil {
		return []string{"agents cannot run in a box: " + err.Error()}, nil
	}
	if state, reason := sandbox.State(); state == boundary.StateOff {
		return nil, []string{"agents run without a box, as the settings allow: " + reason}
	}
	_, _ = fmt.Fprintln(a.stdout, "agents run in a box")
	return nil, nil
}

// allowsWithoutBoundary is the setting that lets agents run without a box.
func (a *app) allowsWithoutBoundary(file config.File) bool {
	allow := file.AllowWithoutBoundary
	if text, ok := a.lookup(config.Prefix + "ALLOW_WITHOUT_BOUNDARY"); ok && text != "" {
		allow, _ = strconv.ParseBool(text)
	}
	if a.flags.AllowWithoutBoundary != nil {
		allow = *a.flags.AllowWithoutBoundary
	}
	return allow
}

// newBoundary is the box of this system. A test replaces it.
var newBoundary = boundary.New

// keepProgramVersions turns the self-updates of agy and Claude Code off in the environment of
// the runner, so every program the runner starts inherits it.
func keepProgramVersions() error {
	if err := os.Setenv(agent.EnvAgyNoUpdate, agent.AgyNoUpdateValue); err != nil {
		return fmt.Errorf("turn off the self-update of agy: %w", err)
	}
	if err := os.Setenv(agent.EnvClaudeNoUpdate, agent.ClaudeNoUpdateValue); err != nil {
		return fmt.Errorf("turn off the self-update of Claude Code: %w", err)
	}
	return nil
}

// preflight builds the checks the runner makes before a run.
type preflight struct {
	required []config.PluginRequirement
	exec     checks.Exec
	// install runs mise install, which may take long.
	install checks.Exec
}

// agentsOf describes the adapters for the preflight.
func agentsOf(adapters []agent.Adapter) []host.Agent {
	var out []host.Agent
	for _, ad := range adapters {
		a := host.Agent{Type: string(ad.Type())}
		if p, ok := ad.(interface{ Program() string }); ok {
			a.Program = p.Program()
		}
		if p, ok := ad.(interface{ PluginBinary() string }); ok {
			a.PluginProgram = p.PluginBinary()
		}
		// Codex alone: its status command does not see CODEX_API_KEY, the adapter does. The
		// environment is the one of this process, not the filtered one of a run: that filter knows
		// PATH, and Windows usually names it Path.
		if codex, ok := ad.(agent.Codex); ok {
			a.SignedOut = func(ctx context.Context) bool {
				return codex.SignInStatus(ctx, config.ChildEnv(os.Environ())).State == agent.StateSignedOut
			}
		}
		if a.Program != "" {
			out = append(out, a)
		}
	}
	return out
}

// host is the check before the workspace of a run is prepared.
func (p preflight) host(ctx context.Context, adapter agent.Adapter, runDir string) host.Result {
	return host.Preflight(ctx, p.exec, host.Input{Agents: agentsOf([]agent.Adapter{adapter}), Required: p.required, Dir: runDir})
}

// repository is the check after the workspace is prepared.
func (p preflight) repository(ctx context.Context, in host.Checkout) host.RepositoryResult {
	return host.RepositoryPreflight(ctx, p.exec, p.install, in)
}

// helloProblems are the problems the host preflight finds without a run, and
// the agents that report to be signed out. They show on the runner before any
// run starts. Only a failing run check refuses a run.
//
// An agent that reports its sign-in state is left out: that state follows a
// sign-in at once, the problems of the hello stay until the next connection.
// OpenCode reports no state, so it stays in.
func (p preflight) helloProblems(ctx context.Context, adapters []agent.Adapter) []string {
	silent := slices.DeleteFunc(slices.Clone(adapters), func(ad agent.Adapter) bool {
		if _, none := ad.(agent.OpenCode); none {
			return false
		}
		_, reports := ad.(agent.SignInReporter)
		return reports
	})
	return append(p.preflightProblems(ctx, adapters), p.signInProblems(ctx, silent)...)
}

// found are the adapters whose program runs. A program that is missing is a
// problem of its adapter already.
func found(adapters []agent.Adapter) []host.Agent {
	var ok []agent.Adapter
	for _, ad := range adapters {
		if ad.Probe() == nil {
			ok = append(ok, ad)
		}
	}
	return agentsOf(ok)
}

// preflightProblems are the problems of the host preflight without a run.
func (p preflight) preflightProblems(ctx context.Context, adapters []agent.Adapter) []string {
	return host.Preflight(ctx, p.exec, host.Input{Agents: found(adapters), Required: p.required}).All()
}

// signInProblems name the agents that report to be signed out.
func (p preflight) signInProblems(ctx context.Context, adapters []agent.Adapter) []string {
	return host.SignInProblems(ctx, p.exec, found(adapters))
}

// adaptersFor builds the adapters of the runner: one for each agent program that is set.
func adaptersFor(b config.Binaries) []agent.Adapter {
	var adapters []agent.Adapter
	if b.Claude != "" {
		adapters = append(adapters, agent.Claude{Binary: b.Claude})
	}
	if b.Codex != "" {
		adapters = append(adapters, agent.Codex{Binary: b.Codex})
	}
	if b.OpenCode != "" {
		adapters = append(adapters, agent.OpenCode{Binary: b.OpenCode})
	}
	if b.Antigravity != "" {
		adapters = append(adapters, agent.Antigravity{Binary: b.Antigravity})
	}
	return adapters
}

// checkPlugins prints the loaded plugins and returns a problem for each plugin
// the repository in --repository-dir enables and the host lacks. It runs only
// when claude was found: a missing claude is a problem already.
func (a *app) checkPlugins(ctx context.Context, binary string, found bool) []string {
	if !found {
		return nil
	}
	dir := a.repositoryDir
	if dir == "" {
		dir = os.TempDir()
	}
	loaded, err := plugins.Loaded(ctx, checks.OSExec(dir), binary, a.repositoryDir)
	if err != nil {
		if a.repositoryDir != "" {
			return []string{"the plugins cannot be listed: " + err.Error()}
		}
		return nil
	}
	for _, p := range loaded {
		_, _ = fmt.Fprintf(a.stdout, "found plugin %s %s\n", p.ID, p.Version)
	}
	if a.repositoryDir == "" {
		return nil
	}
	enabled, err := plugins.Enabled(a.repositoryDir)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, id := range plugins.Missing(enabled, loaded) {
		problems = append(problems, "enabled plugin "+id+" is not loaded: install it with claude plugin install "+id)
	}
	return problems
}

// fail prints a configuration problem and ends with exit code 1.
func (a *app) fail(err error) error {
	_, _ = fmt.Fprintln(a.stderr, "error:", err)
	return exitError{code: 1}
}

func checksOptions(cfg config.Config) checks.Options {
	o := checks.DefaultOptions()
	o.AllowMergeWithoutChecks = cfg.AllowMergeWithoutChecks
	return o
}

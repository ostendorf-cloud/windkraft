// SPDX-License-Identifier: Elastic-2.0

// Package config reads the settings of the runner from flags, the environment
// and an optional file. A flag wins over the environment, the environment over
// the file, the file over the default.
package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Prefix is the prefix of every environment variable of the runner.
const Prefix = "WINDKRAFT_RUNNER_"

// Secret is a string that never shows itself in a log line or an error.
type Secret string

// String hides the value.
func (Secret) String() string { return "[redacted]" }

// GoString hides the value.
func (Secret) GoString() string { return "[redacted]" }

// LogValue hides the value in a structured log line.
func (Secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// Reveal returns the value.
func (s Secret) Reveal() string { return string(s) }

// Config holds every setting of the runner.
type Config struct {
	// ServerURL is the base URL of the server, for example https://api.example.com.
	ServerURL string
	// Token is the bearer token of the runner.
	Token Secret
	// WorkDir holds mirrors, worktrees, run directories and the spool.
	WorkDir string
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
	// ClaudeBinary is the program of the claude agent type. Empty turns the type off.
	ClaudeBinary string
	// CodexBinary is the program of the codex agent type. Empty turns the type off.
	CodexBinary string
	// OpenCodeBinary is the program of the opencode agent type. Empty turns the type off.
	OpenCodeBinary string
	// AntigravityBinary is the program of the antigravity agent type. Empty turns the type off.
	AntigravityBinary string
	// MaxOutputMiB is the most terminal output a run keeps.
	MaxOutputMiB int
	// AllowMergeWithoutChecks is false by default.
	AllowMergeWithoutChecks bool
	// Usage turns the collection of the usage of agent runs on. It is on by default.
	Usage bool
	// RequireEnabledPlugins fails a run whose repository enables a plugin that is not loaded. It is true by default: the run fails. With false the run warns.
	RequireEnabledPlugins bool
	// RequiredPlugins are the plugins the host must have loaded before a run starts.
	RequiredPlugins []PluginRequirement
	// Policy holds the repository list.
	Policy wire.Policy
	// AgentEnv names variables of the environment of the runner an agent gets
	// besides the ones every agent gets.
	AgentEnv []string
	// AllowWithoutBoundary lets runs start without a box when none can be built.
	// It is false by default. A box that can be built is used all the same.
	AllowWithoutBoundary bool
	// BoundaryReadPaths are paths a box reads besides the system.
	BoundaryReadPaths []string
	// SecretFiles are the config file and the token file. No box sees them.
	SecretFiles []string
}

// PluginRequirement is a plugin the host must have loaded: name@marketplace,
// and optionally the version it must have.
type PluginRequirement struct {
	ID      string
	Version string
}

// String returns the entry as it is written in the settings.
func (r PluginRequirement) String() string {
	if r.Version == "" {
		return r.ID
	}
	return r.ID + ":" + r.Version
}

var requirementPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9._-]*(:[A-Za-z0-9][A-Za-z0-9.+_-]*)?$`)

// ParsePluginRequirement reads an entry of the form name@marketplace or
// name@marketplace:version.
func ParsePluginRequirement(entry string) (PluginRequirement, error) {
	if !requirementPattern.MatchString(entry) {
		return PluginRequirement{}, fmt.Errorf("required plugin %q is not name@marketplace or name@marketplace:version", entry)
	}
	id, version, _ := strings.Cut(entry, ":")
	return PluginRequirement{ID: id, Version: version}, nil
}

// Sources are the raw values of one source, empty when unset.
type Sources struct {
	ServerURL         string
	TokenFile         string
	WorkDir           string
	LogLevel          string
	ClaudeBinary      string
	CodexBinary       string
	OpenCodeBinary    string
	AntigravityBinary string
	// AllowedRepositories and RequiredPlugins are lists from the command line.
	AllowedRepositories, RequiredPlugins, AgentEnv []string
	// AllowMergeWithoutChecks is nil when the flag is not given: a flag wins over the environment, the environment over the file.
	AllowMergeWithoutChecks *bool
	// Usage is nil when the flag is not given.
	Usage *bool
	// RequireEnabledPlugins is nil when the flag is not given.
	RequireEnabledPlugins *bool
	// MaxOutputMiB is the limit of the terminal output of a run, 0 when unset.
	MaxOutputMiB int
	// AllowWithoutBoundary is nil when the flag is not given.
	AllowWithoutBoundary *bool
	// BoundaryReadPaths is the list from the command line.
	BoundaryReadPaths []string
	// ConfigFile is the path of the config file that was read, empty without one.
	ConfigFile string
}

// File is the shape of the config file. It holds no token, only the path of a token file.
type File struct {
	Server    string `yaml:"server"`
	TokenFile string `yaml:"token_file"`
	WorkDir   string `yaml:"work_dir"`
	LogLevel  string `yaml:"log_level"`
	// ClaudeBinary is nil when the file has no claude_binary, which means claude. An empty value turns the type off.
	ClaudeBinary      *string `yaml:"claude_binary"`
	CodexBinary       string  `yaml:"codex_binary"`
	OpenCodeBinary    string  `yaml:"opencode_binary"`
	AntigravityBinary string  `yaml:"antigravity_binary"`
	// AllowMergeWithoutChecks lets the merge check merge a pull request that has no check.
	AllowMergeWithoutChecks bool `yaml:"allow_merge_without_checks"`
	// Usage turns the collection of the usage of agent runs on or off. Unset means on.
	Usage *bool `yaml:"usage"`
	// RequireEnabledPlugins fails a run whose repository enables a plugin that is not loaded. Unset means true.
	RequireEnabledPlugins *bool `yaml:"require_enabled_plugins"`
	// AllowedRepositories limits the repositories: "owner" or "owner/repository".
	AllowedRepositories []string `yaml:"allowed_repositories"`
	// RequiredPlugins are plugins the host must have loaded, as name@marketplace or name@marketplace:version.
	RequiredPlugins []string `yaml:"required_plugins"`
	// MaxOutputMiB limits the terminal output a run keeps.
	MaxOutputMiB int `yaml:"max_output_mib"`
	// AgentEnv are names of variables an agent gets besides the ones every agent gets.
	AgentEnv []string `yaml:"agent_env"`
	// AllowWithoutBoundary lets runs start without a box when none can be built.
	AllowWithoutBoundary bool `yaml:"allow_without_boundary"`
	// BoundaryReadPaths are paths a box reads besides the system.
	BoundaryReadPaths []string `yaml:"boundary_read_paths"`
}

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// LoadFile reads the config file. An empty path returns an empty file.
func LoadFile(path string) (File, error) {
	var f File
	if path == "" {
		return f, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // the path is the config file the operator named
	if err != nil {
		return f, fmt.Errorf("read config file: %w", err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return f, fmt.Errorf("parse config file %s: %w", path, err)
	}
	return f, nil
}

// Resolve merges the sources and validates the result. It reports every problem at once.
func Resolve(flags Sources, file File, lookup Lookup) (Config, error) {
	cfg, missing, wrong := Read(flags, file, lookup)
	if err := errors.Join(slices.Concat(missing, wrong)...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Read merges the sources and checks every setting. It tells a required setting that no source
// names (missing) from a value the runner refuses (wrong). The Config is for the check of a host,
// which goes on with a wrong setting: it holds no refused agent variable, read path or plugin.
// A runner starts only with the Config of Resolve.
func Read(flags Sources, file File, lookup Lookup) (cfg Config, missing, wrong []error) {
	refuse := func(err error) {
		var several interface{ Unwrap() []error }
		switch {
		case err == nil:
		case errors.As(err, &several):
			wrong = append(wrong, several.Unwrap()...)
		default:
			wrong = append(wrong, err)
		}
	}
	env := func(name string) string {
		v, _ := lookup(Prefix + name)
		return v
	}
	pick := func(values ...string) string {
		for _, v := range values {
			if v != "" {
				return v
			}
		}
		return ""
	}

	cfg = Config{
		ServerURL:         pick(flags.ServerURL, env("SERVER"), file.Server),
		ClaudeBinary:      pick(flags.ClaudeBinary, env("CLAUDE_BINARY"), claudeFromFile(file)),
		CodexBinary:       pick(flags.CodexBinary, env("CODEX_BINARY"), file.CodexBinary),
		OpenCodeBinary:    pick(flags.OpenCodeBinary, env("OPENCODE_BINARY"), file.OpenCodeBinary),
		AntigravityBinary: pick(flags.AntigravityBinary, env("ANTIGRAVITY_BINARY"), file.AntigravityBinary),
	}

	cfg.Policy = wire.Policy{
		Repositories: AllowedRepositories(flags, file, lookup),
	}
	refuse(wire.ValidatePolicy(cfg.Policy))

	var err error
	cfg.RequiredPlugins, err = RequiredPlugins(flags, file, lookup)
	refuse(err)
	cfg.AgentEnv, err = AgentEnv(flags, file, lookup)
	refuse(err)

	cfg.MaxOutputMiB = 256
	if text := env("MAX_OUTPUT_MIB"); flags.MaxOutputMiB == 0 && text != "" {
		n, err := strconv.Atoi(text)
		if err != nil {
			refuse(fmt.Errorf("max output %q is not a number of MiB", text))
		}
		flags.MaxOutputMiB = n
	}
	for _, n := range []int{flags.MaxOutputMiB, file.MaxOutputMiB} {
		if n != 0 {
			cfg.MaxOutputMiB = n
			break
		}
	}
	if cfg.MaxOutputMiB < 1 || cfg.MaxOutputMiB > 100000 {
		refuse(errors.New("max output must be between 1 and 100000 MiB"))
	}

	boolean := func(name, variable string, flag, fromFile *bool, fallback bool) bool {
		on, err := readBool(name, flag, env(variable), fromFile, fallback)
		refuse(err)
		return on
	}
	cfg.AllowMergeWithoutChecks = boolean("allow merge without checks", "ALLOW_MERGE_WITHOUT_CHECKS", flags.AllowMergeWithoutChecks, &file.AllowMergeWithoutChecks, false)
	cfg.RequireEnabledPlugins = boolean("require enabled plugins", "REQUIRE_ENABLED_PLUGINS", flags.RequireEnabledPlugins, file.RequireEnabledPlugins, true)
	cfg.Usage = boolean("usage", "USAGE", flags.Usage, file.Usage, true)
	cfg.AllowWithoutBoundary = boolean("allow without boundary", "ALLOW_WITHOUT_BOUNDARY", flags.AllowWithoutBoundary, &file.AllowWithoutBoundary, false)

	level := pick(flags.LogLevel, env("LOG_LEVEL"), file.LogLevel, "info")
	if err := cfg.LogLevel.UnmarshalText([]byte(level)); err != nil {
		refuse(fmt.Errorf("log level %q is not debug, info, warn or error", level))
	}

	if cfg.ServerURL == "" {
		missing = append(missing, errors.New("server URL is required: flag --server or "+Prefix+"SERVER"))
	} else {
		refuse(validateServerURL(cfg.ServerURL))
	}

	cfg.WorkDir, err = ResolveWorkDir(flags, file, lookup)
	refuse(err)
	cfg.BoundaryReadPaths, cfg.SecretFiles, err = BoxPaths(flags, file, lookup, cfg.WorkDir)
	refuse(err)

	tokenFile := pick(flags.TokenFile, env("TOKEN_FILE"), file.TokenFile)
	cfg.Token, err = loadToken(env("TOKEN"), tokenFile)
	if env("TOKEN") == "" && tokenFile == "" {
		missing = append(missing, err)
	} else {
		refuse(err)
	}
	return cfg, missing, wrong
}

// readBool reads a true or false setting: the flag, else the environment, else the file, else the
// fallback. A text in the environment that is neither is refused, also below a flag.
func readBool(name string, flag *bool, env string, fromFile *bool, fallback bool) (bool, error) {
	on := fallback
	if fromFile != nil {
		on = *fromFile
	}
	var err error
	if env != "" {
		if on, err = strconv.ParseBool(env); err != nil {
			err = fmt.Errorf("%s %q is not true or false", name, env)
		}
	}
	if flag != nil {
		on = *flag
	}
	return on, err
}

// checkReadPath refuses a path that would show a box what it must not see: one
// that is or holds the home, the work directory, the token or the config file.
func checkReadPath(path, home, workDir string, secretFiles []string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("boundary read path %q is not absolute", path)
	}
	holds := func(inner string) bool {
		if inner == "" {
			return false
		}
		resolve := func(p string) string {
			if target, err := filepath.EvalSymlinks(p); err == nil {
				return target
			}
			return filepath.Clean(p)
		}
		return boundary.Below(resolve(inner), resolve(path))
	}
	switch {
	case holds(home):
		return fmt.Errorf("boundary read path %s holds the home of the runner user", path)
	case holds(workDir) || boundary.Below(filepath.Clean(path), workDir):
		return fmt.Errorf("boundary read path %s holds or lies in the work directory", path)
	case slices.ContainsFunc(secretFiles, holds):
		return fmt.Errorf("boundary read path %s holds the config file or the token file of the runner", path)
	}
	return nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// checkAgentEnv refuses a name that is none, and a variable the runner sets
// itself or keeps from every agent.
func checkAgentEnv(name string) error {
	switch {
	case !envName.MatchString(name):
		return fmt.Errorf("agent env %q is not the name of a variable: letters, digits and underscores, no digit first", name)
	case strings.HasPrefix(name, "WINDKRAFT_") || name == "WK_RUN_ID" || name == "TERM":
		return fmt.Errorf("agent env %s is set by the runner and cannot be named", name)
	}
	return nil
}

// BoxPaths returns the paths the box of an agent reads besides the system, and
// the files no box sees: the config file and the token file. A read path that
// would show a secret of the runner is reported.
func BoxPaths(flags Sources, file File, lookup Lookup, workDir string) (read, secretFiles []string, err error) {
	env, _ := lookup(Prefix + "BOUNDARY_READ_PATHS")
	tokenFile := flags.TokenFile
	if tokenFile == "" {
		tokenFile, _ = lookup(Prefix + "TOKEN_FILE")
	}
	if tokenFile == "" {
		tokenFile = file.TokenFile
	}
	for _, path := range []string{flags.ConfigFile, tokenFile} {
		if path == "" {
			continue
		}
		if abs, err := filepath.Abs(path); err == nil {
			secretFiles = append(secretFiles, abs)
		}
	}
	home, _ := lookup("HOME")
	var errs []error
	for _, path := range list(flags.BoundaryReadPaths, env, file.BoundaryReadPaths) {
		if err := checkReadPath(path, home, workDir, secretFiles); err != nil {
			errs = append(errs, err)
			continue
		}
		read = append(read, path)
	}
	return read, secretFiles, errors.Join(errs...)
}

// AgentEnv returns the names of the variables an agent gets besides the ones
// every agent gets, from the flag, the environment or the file, in this order.
// Every refused name is reported.
func AgentEnv(flags Sources, file File, lookup Lookup) ([]string, error) {
	env, _ := lookup(Prefix + "AGENT_ENV")
	var names []string
	var errs []error
	for _, name := range list(flags.AgentEnv, env, file.AgentEnv) {
		if err := checkAgentEnv(name); err != nil {
			errs = append(errs, err)
			continue
		}
		names = append(names, name)
	}
	return names, errors.Join(errs...)
}

// AllowedRepositories returns the repositories the runner serves, from the
// flag, the environment or the file, in this order. Resolve reads the same list.
func AllowedRepositories(flags Sources, file File, lookup Lookup) []string {
	env, _ := lookup(Prefix + "ALLOWED_REPOSITORIES")
	return list(flags.AllowedRepositories, env, file.AllowedRepositories)
}

// RequiredPlugins returns the plugins the host must have, from the flag, the
// environment or the file, in this order. Every invalid entry is reported.
func RequiredPlugins(flags Sources, file File, lookup Lookup) ([]PluginRequirement, error) {
	env, _ := lookup(Prefix + "REQUIRED_PLUGINS")
	var out []PluginRequirement
	var errs []error
	for _, entry := range list(flags.RequiredPlugins, env, file.RequiredPlugins) {
		req, err := ParsePluginRequirement(entry)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, req)
	}
	return out, errors.Join(errs...)
}

// list returns the first non-empty source: a list, a comma separated text, a list.
func list(fromFlag []string, fromEnv string, fromFile []string) []string {
	if len(fromFlag) > 0 {
		return fromFlag
	}
	if fromEnv != "" {
		var out []string
		for _, part := range strings.Split(fromEnv, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
		return out
	}
	return fromFile
}

func loadToken(direct, file string) (Secret, error) {
	token := direct
	if token == "" && file != "" {
		data, err := os.ReadFile(file) //nolint:gosec // the path is the token file the operator named
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		token = string(data)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("token is required: " + Prefix + "TOKEN or " + Prefix + "TOKEN_FILE")
	}
	if strings.ContainsAny(token, "\r\n\x00 ") {
		return "", errors.New("token holds white space or control characters")
	}
	return Secret(token), nil
}

// ValidateServerURL refuses a server URL over which a token would travel in clear text.
func ValidateServerURL(raw string) error { return validateServerURL(raw) }

func validateServerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("server URL is not a valid URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("server URL must have no user info, query or fragment")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("server URL must use https: the token would travel in clear text")
	default:
		return fmt.Errorf("server URL scheme %q is not https", u.Scheme)
	}
}

// ConnectURL returns the websocket URL of the runner endpoint.
func (c Config) ConnectURL() (string, error) {
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return "", fmt.Errorf("parse server URL: %w", err)
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/runner/connect"
	return u.String(), nil
}

// Binaries are the agent programs of a runner. An empty value turns the type off.
type Binaries struct {
	Claude, Codex, OpenCode, Antigravity string
}

// Binaries returns the agent programs of the settings.
func (c Config) Binaries() Binaries {
	return Binaries{Claude: c.ClaudeBinary, Codex: c.CodexBinary, OpenCode: c.OpenCodeBinary, Antigravity: c.AntigravityBinary}
}

// ResolveWorkDir returns the absolute work directory: the one set, or
// .windkraft-runner in the home directory.
func ResolveWorkDir(flags Sources, file File, lookup Lookup) (string, error) {
	dir := flags.WorkDir
	if dir == "" {
		dir, _ = lookup(Prefix + "WORK_DIR")
	}
	if dir == "" {
		dir = file.WorkDir
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("work directory is required: flag --work-dir or " + Prefix + "WORK_DIR")
		}
		dir = filepath.Join(home, ".windkraft-runner")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("work directory: %w", err)
	}
	return abs, nil
}

// ResolveBinaries returns the agent programs without the rest of the
// configuration. The command sign-in needs nothing else.
func ResolveBinaries(flags Sources, file File, lookup Lookup) Binaries {
	pick := func(flag, name, fromFile, fallback string) string {
		if flag != "" {
			return flag
		}
		if v, _ := lookup(Prefix + name); v != "" {
			return v
		}
		if fromFile != "" {
			return fromFile
		}
		return fallback
	}
	return Binaries{
		Claude:      pick(flags.ClaudeBinary, "CLAUDE_BINARY", claudeFromFile(file), ""),
		Codex:       pick(flags.CodexBinary, "CODEX_BINARY", file.CodexBinary, ""),
		OpenCode:    pick(flags.OpenCodeBinary, "OPENCODE_BINARY", file.OpenCodeBinary, ""),
		Antigravity: pick(flags.AntigravityBinary, "ANTIGRAVITY_BINARY", file.AntigravityBinary, ""),
	}
}

// claudeFromFile is the claude program of the config file, or the default when the file names none.
func claudeFromFile(file File) string {
	if file.ClaudeBinary == nil {
		return "claude"
	}
	return *file.ClaudeBinary
}

// ChildEnv returns the environment for a program the runner starts: the
// environment of the runner without any variable of the runner itself, so the
// token never reaches git, gh or an agent, plus the given variables.
func ChildEnv(base []string, extra ...string) []string {
	env := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		if !strings.HasPrefix(kv, Prefix) {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// ScrubEnvironment removes the settings of the runner, the token above all,
// from the environment of this process. Call it after the settings are read.
func ScrubEnvironment() {
	for _, kv := range os.Environ() {
		if name, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, Prefix) {
			_ = os.Unsetenv(name)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// The usage of Claude Code sessions outside windkraft: a setup per folder of
// Claude Code in the config directory, two hooks in the settings of that folder
// and a sender that reads the token counts from the session files.

// EnvBriefFile is set by the runner for the agent of a run. The hook does
// nothing with it set: the run reports its usage itself.
const EnvBriefFile = "WINDKRAFT_BRIEF_FILE"

// EnvClaudeDir names the folder of Claude Code, else it is ~/.claude.
const EnvClaudeDir = "CLAUDE_CONFIG_DIR"

// The names inside the folder of one setup.
const (
	usageReportDir = "usage-report"
	reportConfig   = "config.json"
	reportStatus   = "status.json"
	reportLock     = "lock"
	reportSessions = "sessions"
)

// ExternalUsageQuery narrows the usage of external sessions. An empty field
// does not narrow.
type ExternalUsageQuery struct {
	// From and To are UTC days as YYYY-MM-DD, both inclusive.
	From, To string
	// Account is the name of a provider account.
	Account string
}

// ExternalUsage reports the usage of the sessions outside windkraft.
func (c *Client) ExternalUsage(ctx context.Context, u ExternalUsageQuery) (gen.ExternalUsageReport, error) {
	var out gen.ExternalUsageReport
	q := url.Values{}
	for name, day := range map[string]string{"from": u.From, "to": u.To} {
		if day == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			return out, fmt.Errorf("the day %q is not YYYY-MM-DD", day)
		}
		q.Set(name, day)
	}
	if u.Account != "" {
		q.Set("account", u.Account)
	}
	err := c.do(ctx, http.MethodGet, "/usage/external", q, nil, &out)
	return out, err
}

// reportUsage sends requests with the token of a computer. No request checks
// the token.
func (c *Client) reportUsage(ctx context.Context, requests []gen.ExternalUsageRequest) (gen.ExternalUsageReceipt, error) {
	var out gen.ExternalUsageReceipt
	if requests == nil {
		requests = []gen.ExternalUsageRequest{}
	}
	err := c.do(ctx, http.MethodPost, "/usage/external-requests", nil, gen.ExternalUsageSubmission{Requests: requests}, &out)
	return out, err
}

// ReportSetup is the setup of one folder of Claude Code.
type ReportSetup struct {
	// Path is the config file of the setup. The hooks name it.
	Path string `json:"-"`
	// Server and Token are where the sender reports.
	Server string `json:"server"`
	Token  string `json:"token"`
	// Name and Account are those of the token, as the server answered.
	Name    string `json:"name"`
	Account string `json:"account"`
	// ClaudeDir is the folder of Claude Code with the hooks.
	ClaudeDir string `json:"claude_dir"`
}

// ReportState is what the sender last did.
type ReportState struct {
	LastSuccess *time.Time `json:"last_success,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
}

// ClaudeDir is the folder of Claude Code whose sessions a setup reports.
func ClaudeDir(lookup Lookup) (string, error) {
	env := func(name string) string {
		v, _ := lookup(name)
		return v
	}
	dir := env(EnvClaudeDir)
	if dir == "" {
		name := "HOME"
		if runtime.GOOS == "windows" {
			name = "USERPROFILE"
		}
		home := env(name)
		if home == "" {
			return "", fmt.Errorf("the folder of Claude Code is unknown: set %s, or %s", EnvClaudeDir, name)
		}
		dir = filepath.Join(home, ".claude")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("the folder of Claude Code: %w", err)
	}
	return abs, nil
}

// SetupPath is the config file of the setup of a folder of Claude Code, inside
// the config directory of the command and never inside that folder, which people
// keep in repositories.
func SetupPath(configDir, claudeDir string) string {
	sum := sha256.Sum256([]byte(claudeDir))
	return filepath.Join(configDir, usageReportDir, hex.EncodeToString(sum[:6]), reportConfig)
}

// LoadSetup reads a setup. A missing one gives fs.ErrNotExist.
func LoadSetup(path string) (ReportSetup, error) {
	var s ReportSetup
	data, err := os.ReadFile(path) //nolint:gosec // The setup of the person who runs the command.
	if err != nil {
		return s, fmt.Errorf("read the setup: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, errors.New("the setup is not readable: enable it again")
	}
	s.Path = path
	return s, nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writePrivate(path, data)
}

// State reads what the sender last did with a setup.
func (s ReportSetup) State() ReportState {
	var out ReportState
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(s.Path), reportStatus)); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (s ReportSetup) saveState(state ReportState) {
	// The state only informs the person: a sender goes on without it.
	_ = writeJSON(filepath.Join(filepath.Dir(s.Path), reportStatus), state)
}

func (s ReportSetup) client(agent string) *Client {
	return NewClient(Config{Server: s.Server, Token: Secret(s.Token)}, agent)
}

// ResolveServer reads the server alone: a flag, the environment or a context.
// It needs no token of a person.
func ResolveServer(flags Sources, lookup Lookup) (string, error) {
	env := func(name string) string {
		v, _ := lookup(name)
		return strings.TrimSpace(v)
	}
	server := pick(flags.Server, env(EnvServer))
	if named := pick(flags.Context, env(EnvContext)); server == "" || (flags.Server == "" && named != "") {
		selected, err := selectContext(named, lookup)
		if err != nil {
			return "", err
		}
		server = pick(env(EnvServer), selected.server)
	}
	if server == "" {
		return "", errors.New("no server configured: give --server <url>")
	}
	return CheckServer(server)
}

// EnableReport sets a folder of Claude Code up: it checks the token with an
// empty report, stores it and adds the hooks that run program.
func EnableReport(ctx context.Context, configDir, claudeDir, server, tok, program, agent string) (ReportSetup, error) {
	s := ReportSetup{Path: SetupPath(configDir, claudeDir), Server: server, Token: strings.TrimSpace(tok), ClaudeDir: claudeDir}
	if !token.Shape(s.Token, token.ReporterPrefix) {
		return s, fmt.Errorf("the token is not one of a computer: it starts with %s. Add the computer in the settings of the web app", token.ReporterPrefix)
	}
	// A settings file that cannot be changed fails before anything is stored.
	hooks, err := hooksFile(claudeDir)
	if err != nil {
		return s, err
	}
	if _, _, err := hooks.read(); err != nil {
		return s, err
	}
	receipt, err := s.client(agent).reportUsage(ctx, nil)
	if err != nil {
		return s, fmt.Errorf("check the token: %w", err)
	}
	s.Name, s.Account = receipt.Name, receipt.Account
	if err := writeJSON(s.Path, s); err != nil {
		return s, fmt.Errorf("store the token: %w", err)
	}
	now := time.Now().UTC()
	s.saveState(ReportState{LastSuccess: &now})
	if err := hooks.set(program, s.Path); err != nil {
		return s, err
	}
	return s, nil
}

// DisableReport removes the hooks of a setup, its token and its state. It
// reports whether there was anything to remove.
func DisableReport(configDir, claudeDir string) (bool, error) {
	path := SetupPath(configDir, claudeDir)
	hooks, err := hooksFile(claudeDir)
	if err != nil {
		return false, err
	}
	removed, err := hooks.remove(path)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return removed, nil
	}
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		return false, fmt.Errorf("remove the setup: %w", err)
	}
	return true, nil
}

// HooksInstalled reports whether the settings of the folder hold both hooks of
// the setup.
func HooksInstalled(claudeDir, setupPath string) (bool, error) {
	hooks, err := hooksFile(claudeDir)
	if err != nil {
		return false, err
	}
	return hooks.installed(setupPath)
}

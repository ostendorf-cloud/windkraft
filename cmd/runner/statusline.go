// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

// maxStatusLineBytes is the most the status line command reads from Claude Code.
const maxStatusLineBytes = 1 << 20

// statusLineFileName is the file in the work directory that holds the last JSON of the status line.
const statusLineFileName = "claude-status-line.json"

// statusLineFor returns the shell line that Claude Code runs as its status line command and the file
// it writes. The line is this program with the command status-line, so the JSON of Claude Code, which
// holds the limits of the plan, reaches the runner without reading the screen or a login file. It
// returns nothing where no shell line is known.
func statusLineFor(workDir string) (command, file string) {
	exe, err := os.Executable()
	if err != nil || runtime.GOOS == "windows" {
		return "", ""
	}
	file = filepath.Join(workDir, statusLineFileName)
	return shellQuote(exe) + " status-line --out " + shellQuote(file), file
}

// shellQuote quotes a word for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// statusLineCommand is the hidden command Claude Code runs as its status line command. It reads the
// JSON on stdin, keeps it in a file for the runner and prints a short line for the status line.
func (a *app) statusLineCommand() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:    "status-line",
		Short:  "Keep the status line JSON of Claude Code in a file (used by the runner itself)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out == "" {
				return errors.New("--out is required")
			}
			raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxStatusLineBytes+1))
			if err != nil {
				return fmt.Errorf("read the status line JSON: %w", err)
			}
			if err := writeStatusLine(out, raw); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout, "windkraft")
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "the file to write the JSON to")
	return cmd
}

// writeStatusLine stores the JSON in a file. It writes a temporary file next to it and renames it, so the
// runner never reads half a file when two runs write at once. Input that is no JSON object, or is too
// large, changes nothing. Input without usable rate_limits (absent, null or empty), such as the first line
// of a new session, does not replace a file that holds them: the file keeps the last good reading and its
// modification time, which is the time of that reading.
func writeStatusLine(path string, raw []byte) error {
	raw = bytes.TrimSpace(raw)
	var probe map[string]json.RawMessage
	if len(raw) > maxStatusLineBytes || json.Unmarshal(raw, &probe) != nil {
		return errors.New("the status line input is not a JSON object of at most 1 MiB")
	}
	if !hasRateLimits(probe) {
		if old, err := os.ReadFile(path); err == nil { //nolint:gosec // the path is the one the runner gave this command
			var kept map[string]json.RawMessage
			if json.Unmarshal(old, &kept) == nil && hasRateLimits(kept) {
				return nil
			}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".status-line-*")
	if err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write the status line file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	return nil
}

// hasRateLimits tells whether a status line JSON holds at least one window in rate_limits.
func hasRateLimits(doc map[string]json.RawMessage) bool {
	var limits map[string]json.RawMessage
	return json.Unmarshal(doc["rate_limits"], &limits) == nil && len(limits) > 0
}

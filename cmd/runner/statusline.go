// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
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
			if err := agent.WriteStatusLine(out, raw); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout, "windkraft")
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "the file to write the JSON to")
	return cmd
}

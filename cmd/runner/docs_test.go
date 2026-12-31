// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestRunnerBehaviorDocs(t *testing.T) {
	t.Parallel()

	const security = "03.concepts/5.security-model.md"
	const reference = "04.reference/4.runner-configuration.md"
	const oldStartupError = "the agent waits for input at start: no session started"
	baseBranchNote := "`" + strings.TrimPrefix(wire.CheckDetailAlsoRed, " ") + "<branch>)`"
	for _, tt := range []struct {
		name string
		page string
		want string
		old  string
	}{
		{"en/startup", security, "logs a warning and the run continues", oldStartupError},
		{"de/startup", "de/" + security, "schreibt er eine Warnung ins Log und der Lauf geht weiter", oldStartupError},
		{"en/neutral", reference, "neutral check counts as passed", ""},
		{"de/neutral", "de/" + reference, "neutrale Checks zählen als bestanden", ""},
		{"en/base_branch", reference, baseBranchNote, ""},
		{"de/base_branch", "de/" + reference, baseBranchNote, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join("../..", "docs", tt.page)
			data, err := os.ReadFile(path) //nolint:gosec // Only the pages named in this test.
			if err != nil {
				t.Fatal(err)
			}
			page := string(data)
			if !strings.Contains(page, tt.want) {
				t.Errorf("%s is missing %q", tt.page, tt.want)
			}
			if tt.old != "" && strings.Contains(page, tt.old) {
				t.Errorf("%s still documents %q", tt.page, tt.old)
			}
		})
	}
}

func TestRunnerFlagTables(t *testing.T) {
	t.Parallel()
	a := &app{}
	root := a.command()
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	want := make(map[string]string)
	var visit func(*cobra.Command)
	visit = func(c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden {
				return
			}
			name := "--" + f.Name
			if f.Shorthand != "" {
				name += ", -" + f.Shorthand
			}
			value := f.DefValue
			if value == "[]" {
				value = ""
			}
			key := c.CommandPath() + " " + name
			if c.PersistentFlags().Lookup(f.Name) != nil {
				key = "config " + name
			}
			want[key] = value
		})
		for _, child := range c.Commands() {
			if !child.Hidden {
				visit(child)
			}
		}
	}
	visit(root)

	// The settings table gives the defaults after the runner resolves unset flags.
	cfg, _, wrong := config.Read(a.flags, config.File{}, func(string) (string, bool) { return "", false })
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"config --work-dir":       filepath.ToSlash(strings.Replace(cfg.WorkDir, home, "~", 1)),
		"config --log-level":      strings.ToLower(cfg.LogLevel.String()),
		"config --claude-binary":  cfg.ClaudeBinary,
		"config --max-output-mib": strconv.Itoa(cfg.MaxOutputMiB),
	} {
		if _, ok := want[name]; ok {
			want[name] = value
		}
	}
	for _, dir := range []string{"docs/04.reference", "docs/de/04.reference"} {
		t.Run(dir, func(t *testing.T) {
			got := make(map[string]string)
			for _, page := range []string{"4.runner-configuration.md", "5.runner-cli.md"} {
				readFlagTable(t, filepath.Join("../..", dir, page), root.Name(), got)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("runner flag defaults (-command +reference):\n%s", diff)
			}
		})
	}
}

func readFlagTable(t *testing.T, path, rootName string, got map[string]string) {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // Only the four reference pages named in TestRunnerFlagTables.
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| `--") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		name := strings.TrimSuffix(strings.TrimSuffix(cells[0], ", repeatable"), ", wiederholbar")
		command := "config"
		var kind, value, example string
		switch filepath.Base(path) {
		case "4.runner-configuration.md":
			if len(cells) != 7 {
				t.Fatalf("%s: unexpected row %s", path, line)
			}
			kind, example, value = cells[3], cells[4], cells[5]
		case "5.runner-cli.md":
			if len(cells) != 5 {
				t.Fatalf("%s: unexpected row %s", path, line)
			}
			command = strings.Trim(cells[1], "`")
			root, args, _ := strings.Cut(command, " ")
			if root != "windkraft-runner" {
				t.Fatalf("%s: unexpected executable %q", path, root)
			}
			command = strings.TrimSpace(rootName + " " + args)
			kind, value, example = cells[2], cells[3], cells[4]
		default:
			t.Fatalf("%s: unexpected row %s", path, line)
		}
		key := command + " " + strings.ReplaceAll(name, "`", "")
		if kind == "" || example == "" {
			t.Errorf("%s: missing type or example for %s", path, key)
		}
		value, _, _ = strings.Cut(value, ", ")
		if value == "none" || value == "keiner" || value == "keine" {
			value = ""
		}
		got[key] = strings.Trim(value, "`")
	}
}

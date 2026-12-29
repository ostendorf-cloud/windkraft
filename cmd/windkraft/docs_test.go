// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// The reference of the command line tool stays complete: what it names exists,
// every command has a row in its table of commands and every flag is described
// at its command, in both languages.

// referencePages are the two pages of the reference with the heading of their
// table of commands.
var referencePages = map[string]string{
	"docs/04.reference/8.cli.md":    "## Commands",
	"docs/de/04.reference/8.cli.md": "## Befehle",
}

// guidePages are the two pages of the MCP guide, which name commands too.
var guidePages = []string{
	"docs/02.guides/11.connect-an-ai-client.md",
	"docs/de/02.guides/11.connect-an-ai-client.md",
}

var inlineCode = regexp.MustCompile("`([^`\n]+)`")

// codes is the inline code of a line, without the fences.
func codes(line string) []string {
	var out []string
	for _, match := range inlineCode.FindAllStringSubmatch(line, -1) {
		out = append(out, match[1])
	}
	return out
}

func TestDocsNameRealCommands(t *testing.T) {
	t.Parallel()
	root := (&app{}).command()
	pages := guidePages
	for page := range referencePages {
		pages = append(pages, page)
	}
	for _, page := range pages {
		checked := 0
		for n, line := range strings.Split(string(readRepositoryFile(t, page)), "\n") {
			for _, code := range codes(line) {
				ok, problem := checkCommand(root, strings.Fields(code))
				if ok {
					checked++
				}
				if problem != "" {
					t.Errorf("%s:%d: `%s`: %s", page, n+1, code, problem)
				}
			}
		}
		if checked == 0 {
			t.Errorf("%s names no command", page)
		}
	}
}

// documented are the commands the reference has to name: all but help,
// completion and hidden ones.
func documented(cmd *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, c := range cmd.Commands() {
		if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		out = append(out, c)
		out = append(out, documented(c)...)
	}
	return out
}

// words are the names of a command without the name of the program.
func words(c *cobra.Command) []string {
	return strings.Fields(c.CommandPath())[1:]
}

// section is the lines below a heading, up to the next heading of its level.
func section(t *testing.T, page, heading string) []string {
	t.Helper()
	lines := strings.Split(string(readRepositoryFile(t, page)), "\n")
	level := strings.Index(heading, " ")
	for i, line := range lines {
		if line != heading {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if n := strings.Index(lines[j], " "); n > 0 && n <= level && lines[j][:n] == strings.Repeat("#", n) {
				return lines[i+1 : j]
			}
		}
		return lines[i+1:]
	}
	t.Fatalf("%s has no section %q", page, heading)
	return nil
}

// rows are the lines of the tables, without their head.
func rows(lines []string) []string {
	var out []string
	for i, line := range lines {
		if !strings.HasPrefix(line, "|") || strings.HasPrefix(line, "|---") {
			continue
		}
		if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "|---") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// hasWords tells whether the code names the words one after the other, each as
// a whole word.
func hasWords(code string, want ...string) bool {
	return strings.Contains(" "+strings.Join(strings.Fields(code), " ")+" ", " "+strings.Join(want, " ")+" ")
}

// startsWith tells whether the code begins with the words.
func startsWith(code string, want []string) bool {
	return strings.HasPrefix(strings.Join(strings.Fields(code), " ")+" ", strings.Join(want, " ")+" ")
}

// hasRow tells whether a row names the command. The first code of its first
// cell is a whole command, the next ones of that cell may be short and belong
// to the same group. A command below a group may be named by its parent and
// itself anywhere in a row of its group.
func hasRow(row string, path []string) bool {
	cell, _, _ := strings.Cut(strings.TrimPrefix(row, "|"), " | ")
	all := codes(cell)
	whole := append([]string{"windkraft"}, path...)
	if len(all) == 0 || !startsWith(all[0], whole[:2]) {
		return false
	}
	if startsWith(all[0], whole) {
		return true
	}
	switch {
	case len(path) == 2:
		return slices.ContainsFunc(all[1:], func(code string) bool { return startsWith(code, path[1:]) })
	case len(path) > 2:
		return slices.ContainsFunc(codes(row), func(code string) bool { return hasWords(code, path[len(path)-2:]...) })
	}
	return false
}

func TestEveryCommandHasARow(t *testing.T) {
	t.Parallel()
	for page, heading := range referencePages {
		table := rows(section(t, page, heading))
		if len(table) == 0 {
			t.Fatalf("%s: the section %q has no table", page, heading)
		}
		for _, c := range documented((&app{}).command()) {
			// A command that only holds others needs no row of its own.
			if c.HasSubCommands() && !runsItself(c) {
				continue
			}
			found := false
			for _, row := range table {
				found = found || hasRow(row, words(c))
			}
			if !found {
				t.Errorf("%s: the table under %q has no row for `%s`", page, heading, c.CommandPath())
			}
		}
	}
}

// flagDocumented tells whether a line of the page has the flag in inline code
// and is about the command: it names the whole command, or it stands in a
// section of the group of the command and names it by its last word, or the
// heading of its section names exactly this command.
func flagDocumented(page []string, path []string, flag string) bool {
	var heading []string
	fenced := false
	for _, line := range page {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		// A comment of a shell in a code block is no heading.
		if !fenced && strings.HasPrefix(line, "#") {
			heading = codes(line)
			continue
		}
		var hasFlag, namesWhole, namesLast bool
		for _, code := range codes(line) {
			fields := strings.Fields(code)
			for _, word := range fields {
				word = strings.Trim(word, "[]()")
				name, _, _ := strings.Cut(word, "=")
				hasFlag = hasFlag || name == "--"+flag
				namesLast = namesLast || word == path[len(path)-1]
			}
			namesWhole = namesWhole || startsWith(code, append([]string{"windkraft"}, path...)) || len(path) > 1 && startsWith(code, path)
		}
		if !hasFlag {
			continue
		}
		if namesWhole {
			return true
		}
		for _, code := range heading {
			named := strings.Fields(strings.TrimPrefix(code, "windkraft "))
			if len(named) > 0 && named[0] == path[0] && (namesLast || slices.Equal(named, path)) {
				return true
			}
		}
	}
	return false
}

func TestEveryFlagIsDocumentedAtItsCommand(t *testing.T) {
	t.Parallel()
	for page := range referencePages {
		lines := section(t, page, referencePages[page])
		for _, c := range documented((&app{}).command()) {
			c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if f.Hidden || f.Name == "help" {
					return
				}
				if !flagDocumented(lines, words(c), f.Name) {
					t.Errorf("%s: `--%s` of `%s` is not described at its command", page, f.Name, c.CommandPath())
				}
			})
		}
	}
}

func TestFlagIndexMatchesCommandDefaults(t *testing.T) {
	t.Parallel()
	want := make(map[string]string)
	for _, c := range documented((&app{}).command()) {
		c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden || f.Name == "help" {
				return
			}
			value := f.DefValue
			if value == "[]" {
				value = ""
			}
			want[strings.Join(words(c), " ")+" --"+f.Name] = value
		})
	}
	for page, heading := range map[string]string{
		"docs/04.reference/8.cli.md":    "## Flags by name",
		"docs/de/04.reference/8.cli.md": "## Flags nach Namen",
	} {
		got := make(map[string]string)
		for _, row := range rows(section(t, page, heading)) {
			cells := strings.Split(strings.Trim(row, "| "), " | ")
			if len(cells) != 5 {
				t.Fatalf("%s: expected five cells in %s", page, row)
			}
			flag := strings.Trim(cells[0], "`")
			if cells[2] == "" || !hasWords(strings.Trim(cells[4], "`"), flag) {
				t.Errorf("%s: missing type or example for %s", page, flag)
			}
			value := strings.Trim(cells[3], "`")
			if value == "none" || value == "keiner" {
				value = ""
			}
			for _, command := range codes(cells[1]) {
				got[command+" "+flag] = value
			}
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: flag defaults (-command +index):\n%s", page, diff)
		}
	}
}

// runsItself tells whether a command with subcommands does something of its
// own, not only print its help.
func runsItself(c *cobra.Command) bool {
	return c.Runnable() && reflect.ValueOf(c.RunE).Pointer() != reflect.ValueOf(helpRun).Pointer()
}

func TestGlobalFlagSettings(t *testing.T) {
	t.Parallel()
	root := (&app{}).command()
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	want := make(map[string]string)
	root.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		name := "--" + f.Name
		if f.Shorthand != "" {
			name += ", -" + f.Shorthand
		}
		want[name] = f.DefValue
	})
	for page, heading := range map[string]string{
		"docs/04.reference/8.cli.md":    "## Settings",
		"docs/de/04.reference/8.cli.md": "## Einstellungen",
	} {
		got := make(map[string]string)
		for _, row := range rows(section(t, page, heading)) {
			cells := strings.Split(strings.Trim(row, "| "), " | ")
			if len(cells) != 6 || !strings.HasPrefix(cells[1], "`--") {
				continue
			}
			name := strings.ReplaceAll(cells[1], "`", "")
			flag, _, _ := strings.Cut(name, ",")
			if cells[3] == "" || !hasWords(strings.Trim(cells[5], "`"), flag) {
				t.Errorf("%s: missing type or example for %s", page, flag)
			}
			value := strings.Trim(cells[4], "`")
			// An empty context flag leaves the choice to the environment or config.
			if value == "none" || value == "keiner" || (flag == "--context" && (value == "current context" || value == "aktueller Kontext")) {
				value = ""
			}
			got[name] = value
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: global flag defaults (-command +settings):\n%s", page, diff)
		}
	}
}

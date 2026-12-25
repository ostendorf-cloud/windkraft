// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

// The skills and the plugin manifests are at the root of the repository.
const repositoryRoot = "../.."

func readRepositoryFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repositoryRoot, path)) //nolint:gosec // A file of the repository.
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPluginManifests(t *testing.T) {
	var plugin struct {
		Name   string   `json:"name"`
		Skills []string `json:"skills"`
	}
	var market struct {
		Name    string `json:"name"`
		Plugins []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"plugins"`
	}
	for path, into := range map[string]any{".claude-plugin/plugin.json": &plugin, ".claude-plugin/marketplace.json": &market} {
		if err := json.Unmarshal(readRepositoryFile(t, path), into); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if plugin.Name != "windkraft" || market.Name != "windkraft" {
		t.Errorf("plugin is %q and marketplace is %q, want windkraft", plugin.Name, market.Name)
	}
	if len(market.Plugins) != 1 || market.Plugins[0].Name != "windkraft" || market.Plugins[0].Source != "./" {
		t.Errorf("marketplace plugins are %+v, want windkraft from ./", market.Plugins)
	}

	entries, err := os.ReadDir(filepath.Join(repositoryRoot, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dirs = append(dirs, "./skills/"+e.Name())
		text := string(readRepositoryFile(t, "skills/"+e.Name()+"/SKILL.md"))
		parts := strings.SplitN(text, "---\n", 3)
		if len(parts) != 3 || parts[0] != "" {
			t.Errorf("skill %s has no front matter", e.Name())
			continue
		}
		var front struct {
			Name        string `yaml:"name"`
			Description string `yaml:"description"`
		}
		if err := yaml.Unmarshal([]byte(parts[1]), &front); err != nil {
			t.Errorf("skill %s: %v", e.Name(), err)
		}
		if front.Name != e.Name() || front.Description == "" {
			t.Errorf("skill %s has name %q and description %q", e.Name(), front.Name, front.Description)
		}
	}
	slices.Sort(dirs)
	listed := slices.Sorted(slices.Values(plugin.Skills))
	if !slices.Equal(listed, dirs) {
		t.Errorf("plugin.json lists %v, skills/ holds %v", listed, dirs)
	}
}

// Every command and flag that a skill names in inline code exists.
func TestSkillsNameRealCommands(t *testing.T) {
	root := (&app{}).command()
	files, err := filepath.Glob(filepath.Join(repositoryRoot, "skills", "*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	references, err := filepath.Glob(filepath.Join(repositoryRoot, "skills", "*", "references", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	inline := regexp.MustCompile("`([^`\n]+)`")
	checked := 0
	for _, file := range append(files, references...) {
		data, err := os.ReadFile(file) //nolint:gosec // A file of the repository.
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range inline.FindAllStringSubmatch(string(data), -1) {
			ok, problem := checkCommand(root, strings.Fields(match[1]))
			if ok {
				checked++
			}
			if problem != "" {
				t.Errorf("%s: `%s`: %s", file, match[1], problem)
			}
		}
	}
	if checked == 0 {
		t.Error("the skills name no command")
	}
}

// checkCommand reads the words of one piece of inline code. It reports whether
// they are a command or a flag of windkraft, and what does not exist in it.
func checkCommand(root *cobra.Command, words []string) (bool, string) {
	if len(words) == 0 {
		return false, ""
	}
	named := words[0] == "windkraft"
	if named {
		words = words[1:]
	}
	if !named && strings.HasPrefix(words[0], "--") {
		// A flag named alone exists on some command.
		name, _, _ := strings.Cut(strings.TrimPrefix(words[0], "--"), "=")
		if !someCommandHasFlag(root, name) {
			return true, "no command has this flag"
		}
		return true, ""
	}
	if !named && child(root, words[0]) == nil {
		return false, ""
	}

	cmd := root
	for len(words) > 0 && !strings.ContainsAny(words[0][:1], `-<"`) {
		next := child(cmd, words[0])
		if next == nil {
			if cmd.HasSubCommands() {
				return true, "there is no command " + cmd.CommandPath() + " " + words[0]
			}
			break
		}
		cmd, words = next, words[1:]
	}
	cmd.InitDefaultHelpFlag()
	for _, word := range words {
		if !strings.HasPrefix(word, "--") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		if cmd.Flag(name) == nil {
			return true, cmd.CommandPath() + " has no flag --" + name
		}
	}
	return true, ""
}

func child(cmd *cobra.Command, name string) *cobra.Command {
	for _, c := range cmd.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

func someCommandHasFlag(cmd *cobra.Command, name string) bool {
	return cmd.Flag(name) != nil || slices.ContainsFunc(cmd.Commands(), func(c *cobra.Command) bool {
		return someCommandHasFlag(c, name)
	})
}

// `tasks show` loads the comments, and with them the results of the steps, only with --comments.
func TestSkillNamesCommentsFlagOfTasksShow(t *testing.T) {
	for line := range strings.Lines(string(readRepositoryFile(t, "skills/windkraft/SKILL.md"))) {
		if strings.HasPrefix(line, "- `tasks show ") {
			if !strings.Contains(line, "`--comments`") {
				t.Errorf("the line of tasks show does not name --comments: %s", line)
			}
			return
		}
	}
	t.Error("the skill windkraft has no line for tasks show")
}

// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The guide lists every tool of the server once, and no other, in both
// languages.
func TestDocsListEveryTool(t *testing.T) {
	t.Parallel()
	res, err := connect(t, &fakeAPI{}).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, tool := range res.Tools {
		want = append(want, tool.Name)
	}
	slices.Sort(want)

	for page, heading := range map[string]string{
		"../../docs/02.guides/11.connect-an-ai-client.md":    "## The tools",
		"../../docs/de/02.guides/11.connect-an-ai-client.md": "## Die Werkzeuge",
	} {
		got := toolsOfTable(t, page, heading)
		slices.Sort(got)
		// A name that stands twice is in got twice, so it differs as well.
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: the tools of the server and of the table differ (-server +table):\n%s", page, diff)
		}
	}
}

// toolsOfTable reads the names in the first column of the table below the heading.
func toolsOfTable(t *testing.T, page, heading string) []string {
	t.Helper()
	data, err := os.ReadFile(page) //nolint:gosec // A file of the repository.
	if err != nil {
		t.Fatal(err)
	}
	_, below, found := strings.Cut(string(data), "\n"+heading+"\n")
	if !found {
		t.Fatalf("%s has no section %q", page, heading)
	}
	below, _, _ = strings.Cut(below, "\n## ")
	code := regexp.MustCompile("`([^`]+)`")
	var names []string
	for _, line := range strings.Split(below, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cell, _, _ := strings.Cut(strings.TrimPrefix(line, "|"), " | ")
		for _, match := range code.FindAllStringSubmatch(cell, -1) {
			names = append(names, match[1])
		}
	}
	if len(names) == 0 {
		t.Fatalf("%s: the section %q has no table of tools", page, heading)
	}
	return names
}

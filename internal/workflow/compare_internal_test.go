// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestDiffLines(t *testing.T) {
	t.Parallel()
	long := make([]string, maxDiffLines+1)
	for i := range long {
		long[i] = strconv.Itoa(i)
	}
	for name, tt := range map[string]struct {
		a, b []string
		want []string
	}{
		"equal":            {[]string{"a"}, []string{"a"}, []string{"same a"}},
		"a changed line":   {[]string{"a", "b", "c"}, []string{"a", "x", "c"}, []string{"same a", "removed b", "added x", "same c"}},
		"only added":       {nil, []string{"a"}, []string{"added a"}},
		"only removed":     {[]string{"a"}, nil, []string{"removed a"}},
		"a line was moved": {[]string{"a", "b"}, []string{"b", "a"}, []string{"removed a", "same b", "added a"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, l := range diffLines(tt.a, tt.b) {
				got = append(got, string(l.Kind)+" "+l.Text)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	// A section that is too long shows both texts as a whole.
	got := diffLines(long, long)
	if len(got) != 2*len(long) || got[0].Kind != "removed" || got[len(long)].Kind != "added" {
		t.Errorf("long = %d lines", len(got))
	}
}

// humanStep has a one-line instruction that is longer than the 80 characters
// at which a YAML encoder may wrap.
func humanStep(last string) ([]gen.Step, string) {
	instruction := strings.Repeat("read the plan and ", 10) + last
	return []gen.Step{{Key: "ask", Name: "Ask", Type: gen.StepTypeHuman, Human: &gen.HumanStep{Instruction: &instruction}}}, instruction
}

func TestExportKeepsALongLine(t *testing.T) {
	t.Parallel()
	steps, instruction := humanStep("approve it")
	data, err := ExportYAML("Long", "", steps)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "instruction: "+instruction+"\n") {
		t.Errorf("the instruction is not on one line:\n%s", data)
	}
}

func TestCompareKeepsALongLine(t *testing.T) {
	t.Parallel()
	before, removed := humanStep("approve it")
	after, added := humanStep("decline it")
	sections, err := compare(Version{Steps: before}, Version{Steps: after})
	if err != nil {
		t.Fatal(err)
	}
	if len(sections) != 1 {
		t.Fatalf("got %d sections, want 1", len(sections))
	}
	var got []string
	for _, l := range sections[0].Lines {
		if l.Kind != gen.WorkflowDiffSame {
			got = append(got, string(l.Kind)+" "+strings.TrimSpace(l.Text))
		}
	}
	want := []string{"removed instruction: " + removed, "added instruction: " + added}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

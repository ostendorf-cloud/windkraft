// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// maxDiffLines is the longest text of a section that is compared line by line.
const maxDiffLines = 2000

// compare returns the sections of two revisions that differ: the rules, each
// step by key and the order of the steps. Run settings are left out.
func compare(old, mine Version) ([]gen.WorkflowDiffSection, error) {
	out := []gen.WorkflowDiffSection{}
	add := func(kind gen.WorkflowDiffSectionKind, key *string, a, b []string) {
		if !slices.Equal(a, b) {
			out = append(out, gen.WorkflowDiffSection{Kind: kind, Key: key, Lines: diffLines(a, b)})
		}
	}
	add(gen.WorkflowDiffRules, nil, lines(old.Rules), lines(mine.Rules))

	a, err := stepTexts(old.Steps)
	if err != nil {
		return nil, err
	}
	b, err := stepTexts(mine.Steps)
	if err != nil {
		return nil, err
	}
	oldKeys, keys := StepKeys(old.Steps), StepKeys(mine.Steps)
	all := slices.Clone(keys)
	for _, k := range oldKeys {
		if !slices.Contains(all, k) {
			all = append(all, k)
		}
	}
	for _, k := range all {
		add(gen.WorkflowDiffStep, &k, a[k], b[k])
	}
	add(gen.WorkflowDiffOrder, nil, oldKeys, keys)
	return out, nil
}

func lines(text string) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// stepTexts writes each step without its run settings as YAML, by key.
func stepTexts(steps []gen.Step) (map[string][]string, error) {
	text, _ := splitSteps(steps, nil)
	out := make(map[string][]string, len(text))
	for _, s := range text {
		raw, err := json.Marshal(s)
		if err != nil {
			return nil, fmt.Errorf("encode step %s: %w", s.Key, err)
		}
		var value any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("decode step %s: %w", s.Key, err)
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(node(value)); err != nil {
			return nil, fmt.Errorf("write step %s: %w", s.Key, err)
		}
		if err := enc.Close(); err != nil {
			return nil, fmt.Errorf("write step %s: %w", s.Key, err)
		}
		out[s.Key] = lines(buf.String())
	}
	return out, nil
}

// diffLines marks each line of the two texts as same, added or removed, from
// their longest common subsequence.
func diffLines(a, b []string) []gen.WorkflowDiffLine {
	out := []gen.WorkflowDiffLine{}
	line := func(kind gen.WorkflowDiffLineKind, text string) {
		out = append(out, gen.WorkflowDiffLine{Kind: kind, Text: text})
	}
	if len(a) > maxDiffLines || len(b) > maxDiffLines {
		for _, t := range a {
			line(gen.WorkflowDiffRemoved, t)
		}
		for _, t := range b {
			line(gen.WorkflowDiffAdded, t)
		}
		return out
	}
	// common[i][j] is the length of the common subsequence of a[i:] and b[j:].
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			line(gen.WorkflowDiffSame, a[i])
			i, j = i+1, j+1
		case j == len(b) || (i < len(a) && common[i+1][j] >= common[i][j+1]):
			line(gen.WorkflowDiffRemoved, a[i])
			i++
		default:
			line(gen.WorkflowDiffAdded, b[j])
			j++
		}
	}
	return out
}

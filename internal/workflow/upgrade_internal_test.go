// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// releases are the default documents the releases wrote, one file per release
// and built-in workflow that has a structure of its own.
func releaseDocuments(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := filepath.Glob("testdata/releases/*.json")
	if err != nil || len(files) != 5 {
		t.Fatalf("fixtures = %v, %v", files, err)
	}
	out := map[string][]byte{}
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // A fixture of this package.
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".json")] = raw
	}
	return out
}

func TestLegacyStructuresAreTheOnesTheReleasesShipped(t *testing.T) {
	t.Parallel()

	var want []string
	for name, raw := range releaseDocuments(t) {
		doc, err := load(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, key, _ := strings.Cut(name, "-")
		want = append(want, key+" "+structureHash(doc.steps))
		if len(doc.own) != 0 {
			t.Errorf("%s: the texts of a release count as own in %v", name, doc.own)
		}
	}
	slices.Sort(want)
	var got []string
	for line := range legacyStructureSet() {
		got = append(got, line)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("legacy_structures.txt must hold:\n%s", strings.Join(want, "\n"))
	}
}

func TestBothBuiltinFilesShareEverythingButTheLastStep(t *testing.T) {
	t.Parallel()

	all, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].Name != DefaultWorkflowName || all[1].Name != WaitForMergeWorkflowName {
		t.Fatalf("built-ins = %+v", all)
	}
	a, b := all[0], all[1]
	if a.Rules != b.Rules {
		t.Error("the rules differ")
	}
	first, err := Marshal("", a.Steps[:len(a.Steps)-1])
	if err != nil {
		t.Fatal(err)
	}
	second, err := Marshal("", b.Steps[:len(b.Steps)-1])
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Error("the steps before the last differ")
	}
}

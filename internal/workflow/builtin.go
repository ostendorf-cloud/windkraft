// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"embed"
	"fmt"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// DefaultWorkflowName is the name of the built-in workflow of a new project.
const DefaultWorkflowName = "Default"

// WaitForMergeWorkflowName is the name of the second built-in workflow: the
// default, but a person merges the pull request.
const WaitForMergeWorkflowName = "Wait for merge"

// ConceptWorkflowName is the name of the built-in workflow that writes a
// concept, which only a person approves.
const ConceptWorkflowName = "Concept"

// The stable keys of the built-in workflows. The database stores them.
const (
	BuiltinDefault      = "default"
	BuiltinWaitForMerge = "wait_for_merge"
	BuiltinConcept      = "concept"
)

// The built-in workflows come with the release, in the format of an import.
//
//go:embed builtin/*.yaml
var builtinFiles embed.FS

// Builtin is a workflow that comes with the release.
type Builtin struct {
	// Key is the stable key of the workflow, whatever its name is.
	Key, Name, Rules string
	// Steps are normalized. No step names a run or fallbacks: the built-in
	// workflows run on whatever is signed in.
	Steps []gen.Step
}

var builtins = sync.OnceValues(func() ([]Builtin, error) {
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load the contract: %w", err)
	}
	schema := spec.Components.Schemas["WorkflowWrite"]
	if schema == nil {
		return nil, fmt.Errorf("the contract has no schema WorkflowWrite")
	}
	var out []Builtin
	for _, f := range []struct{ key, file string }{
		{BuiltinDefault, "builtin/default.yaml"},
		{BuiltinWaitForMerge, "builtin/wait-for-merge.yaml"},
		// Default stays first: ReleaseRules and builtinInstruction read it.
		{BuiltinConcept, "builtin/concept.yaml"},
	} {
		data, err := builtinFiles.ReadFile(f.file)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f.file, err)
		}
		w, err := ParseYAML(data, schema)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f.file, err)
		}
		if w.Rules == nil || *w.Rules == "" {
			return nil, fmt.Errorf("%s has no rules", f.file)
		}
		steps := Normalize(w.Steps)
		if fields := Validate(steps, nil); len(fields) > 0 {
			return nil, fmt.Errorf("%s is invalid at %s", f.file, fields[0].Field)
		}
		out = append(out, Builtin{Key: f.key, Name: w.Name, Rules: *w.Rules, Steps: steps})
	}
	return out, nil
})

// Builtins returns the built-in workflows of this release. The callers must not
// change what they get.
func Builtins() ([]Builtin, error) { return builtins() }

// ReleaseRules returns the rules of the release. A new workflow without rules
// takes them, and a turn of an initiative and a sorting have them, which have
// no workflow.
func ReleaseRules() (string, error) {
	all, err := builtins()
	if err != nil {
		return "", err
	}
	return all[0].Rules, nil
}

// builtinInstruction returns the instruction the default workflow gives the
// agent step with a key.
func builtinInstruction(key string) (string, bool) {
	all, err := builtins()
	if err != nil {
		return "", false
	}
	for _, s := range all[0].Steps {
		if s.Key == key && s.Agent != nil {
			return s.Agent.Instruction, true
		}
	}
	return "", false
}

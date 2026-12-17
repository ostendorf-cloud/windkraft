// SPDX-License-Identifier: Elastic-2.0

package wire_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestCheckArguments(t *testing.T) {
	t.Parallel()
	extended := wire.Policy{ExtraArguments: []string{"--max-turns"}}
	tests := []struct {
		name   string
		policy wire.Policy
		args   []string
		ok     bool
	}{
		{"none", wire.Policy{}, nil, true},
		{"effort", wire.Policy{}, []string{"--effort", "high"}, true},
		{"equals form", wire.Policy{}, []string{"--effort=high"}, true},
		{"all defaults", wire.Policy{}, []string{"--effort", "max", "--fallback-model", "haiku", "--append-system-prompt", "be brief"}, true},
		{"extended", extended, []string{"--max-turns", "30"}, true},
		{"not extended", wire.Policy{}, []string{"--max-turns", "30"}, false},
		{"skip permissions", wire.Policy{}, []string{"--dangerously-skip-permissions"}, false},
		{"settings file", wire.Policy{}, []string{"--settings", "/tmp/x.json"}, false},
		{"mcp config", wire.Policy{}, []string{"--mcp-config=/tmp/x.json"}, false},
		{"add dir", wire.Policy{}, []string{"--add-dir", "/"}, false},
		{"literal double dash", wire.Policy{}, []string{"--effort", "high", "--", "prompt"}, false},
		{"positional word", wire.Policy{}, []string{"hello"}, false},
		{"reserved model", wire.Policy{}, []string{"--model", "opus"}, false},
		{"reserved even if listed", wire.Policy{ExtraArguments: []string{"--resume"}}, []string{"--resume", "x"}, false},
		{"missing value", wire.Policy{}, []string{"--effort"}, false},
		{"value is an option", wire.Policy{}, []string{"--effort", "--model"}, false},
		{"empty value", wire.Policy{}, []string{"--effort="}, false},
		{"short option", wire.Policy{}, []string{"-p", "x"}, false},
		{"too many", wire.Policy{}, make([]string, 21), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.policy.CheckArguments(tt.args); (err == nil) != tt.ok {
				t.Fatalf("CheckArguments(%q) = %v, want ok=%v", tt.args, err, tt.ok)
			}
		})
	}
}

func TestValidatePolicy(t *testing.T) {
	t.Parallel()
	if err := wire.ValidatePolicy(wire.Policy{ExtraArguments: []string{"--max-turns"}, Repositories: []string{"example", "example/shop"}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []wire.Policy{
		{ExtraArguments: []string{"max-turns"}},
		{ExtraArguments: []string{"--model"}},
		{ExtraArguments: []string{"--x=1"}},
		{Repositories: []string{"a/b/c"}},
		{Repositories: []string{"../x"}},
	} {
		if wire.ValidatePolicy(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestRepositoryAllowed(t *testing.T) {
	t.Parallel()
	repo := wire.Repository{Owner: "Example", Name: "Shop"}
	tests := []struct {
		list []string
		ok   bool
	}{
		{nil, true},
		{[]string{"example"}, true},
		{[]string{"example/shop"}, true},
		{[]string{"other"}, false},
		{[]string{"example/other"}, false},
		{[]string{"exam"}, false},
	}
	for _, tt := range tests {
		if got := (wire.Policy{Repositories: tt.list}).RepositoryAllowed(repo); got != tt.ok {
			t.Errorf("%v: got %v", tt.list, got)
		}
	}
}

func TestCheckValidate(t *testing.T) {
	t.Parallel()
	ok := wire.Check{CheckID: uuid.New(), TaskID: uuid.New(), Action: "wait_for_ci", TimeoutSecs: 60}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*wire.Check){
		"nil id":      func(c *wire.Check) { c.CheckID = uuid.Nil },
		"no timeout":  func(c *wire.Check) { c.TimeoutSecs = 0 },
		"huge":        func(c *wire.Check) { c.TimeoutSecs = 8 * 24 * 3600 },
		"bad action":  func(c *wire.Check) { c.Action = "rm" },
		"nil task id": func(c *wire.Check) { c.TaskID = uuid.Nil },
	} {
		c := ok
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

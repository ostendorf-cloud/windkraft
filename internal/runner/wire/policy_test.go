// SPDX-License-Identifier: Elastic-2.0

package wire_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestValidatePolicy(t *testing.T) {
	t.Parallel()
	if err := wire.ValidatePolicy(wire.Policy{Repositories: []string{"example", "example/shop"}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []wire.Policy{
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
	ok := wire.Check{CheckID: uuid.New(), TaskID: uuid.New(), Lease: 1, Action: "wait_for_ci", TimeoutSecs: 60}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*wire.Check){
		"nil id":         func(c *wire.Check) { c.CheckID = uuid.Nil },
		"no timeout":     func(c *wire.Check) { c.TimeoutSecs = 0 },
		"huge":           func(c *wire.Check) { c.TimeoutSecs = 8 * 24 * 3600 },
		"bad action":     func(c *wire.Check) { c.Action = "rm" },
		"nil task id":    func(c *wire.Check) { c.TaskID = uuid.Nil },
		"negative lease": func(c *wire.Check) { c.Lease = -1 },
	} {
		c := ok
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

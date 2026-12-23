// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// A login needs the connection and root. It does not need a supported system version, also on a
// machine that runs its steps itself and has no connect step.
func TestLoginStepsStartWithTheConnectionAndRoot(t *testing.T) {
	built, err := setup.New(setup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, connect := range [][]ops.Step{nil, {{Key: "connect"}}} {
		steps, err := built.LoginSteps(ops.Target{Connect: connect}, uuid.New(), ops.HostLogin{})
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, s := range steps {
			keys = append(keys, s.Key)
		}
		want := []string{"privileges", "guard"}
		if connect != nil {
			want = []string{"connect", "privileges", "guard"}
		}
		if !slices.Equal(keys[:len(want)], want) || slices.Contains(keys, "os") {
			t.Errorf("steps = %v, want them to start with %v", keys, want)
		}
	}
}

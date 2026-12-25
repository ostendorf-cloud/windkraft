// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

func TestOutputHidesAValueOfSeveralLines(t *testing.T) {
	t.Parallel()
	// Not a key: two parts, so no filter takes it for one.
	const first, second = "AAAAfirstlineofthebody0000", "BBBBsecondlineofthebody111"
	value := "-----BEGIN " + "KEY-----\n" + first + "\n" + second + "\n-----END " + "KEY-----\n"
	h := host{secrets: secretsOf(gen.HostSetup{SigningKey: &value})}
	for name, printed := range map[string]string{
		"the value ends the output": "failed: " + value,
		"one line of the value":     "bad line " + second,
		"indented lines":            "  " + first + "\n  " + second,
	} {
		got := h.output(ops.Result{Stdout: printed})
		if strings.Contains(got, first) || strings.Contains(got, second) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

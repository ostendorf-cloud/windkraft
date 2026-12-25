// SPDX-License-Identifier: Elastic-2.0

package release

import "testing"

func TestHigher(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1.2.4", "1.2.3", true},
		{"1.10.0", "1.9.9", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.2", "1.2.3", false},
		{"1.2.3", "1.2.3-rc.1", true},
		{"1.2.3-rc.1", "1.2.3", false},
		{"1.2.3-rc.10", "1.2.3-rc.9", true},
		{"1.2.4-rc.1", "1.2.3", true},
	} {
		if got, err := Higher(tc.a, tc.b); err != nil || got != tc.want {
			t.Errorf("Higher(%s, %s) = %v, %v", tc.a, tc.b, got, err)
		}
	}
	for _, bad := range []string{"", "dev", "1.2", "1.2.3/../..", "v1.2.3"} {
		if _, err := Higher(bad, "1.2.3"); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestValid(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{"1.2.3": true, "1.2.3-main.4.gabc": true, "dev": false, "": false, "v1.2.3": false} {
		if got := Valid(v); got != want {
			t.Errorf("Valid(%q) = %v", v, got)
		}
	}
}

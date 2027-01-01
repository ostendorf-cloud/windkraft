// SPDX-License-Identifier: Elastic-2.0

package textcut_test

import (
	"testing"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

func TestCuts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, s        string
		n              int
		prefix, suffix string
	}{
		{"negative", "é", -1, "", ""},
		{"zero", "ab", 0, "", ""},
		{"short", "é", 3, "é", "é"},
		{"exact", "界", 3, "界", "界"},
		{"ascii", "abc", 2, "ab", "bc"},
		{"two", "aéb", 2, "a", "b"},
		{"three", "a界b", 3, "a", "b"},
		{"four", "a🌍b", 3, "a", "b"},
		{"whole", "é🌍界", 4, "é", "界"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, suffix := textcut.Prefix(tc.s, tc.n), textcut.Suffix(tc.s, tc.n)
			if prefix != tc.prefix || suffix != tc.suffix || max(len(prefix), len(suffix)) > max(tc.n, 0) || !utf8.ValidString(prefix) || !utf8.ValidString(suffix) {
				t.Errorf("got %q and %q", prefix, suffix)
			}
		})
	}
}

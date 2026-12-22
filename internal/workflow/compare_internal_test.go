// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"slices"
	"strconv"
	"testing"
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

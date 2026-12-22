// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestParseSearch(t *testing.T) {
	t.Parallel()
	number := func(n int64) *int64 { return &n }
	tests := []struct {
		name string
		q    string
		want *search
	}{
		{name: "empty", q: ""},
		{name: "blank", q: " \t\n "},
		{
			name: "words split at white space, the longest goes alone",
			q:    "  Fix\tthe\nRunner  ",
			want: &search{words: []string{"%Fix%", "%the%", "%Runner%"}, longest: "%Runner%", rest: []string{"%Fix%", "%the%"}},
		},
		{
			name: "the longest word counts characters, not bytes",
			q:    "ööö abcd",
			want: &search{words: []string{"%ööö%", "%abcd%"}, longest: "%abcd%", rest: []string{"%ööö%"}},
		},
		{
			name: "the characters of LIKE are ordinary",
			q:    `50% a_b c\d`,
			want: &search{words: []string{`%50\%%`, `%a\_b%`, `%c\\d%`}, longest: `%50\%%`, rest: []string{`%a\_b%`, `%c\\d%`}},
		},
		{name: "a number", q: " 1005 ", want: &search{words: []string{"%1005%"}, longest: "%1005%", rest: []string{}, number: number(1005)}},
		{name: "a number with its sign", q: "#1005", want: &search{words: []string{"%1005%"}, longest: "%1005%", rest: []string{}, number: number(1005)}},
		{
			name: "a number that fits no task is text",
			q:    "99999999999999999999",
			want: &search{words: []string{"%99999999999999999999%"}, longest: "%99999999999999999999%", rest: []string{}},
		},
		{
			name: "a number among words is text",
			q:    "task #1005",
			want: &search{words: []string{"%task%", "%#1005%"}, longest: "%#1005%", rest: []string{"%task%"}},
		},
		{name: "the sign alone is text", q: "#", want: &search{words: []string{"%#%"}, longest: "%#%", rest: []string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseSearch(&tt.q)
			if err != nil {
				t.Fatalf("parseSearch: %v", err)
			}
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(search{})); diff != "" {
				t.Errorf("search mismatch (-want +got):\n%s", diff)
			}
		})
	}
	if got, err := parseSearch(nil); got != nil || err != nil {
		t.Errorf("no q = %+v, %v", got, err)
	}
}

func TestParseSearchRefusesText(t *testing.T) {
	t.Parallel()
	for _, q := range []string{"a\x00b", "a\xffb"} {
		_, err := parseSearch(&q)
		var e *problem.Error
		if !errors.As(err, &e) || e.Code != gen.ValidationFailed || e.Fields[0].Field != "q" {
			t.Errorf("parseSearch(%q) = %v", q, err)
		}
	}
}

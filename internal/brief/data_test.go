// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"fmt"
	"strings"
	"testing"
)

func TestData(t *testing.T) {
	t.Parallel()
	type testCase struct{ name, in, want string }
	cases := []testCase{
		{"empty", "", ""},
		{"no markers", "a plain text\nwith two lines", "a plain text\nwith two lines"},
		{"runs of 1", "a < b > c", "a < b > c"},
		{"runs of 2", "a << b >> c <<>>", "a << b >> c <<>>"},
		{"multi-byte", "ä<<<ö 😀>>>>😀", "ä< <<ö 😀>> >>😀"},
		{"between text", "a<<<<b", "a<< <<b"},
		{"spaced around", "x >>>>> y", "x >> >> > y"},
		{"start and end of a line", "<<<<\ntext >>>>\n<<< more >>>", "<< <<\ntext >> >>\n< << more >> >"},
		{"several runs", "<<< a <<<<< b >>>>>> c", "< << a < << << b >> >> >> c"},
		{"both markers, open first", "<<<<>>>>", "<< <<>> >>"},
		{"both markers, close first", ">>>><<<<", ">> >><< <<"},
		{"newlines around", "\n<<<<\n>>>>\n", "\n<< <<\n>> >>\n"},
		{"already escaped", "< << >> >", "< << >> >"},
	}
	open := []string{"< <<", "<< <<", "< << <<", "<< << <<", "< << << <<", "<< << << <<", "< << << << <<", "<< << << << <<"}
	closing := []string{">> >", ">> >>", ">> >> >", ">> >> >>", ">> >> >> >", ">> >> >> >>", ">> >> >> >> >", ">> >> >> >> >>"}
	for i := range open {
		n := i + 3
		cases = append(cases,
			testCase{fmt.Sprintf("%d open", n), strings.Repeat("<", n), open[i]},
			testCase{fmt.Sprintf("%d close", n), strings.Repeat(">", n), closing[i]})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := data(c.in)
			if got != c.want {
				t.Errorf("data(%q) = %q, want %q", c.in, got, c.want)
			}
			if strings.Contains(got, "<<<") || strings.Contains(got, ">>>") {
				t.Errorf("data(%q) = %q holds a marker", c.in, got)
			}
		})
	}
}

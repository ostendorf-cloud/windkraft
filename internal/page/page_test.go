// SPDX-License-Identifier: Elastic-2.0

package page_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestCursorRoundTrip(t *testing.T) {
	t.Parallel()

	for name, value := range map[string]string{
		"accents and a slash":   "Zoë / ünï",
		"replacement character": "a\uFFFDb",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			in := page.Cursor{Name: value, ID: uuid.New()}
			encoded := page.Encode(in)
			out, err := page.Decode(&encoded)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if diff := cmp.Diff(in, out); diff != "" {
				t.Errorf("cursor mismatch (-want +got):\n%s", diff)
			}
			if strings.ContainsAny(encoded, "+/=") {
				t.Errorf("cursor %q is not URL safe", encoded)
			}
		})
	}
}

func TestDecodeStartAndGarbage(t *testing.T) {
	t.Parallel()

	if c, err := page.Decode(nil); err != nil || c != (page.Cursor{}) {
		t.Errorf("no cursor = %+v, %v", c, err)
	}
	empty := ""
	if c, err := page.Decode(&empty); err != nil || c != (page.Cursor{}) {
		t.Errorf("empty cursor = %+v, %v", c, err)
	}
	for _, bad := range []string{
		"%%%", "bm90IGpzb24", "e30x",
		"eyJuIjoiYf8ifQ",       // {"n":"a\xff"}: a raw byte that is not UTF-8
		"eyJuIjoiYVx1MDAwMCJ9", // {"n":"a\u0000"}: a NUL in the name
	} {
		_, err := page.Decode(&bad)
		var e *problem.Error
		if err == nil || !errorsAs(err, &e) || e.Code != gen.ValidationFailed || e.Fields[0].Field != "cursor" {
			t.Errorf("Decode(%q) = %v", bad, err)
		}
	}
}

func errorsAs(err error, target **problem.Error) bool {
	e, ok := err.(*problem.Error) //nolint:errorlint // Decode returns the type itself.
	if ok {
		*target = e
	}
	return ok
}

func TestCut(t *testing.T) {
	t.Parallel()

	cursorOf := func(s string) page.Cursor { return page.Cursor{Name: s} }
	rows, next := page.Cut([]string{"a", "b", "c"}, 2, cursorOf)
	if len(rows) != 2 || next == nil {
		t.Fatalf("rows = %v, next = %v", rows, next)
	}
	if c, err := page.Decode(next); err != nil || c.Name != "b" {
		t.Errorf("next cursor = %+v, %v", c, err)
	}
	rows, next = page.Cut([]string{"a", "b"}, 2, cursorOf)
	if len(rows) != 2 || next != nil {
		t.Errorf("last page: rows = %v, next = %v", rows, next)
	}
	if rows, next = page.Cut([]string(nil), 2, cursorOf); len(rows) != 0 || next != nil {
		t.Errorf("empty list: rows = %v, next = %v", rows, next)
	}
}

func TestSizeAndFetch(t *testing.T) {
	t.Parallel()

	if page.Size(nil) != 50 {
		t.Error("default size")
	}
	n := 7
	if page.Size(&n) != 7 || page.Fetch(7) != 8 || page.Fetch(1000) != page.MaxLimit+1 || page.Fetch(0) != 2 {
		t.Error("size and fetch")
	}
}

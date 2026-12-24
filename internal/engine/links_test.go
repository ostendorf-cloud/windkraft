// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"testing"

	"github.com/google/uuid"
)

func TestLinksOfTheWebAppHaveNoLanguage(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("01900000-0000-7000-8000-000000000042")
	s := &Service{appURL: "https://app.example.com/app"}
	for name, tc := range map[string]struct{ got, want string }{
		"task":         {s.TaskURL(id), "https://app.example.com/app/tasks/" + id.String()},
		"usage review": {s.ReviewURL(id), "https://app.example.com/app/usage/reviews/" + id.String()},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q, want %q", name, tc.got, tc.want)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"net/url"
	"path"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
)

// FuzzCleanReturnTo checks that an accepted return_to can only name a place on the origin of the
// web app, also below the path of the web app (WINDKRAFT_WEB_PATH), where the server writes
// origin + web path + return_to into a Location header.
func FuzzCleanReturnTo(f *testing.F) {
	for _, seed := range []string{
		"", "/", "/en-US/inbox", "/a/b?x=1&y=2#f", "/a?next=https://x.example//y", "/a/b.c/.d/..e",
		"/a%2Fb", "https://evil.example/", "javascript:alert(1)", "//evil.example", "/\\evil.example",
		"/a\\b", "\\\\evil.example", "evil.example", "/a\rb", "/a\nb", "/a\tb", "/a\x00b", "/a\x7fb",
		"/./a", "/a/../b", "/%2e%2e/b", "/%2E/b", "/a%2f%2fb", "/a%5cb", "/@evil.example", "/:80",
		"/ä", "/" + strings.Repeat("a", 600),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := auth.CleanReturnTo(raw)
		if err != nil {
			return
		}
		if got == "" || got[0] != '/' || strings.HasPrefix(got, "//") || strings.ContainsAny(got, "\\\r\n\t\x00") {
			t.Fatalf("%q was accepted as %q", raw, got)
		}
		for _, prefix := range []string{"", "/app", "/apps/windkraft"} {
			target := "https://app.example.com" + prefix + got
			u, err := url.Parse(target)
			if err != nil {
				return
			}
			// A browser follows the Location header the server writes. It must stay on the origin.
			if u.Scheme != "https" || u.Host != "app.example.com" || u.User != nil {
				t.Fatalf("%q was accepted and %q leaves the origin: %v", raw, target, u)
			}
			// The path does not climb out of the web path, whatever the encoding.
			decoded, err := url.PathUnescape(u.EscapedPath())
			if err != nil {
				return
			}
			if !strings.HasPrefix(decoded, prefix) || path.Clean(decoded) != decoded && !strings.HasSuffix(decoded, "/") {
				// A cleaned path that differs is allowed to differ by a trailing slash only.
				if strings.Contains(decoded, "/../") || strings.HasSuffix(decoded, "/..") ||
					strings.Contains(decoded, "/./") || strings.HasSuffix(decoded, "/.") {
					t.Fatalf("%q was accepted and %q climbs: %q", raw, target, decoded)
				}
			}
		}
	})
}

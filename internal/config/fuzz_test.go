// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"net/url"
	"path"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

// FuzzWebPath checks that an accepted WINDKRAFT_WEB_PATH is a plain path that stays on the origin
// it is appended to: the redirects after the sign-in go to the first origin plus this path.
func FuzzWebPath(f *testing.F) {
	for _, seed := range []string{
		"/app", "/apps/windkraft", "/a-b.c_d~e", "/9lives", "app", "/app/", "/a b", "//x", "/../x",
		"https://example.com/app", "/.hidden", "/a/.b", "/a%2fb", "/a?b", "/a#b", "/a\\b", "", "/",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		env := authEnv()
		env["WINDKRAFT_WEB_PATH"] = raw
		cfg, err := config.Load(lookup(env))
		if err != nil || cfg.Auth.WebPath == "" {
			return
		}
		got := cfg.Auth.WebPath
		const origin = "https://app.example.com"
		if !strings.HasPrefix(got, "/") || strings.HasSuffix(got, "/") || strings.Contains(got, "//") ||
			strings.ContainsAny(got, "?#\\% \t\r\n") {
			t.Fatalf("%q was accepted as %q", raw, got)
		}
		for segment := range strings.SplitSeq(got[1:], "/") {
			if segment == "" || strings.HasPrefix(segment, ".") {
				t.Fatalf("%q was accepted with the segment %q", raw, segment)
			}
		}
		u, err := url.Parse(origin + got + "/en-US/inbox")
		if err != nil || u.Host != "app.example.com" || u.Scheme != "https" || u.User != nil {
			t.Fatalf("%q leaves the origin: %v %v", got, u, err)
		}
		if clean := path.Clean(u.Path); clean != u.Path || !strings.HasPrefix(u.Path, got+"/") {
			t.Fatalf("%q does not stay below itself: %q", got, u.Path)
		}
	})
}

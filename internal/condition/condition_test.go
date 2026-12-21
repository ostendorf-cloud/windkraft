// SPDX-License-Identifier: Elastic-2.0

package condition

import "testing"

func TestCheck(t *testing.T) {
	d := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name                          string
		kind, target, expect, jsonKey string
		field                         string // The field of the problem, empty for none.
	}{
		{"pr ok", PullRequestMerged, "https://github.com/o/r/pull/12", "", "", ""},
		{"pr with query", PullRequestMerged, "https://github.com/o/r/pull/12?x=1", "", "", "target"},
		{"pr other host", PullRequestMerged, "https://example.com/o/r/pull/12", "", "", "target"},
		{"pr with expect", PullRequestMerged, "https://github.com/o/r/pull/12", "x", "", "expect"},
		{"release ok", ReleasePublished, "https://github.com/o/r", "v1.2.3", "", ""},
		{"release git suffix", ReleasePublished, "https://github.com/o/r.git", "v1.2.3", "", ""},
		{"release without tag", ReleasePublished, "https://github.com/o/r", "", "", "expect"},
		{"image ok", ImagePublished, "ghcr.io/o/r:1.2.3", "", "", ""},
		{"image with digest", ImagePublished, "ghcr.io/o/r:1.2.3", d, "", ""},
		{"image without registry", ImagePublished, "r:1.2.3", "", "", "target"},
		{"image without tag", ImagePublished, "ghcr.io/o/r", "", "", "target"},
		{"image bad digest", ImagePublished, "ghcr.io/o/r:1", "sha256:abc", "", "expect"},
		{"image with port", ImagePublished, "localhost:5000/r:1", "", "", ""},
		{"http ok", HTTPVersion, "https://x.example/version", "1.2.3", "", ""},
		{"http json", HTTPVersion, "https://x.example/version", "1.2.3", "build.version", ""},
		{"http without expect", HTTPVersion, "https://x.example/version", "", "", "expect"},
		{"http ftp", HTTPVersion, "ftp://x.example/version", "1", "", "target"},
		{"http bad field", HTTPVersion, "https://x.example/v", "1", "a..b", "json_field"},
		{"unknown kind", "reachable", "https://x", "", "", "kind"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := Check(tc.kind, tc.target, tc.expect, tc.jsonKey)
			got := ""
			if p != nil {
				got = p.Field
			}
			if got != tc.field {
				t.Fatalf("Check problem field = %q (%v), want %q", got, p, tc.field)
			}
		})
	}
}

func TestParseImage(t *testing.T) {
	img, err := ParseImage("ghcr.io/ostendorf-cloud/windkraft:v0.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if img.Registry != "ghcr.io" || img.Repository != "ostendorf-cloud/windkraft" || img.Tag != "v0.5.0" {
		t.Fatalf("ParseImage = %+v", img)
	}
	if _, err := ParseImage("ghcr.io/o/r@sha256:abc"); err == nil {
		t.Fatal("a reference with a digest is refused")
	}
}

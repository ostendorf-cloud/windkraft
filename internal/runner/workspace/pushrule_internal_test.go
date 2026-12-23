// SPDX-License-Identifier: Elastic-2.0

package workspace

import "testing"

func TestPathMatcher(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		patterns []string
		file     string
		blocked  bool
	}{
		{"no pattern", nil, "main.go", false},
		{"a file name in the root", []string{"secrets.env"}, "secrets.env", true},
		{"a file name in a directory", []string{"secrets.env"}, "deploy/secrets.env", true},
		{"another file name", []string{"secrets.env"}, "deploy/secrets.env.example", false},
		{"a wildcard", []string{"*.pem"}, "keys/server.pem", true},
		{"a wildcard that does not match", []string{"*.pem"}, "keys/server.pub", false},
		{"a directory anywhere", []string{"secrets/"}, "a/b/secrets/token", true},
		{"a directory pattern does not match a file of that name", []string{"secrets/"}, "secrets", false},
		{"a directory in the root", []string{"/config/"}, "config/prod.yaml", true},
		{"a rooted directory is not found deeper", []string{"/config/"}, "app/config/prod.yaml", false},
		{"a slash in the middle anchors the pattern", []string{"deploy/prod.yaml"}, "deploy/prod.yaml", true},
		{"an anchored pattern is not found deeper", []string{"deploy/prod.yaml"}, "app/deploy/prod.yaml", false},
		{"a double star in the middle", []string{"a/**/c.txt"}, "a/b/x/c.txt", true},
		{"a double star in the middle matches no directory too", []string{"a/**/c.txt"}, "a/c.txt", true},
		{"a double star at the start", []string{"**/generated/**"}, "pkg/generated/x.go", true},
		{"a double star at the end", []string{"docs/**"}, "docs/a/b.md", true},
		{"a double star at the end does not match the directory name", []string{"docs/**"}, "docs", false},
		{"a negation takes a file out", []string{"*.pem", "!public.pem"}, "keys/public.pem", false},
		{"a negation that comes first is overridden", []string{"!public.pem", "*.pem"}, "keys/public.pem", true},
		{"a negation does not take a file out of a blocked directory", []string{"secrets/", "!secrets/README.md"}, "secrets/README.md", true},
		{"a comment", []string{"# secrets"}, "# secrets", false},
		{"an escaped hash", []string{`\#notes`}, "#notes", true},
		{"blank lines are ignored", []string{"", "  "}, "main.go", false},
		{"trailing blanks are ignored", []string{"a.txt  "}, "a.txt", true},
		{"a question mark", []string{"?.key"}, "a.key", true},
		{"a character class", []string{"[ab].key"}, "b.key", true},
		{"a broken class never matches", []string{"[a.key"}, "a.key", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := newPathMatcher(tt.patterns).blocked(tt.file); got != tt.blocked {
				t.Errorf("blocked(%q) with %q = %v, want %v", tt.file, tt.patterns, got, tt.blocked)
			}
		})
	}
}

func TestNamedCutsTheList(t *testing.T) {
	t.Parallel()
	var many []string
	for i := range 25 {
		many = append(many, string(rune('a'+i)))
	}
	if got, want := named(many[:10]), "a, b, c, d, e, f, g, h, i, j"; got != want {
		t.Errorf("10 names = %q", got)
	}
	if got, want := named(many), "a, b, c, d, e, f, g, h, i, j and 15 more"; got != want {
		t.Errorf("25 names = %q", got)
	}
}

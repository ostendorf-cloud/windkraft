// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"strings"
	"testing"
)

// template holds every placeholder in every form a build writes it: plain, with a slash after it,
// bare, after the origin, and with the escaped slashes of a payload and of JSON.
func template() string {
	var b strings.Builder
	for _, name := range []string{
		"origin", "docs_url", "repository_url", "imprint_url", "privacy_url", "webapp_url", "webapp_path", "docs_sitemap",
	} {
		token := ValueToken(name)
		b.WriteString("<a href=\"" + token + "/page\">x</a>\n")
		b.WriteString("Sitemap: " + token + "\n")
		b.WriteString("{\"u\":\"" + strings.ReplaceAll(token, "/", `\/`) + "\"}\n")
		b.WriteString("p=\"" + strings.ReplaceAll(token, "/", unicodeSlash) + "\"\n")
	}
	for _, base := range []string{BaseToken, BaseToken + "/", BaseToken + BaseToken + "/", ValueToken("origin") + BaseToken} {
		b.WriteString("<link href=\"" + base + "x\"><a href=\"" + base + "\">y</a>\n")
		b.WriteString("p=\"" + strings.ReplaceAll(base, "/", unicodeSlash) + "\"\n")
	}
	b.WriteString("<nav data-wk-any=\"" + ValueToken("imprint_url") + " " + ValueToken("privacy_url") + "\"><a href=\"" + ValueToken("imprint_url") + "\">i</a></nav>\n")
	return b.String()
}

// FuzzSubstitute checks that the settings the server accepts never leave a placeholder behind and
// never make the substitution panic, for every kind of file.
func FuzzSubstitute(f *testing.F) {
	f.Add("https://example.com", "https://docs.example.com", "https://git.example.com/org", "https://legal.example.com/imprint", "https://example.com/app")
	f.Add("https://example.com/app", "https://example.com/docs", "", "", "https://example.com/app")
	f.Add("http://localhost:3000", "", "", "", "")
	f.Add("https://example.com/a/b/c", "https://example.com/a", "https://x.example/?q=1", "https://y.example/p?a=b", "https://example.com/a/b")
	f.Fuzz(func(t *testing.T, public, docs, repository, imprint, webapp string) {
		env := map[string]string{
			"WINDKRAFT_APP_MODE":           "site",
			"WINDKRAFT_APP_PUBLIC_URL":     public,
			"WINDKRAFT_APP_DOCS_URL":       docs,
			"WINDKRAFT_APP_REPOSITORY_URL": repository,
			"WINDKRAFT_APP_IMPRINT_URL":    imprint,
			"WINDKRAFT_APP_WEBAPP_URL":     webapp,
		}
		cfg, err := Load(func(name string) (string, bool) { v, ok := env[name]; return v, ok })
		if err != nil {
			return
		}
		values := tokenValues(cfg)
		for _, name := range []string{"index.html", "robots.txt", "llms.txt", "sitemap.xml", "a.js", "a.json", "a.md"} {
			out, err := substituteFile(name, []byte(template()), cfg, values)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if left := leftoverToken(out); left != "" {
				t.Fatalf("%s: the placeholder %q is left for the settings %v", name, left, env)
			}
		}
	})
}

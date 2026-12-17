// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

var (
	originToken = static.ValueToken("origin")
	baseToken   = static.BaseToken
)

func underPath(public, origin, base string) func(*static.Config) {
	return func(c *static.Config) {
		c.PublicURL, c.PublicOrigin, c.BasePath = public, origin, base
	}
}

func tokenFiles() map[string]string {
	inline := `<script>window.__NUXT__={app:{baseURL:"` + baseToken + `/"},site:"` + originToken + `"};</script>`
	return map[string]string{
		"index.html": `<!DOCTYPE html><html><head><link rel="canonical" href="` + originToken + baseToken + `/en"><script src="` +
			baseToken + `/_nuxt/entry.js" type="module"></script>` + inline + `</head><body></body></html>`,
		"_nuxt/entry.js":       "export const a = 1;\n",
		"_nuxt/favicon.js":     `export const icon = "` + baseToken + `/favicon.svg";` + "\n",
		"sitemap.xml":          `<urlset><url><loc>` + originToken + baseToken + `/en</loc></url></urlset>`,
		"robots.txt":           "User-agent: *\nSitemap: " + originToken + baseToken + "/sitemap.xml\n",
		"llms.txt":             "- [a](" + originToken + "/a.md)\n",
		"config-free.json":     `{"url":"` + originToken + `"}`,
		"manifest.webmanifest": `{"start_url":"` + baseToken + `/"}`,
	}
}

func body(t *testing.T, h http.Handler, target string) (string, *httptest.ResponseRecorder) {
	t.Helper()
	rec := do(t, h, http.MethodGet, target, nil)
	return rec.Body.String(), rec
}

func TestSubstitutionWritesOriginAndBasePath(t *testing.T) {
	t.Parallel()
	h := newHandler(t, tokenFiles(), underPath("https://example.com/app", "https://example.com", "/app"))
	tests := []struct {
		target string
		want   string
	}{
		{"/app/", `<link rel="canonical" href="https://example.com/app/en">`},
		{"/app/", `src="/app/_nuxt/entry.js"`},
		{"/app/", `app:{baseURL:"/app/"}`},
		{"/app/sitemap.xml", `<loc>https://example.com/app/en</loc>`},
		{"/app/robots.txt", "Sitemap: https://example.com/app/sitemap.xml\n"},
		{"/app/config-free.json", `{"url":"https://example.com"}`},
		{"/app/manifest.webmanifest", `{"start_url":"/app/"}`},
		{"/app/_nuxt/favicon.js", `"/app/favicon.svg"`},
		// The documentation layer writes the origin and leaves out the path.
		{"/app/llms.txt", "https://example.com/app/a.md"},
	}
	for _, tc := range tests {
		got, rec := body(t, h, tc.target)
		if rec.Code != 200 || !strings.Contains(got, tc.want) {
			t.Errorf("%s: status %d, body %q, want it to contain %q", tc.target, rec.Code, got, tc.want)
		}
		if strings.Contains(got, "__wk_") {
			t.Errorf("%s: a placeholder is left: %q", tc.target, got)
		}
	}
}

func TestSubstitutionReachesEscapedSlashes(t *testing.T) {
	t.Parallel()
	// The payload of Nuxt writes a slash as a backslash and u002F.
	u := "\\" + "u002F"
	page := `<!DOCTYPE html><html><body><script>window.__NUXT__={site:"https:` + u + u + `__wk_origin__.invalid",base:"` + u + `__wk_base__` + u + `x"};` +
		`</script></body></html>`
	json := `{"a":"https:\/\/__wk_origin__.invalid\/__wk_base__"}`
	h := newHandler(t, map[string]string{"index.html": page, "a.json": json}, underPath("https://example.com/docs", "https://example.com", "/docs"))
	want := `site:"https:` + u + u + `example.com",base:"` + u + `docs` + u + `x"`
	if got, _ := body(t, h, "/docs/"); !strings.Contains(got, want) {
		t.Errorf("page = %q, want it to contain %q", got, want)
	}
	if got, _ := body(t, h, "/docs/a.json"); got != `{"a":"https:\/\/example.com\/docs"}` {
		t.Errorf("json = %q", got)
	}
}

func TestADoubledBasePathBecomesOne(t *testing.T) {
	t.Parallel()
	files := map[string]string{"index.html": "<!DOCTYPE html><html></html>", "sitemap.xml": originToken + baseToken + baseToken + "/page"}
	h := newHandler(t, files, underPath("https://example.com/docs", "https://example.com", "/docs"))
	if got, _ := body(t, h, "/docs/sitemap.xml"); got != "https://example.com/docs/page" {
		t.Errorf("sitemap = %q", got)
	}
}

func TestSubstitutionAtTheRootOfAHost(t *testing.T) {
	t.Parallel()
	h := newHandler(t, tokenFiles(), underPath("https://example.com", "https://example.com", ""))
	got, _ := body(t, h, "/")
	for _, want := range []string{`href="https://example.com/en"`, `src="/_nuxt/entry.js"`, `baseURL:"/"`} {
		if !strings.Contains(got, want) {
			t.Errorf("index = %q, want it to contain %q", got, want)
		}
	}
}

func TestSiteIsServedBelowItsBasePathOnly(t *testing.T) {
	t.Parallel()
	h := newHandler(t, tokenFiles(), underPath("https://example.com/app", "https://example.com", "/app"))
	for target, want := range map[string]int{
		"/app/":               200,
		"/app/_nuxt/entry.js": 200,
		"/app/missing.js":     404,
		"/":                   404,
		"/_nuxt/entry.js":     404,
		"/other/":             404,
		"/application/":       404,
		"/healthz":            200,
		"/app/healthz":        200,
	} {
		if rec := do(t, h, http.MethodGet, target, nil); rec.Code != want {
			t.Errorf("%s: status = %d, want %d", target, rec.Code, want)
		}
	}
	rec := do(t, h, http.MethodGet, "/app", nil)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/app/" {
		t.Errorf("/app: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSettingsOfTheAppAreServedBelowTheBasePath(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), underPath("https://example.com/app", "https://example.com", "/app"))
	got := settingsOf(t, h, "/app/config.json")
	if got["api_url"] != apiURL {
		t.Errorf("api_url = %q", got["api_url"])
	}
}

func TestAFileThatChangedIsNotImmutable(t *testing.T) {
	t.Parallel()
	h := newHandler(t, tokenFiles(), underPath("https://example.com/app", "https://example.com", "/app"))
	_, plain := body(t, h, "/app/_nuxt/entry.js")
	if got := plain.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("a hashed file without a placeholder: Cache-Control = %q, want immutable", got)
	}
	_, changed := body(t, h, "/app/_nuxt/favicon.js")
	if got := changed.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("a hashed file with a placeholder: Cache-Control = %q, want no-cache", got)
	}
	if changed.Header().Get("ETag") == "" {
		t.Error("a changed file has no ETag")
	}
}

func TestETagFollowsTheValue(t *testing.T) {
	t.Parallel()
	files := map[string]string{"index.html": "<!DOCTYPE html><html></html>", "a.json": `{"url":"` + originToken + `"}`}
	one := newHandler(t, files, underPath("https://one.example.com", "https://one.example.com", ""))
	two := newHandler(t, files, underPath("https://two.example.com", "https://two.example.com", ""))
	_, a := body(t, one, "/a.json")
	_, b := body(t, two, "/a.json")
	if a.Header().Get("ETag") == b.Header().Get("ETag") {
		t.Errorf("two values of the same length share the ETag %s", a.Header().Get("ETag"))
	}
}

func TestPolicyHashesCoverTheSubstitutedScript(t *testing.T) {
	t.Parallel()
	h := newHandler(t, tokenFiles(), underPath("https://example.com/app", "https://example.com", "/app"))
	got, rec := body(t, h, "/app/")
	start := strings.Index(got, "<script>") + len("<script>")
	end := strings.Index(got[start:], "</script>")
	script := got[start : start+end]
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, hashOf(script)) {
		t.Errorf("the policy %q has no hash of the substituted script %q", csp, script)
	}
}

func TestAPlaceholderThatIsLeftFailsTheStart(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"unknown.html": `<a href="https://__wk_nothing__.invalid/x">x</a>`,
		"encoded.json": `{"a":"https%3A%2F%2F%5F%5Fwk_origin"}`,
		"_nuxt/old.js": `const a = "__wk_unknown__";`,
		"page.xml":     `<a>__wk_x__</a>`,
	} {
		files := map[string]string{"index.html": "<!DOCTYPE html><html></html>", name: content}
		dir := newDir(t, files)
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = static.NewApp(root.FS(), static.Config{APIURL: apiURL})
		_ = root.Close()
		if err == nil || !strings.Contains(err.Error(), "placeholder") || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: error = %v, want one that names the file and a placeholder", name, err)
		}
	}
}

func TestAnElementWithAnEmptySettingIsRemoved(t *testing.T) {
	t.Parallel()
	page := `<!DOCTYPE html><html><head><meta name="x" content="` + static.ValueToken("repository_url") + `"></head><body>` +
		`<footer><a href="` + static.ValueToken("imprint_url") + `" class="a"><span>Imprint <b>now</b></span></a>` +
		`<a href="` + static.ValueToken("privacy_url") + `/more">Privacy</a><p>kept</p></footer>` +
		`<script>window.__NUXT__={imprint:"` + static.ValueToken("imprint_url") + `"};</script></body></html>`
	files := map[string]string{"index.html": page}
	h := newHandler(t, files, func(c *static.Config) {
		c.Site, c.APIURL = true, ""
		c.PrivacyURL = "https://example.com/privacy"
	})
	got, _ := body(t, h, "/")
	for _, gone := range []string{"Imprint", "<meta", "class=\"a\""} {
		if strings.Contains(got, gone) {
			t.Errorf("page %q still has %q", got, gone)
		}
	}
	for _, kept := range []string{`<a href="https://example.com/privacy/more">Privacy</a>`, "<p>kept</p>", `imprint:""`} {
		if !strings.Contains(got, kept) {
			t.Errorf("page %q lost %q", got, kept)
		}
	}
}

func TestAnElementStaysWhileOneOfItsSettingsIsSet(t *testing.T) {
	t.Parallel()
	page := `<!DOCTYPE html><html><body><nav data-wk-any="` + static.ValueToken("imprint_url") + ` ` + static.ValueToken("privacy_url") +
		`"><a href="` + static.ValueToken("privacy_url") + `">Privacy</a></nav></body></html>`
	files := map[string]string{"index.html": page}
	none := newHandler(t, files, func(c *static.Config) { c.Site, c.APIURL = true, "" })
	if got, _ := body(t, none, "/"); strings.Contains(got, "<nav") {
		t.Errorf("no setting is set, page = %q", got)
	}
	one := newHandler(t, files, func(c *static.Config) { c.Site, c.APIURL, c.PrivacyURL = true, "", "https://example.com/p" })
	if got, _ := body(t, one, "/"); !strings.Contains(got, `<a href="https://example.com/p">Privacy</a>`) {
		t.Errorf("one setting is set, page = %q", got)
	}
}

func TestALineWithAnEmptySettingIsRemoved(t *testing.T) {
	t.Parallel()
	robots := "User-agent: *\nAllow: /\nDisallow: " + static.ValueToken("webapp_path") + "\nSitemap: " + static.ValueToken("docs_sitemap") + "\nSitemap: " +
		originToken + baseToken + "/sitemap.xml\n"
	files := map[string]string{"index.html": "<!DOCTYPE html><html></html>", "robots.txt": robots}

	one := newHandler(t, files, func(c *static.Config) {
		c.Site, c.APIURL = true, ""
		c.PublicURL, c.PublicOrigin = "https://example.com", "https://example.com"
		c.WebAppURL = "https://example.com/app"
		c.DocsURL = "https://example.com/docs"
	})
	got, _ := body(t, one, "/robots.txt")
	want := "User-agent: *\nAllow: /\nDisallow: /app/\nSitemap: https://example.com/docs/sitemap_index.xml\nSitemap: https://example.com/sitemap.xml\n"
	if got != want {
		t.Errorf("one host: robots.txt = %q, want %q", got, want)
	}

	// Other hosts: no line about a path of this host, no sitemap of another host.
	two := newHandler(t, files, func(c *static.Config) {
		c.Site, c.APIURL = true, ""
		c.PublicURL, c.PublicOrigin = "https://example.com", "https://example.com"
		c.WebAppURL = "https://app.example.com"
		c.DocsURL = "https://docs.example.com"
	})
	got, _ = body(t, two, "/robots.txt")
	want = "User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap.xml\n"
	if got != want {
		t.Errorf("hosts apart: robots.txt = %q, want %q", got, want)
	}
}

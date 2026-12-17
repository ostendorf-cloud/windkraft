// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

const siteStyled = `<!DOCTYPE html><html><head>
<script>window.__NUXT__={};</script>
<style>body{margin:0}</style>
</head><body><div style="width:10px">a</div><svg style="fill:red" /><p style="width:10px">b</p></body></html>`

func siteFiles() map[string]string {
	return map[string]string{
		"index.html":                 siteStyled,
		"404.html":                   `<!DOCTYPE html><html><body>nothing here <script>window.gone=1;</script></body></html>`,
		"guides/start/index.html":    `<html><body>start</body></html>`,
		"guides/start.md":            "# Start",
		"guides/empty/readme.txt":    "no index",
		"config.json":                `{"from":"the site"}`,
		"_nuxt/entry.js":             largeJS,
		"llms.txt":                   "llms",
		"_payload.json":              "{}",
		".env":                       "SECRET=1",
		"api/projects/index.html":    `<html><body>projects</body></html>`,
		"api/projects/_payload.json": "{}",
	}
}

func newSite(t *testing.T) http.Handler {
	t.Helper()
	return newHandler(t, siteFiles(), func(c *static.Config) {
		c.Site = true
		c.APIURL = ""
	})
}

func TestSiteServesRealPagesAndRealNotFound(t *testing.T) {
	t.Parallel()
	h := newSite(t)
	tests := []struct {
		name   string
		target string
		status int
		body   string
	}{
		{"root", "/", 200, "width:10px"},
		{"a directory serves its index", "/guides/start", 200, "start"},
		{"a directory with a trailing slash", "/guides/start/", 200, "start"},
		{"an unknown page is a real 404", "/guides/missing", 404, "nothing here"},
		{"an unknown deep path is a real 404", "/a/b/c/d", 404, "nothing here"},
		{"a missing file is a 404", "/missing.js", 404, "nothing here"},
		{"a directory without an index is a 404", "/guides/empty", 404, "nothing here"},
		{"the markdown of a page", "/guides/start.md", 200, "# Start"},
		{"a hidden file is refused", "/.env", 404, "nothing here"},
		{"config.json is an ordinary file", "/config.json", 200, "the site"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, tc.target, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("body %q lacks %q", rec.Body.String(), tc.body)
			}
		})
	}
}

func TestSiteNotFoundPage(t *testing.T) {
	t.Parallel()
	h := newSite(t)

	rec := do(t, h, http.MethodGet, "/nope", nil)
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, hashOf("window.gone=1;")) {
		t.Errorf("the policy of the 404 page %q lacks the hash of its script", csp)
	}

	head := do(t, h, http.MethodHead, "/nope", nil)
	if head.Code != http.StatusNotFound || head.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d body bytes", head.Code, head.Body.Len())
	}
}

func TestSiteWithoutA404PageUsesPlainText(t *testing.T) {
	t.Parallel()
	files := siteFiles()
	delete(files, "404.html")
	h := newHandler(t, files, func(c *static.Config) { c.Site, c.APIURL = true, "" })
	rec := do(t, h, http.MethodGet, "/nope", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not found") {
		t.Errorf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestSiteContentSecurityPolicy(t *testing.T) {
	t.Parallel()
	h := newSite(t)
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self' 'wasm-unsafe-eval' " + hashOf("window.__NUXT__={};") + ";",
		"style-src 'self' " + hashOf("body{margin:0}") + ";",
		"style-src-attr 'unsafe-hashes' " + hashOf("") + " " + hashOf("width:10px") + " " + hashOf("fill:red") + ";",
		"img-src 'self' data:;",
		"connect-src 'self';",
		"frame-ancestors 'self';",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy %q lacks %q", csp, want)
		}
	}
	// A repeated style value gets one hash.
	if n := strings.Count(csp, hashOf("width:10px")); n != 1 {
		t.Errorf("the hash of a repeated style appears %d times", n)
	}
	// wasm-unsafe-eval is the one source with eval in its name: WebAssembly only.
	for _, bad := range []string{"unsafe-inline", "'unsafe-eval'", "avatars.githubusercontent.com"} {
		if strings.Contains(csp, bad) {
			t.Errorf("policy %q contains %q", csp, bad)
		}
	}
	// A page without a style attribute allows the empty style only.
	plain := do(t, h, http.MethodGet, "/guides/start", nil).Header().Get("Content-Security-Policy")
	if want := "style-src-attr 'unsafe-hashes' " + hashOf("") + ";"; !strings.Contains(plain, want) {
		t.Errorf("policy %q lacks %q", plain, want)
	}
}

func TestSiteContentSecurityPolicyWithAnAPI(t *testing.T) {
	t.Parallel()
	h := newHandler(t, siteFiles(), func(c *static.Config) { c.Site = true })
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	if want := "connect-src 'self' https://api.example.com wss://api.example.com;"; !strings.Contains(csp, want) {
		t.Errorf("policy %q lacks %q", csp, want)
	}
}

func TestAppModeIgnoresStyleAttributes(t *testing.T) {
	t.Parallel()
	files := map[string]string{"index.html": siteStyled}
	h := newHandler(t, files, nil)
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "style-src-attr") || strings.Contains(csp, "unsafe-hashes") || strings.Contains(csp, "frame-ancestors 'self'") || strings.Contains(csp, "wasm-unsafe-eval") {
		t.Errorf("the mode app has %q", csp)
	}
}

func TestStyleAttributeWithACarriageReturnIsHashedLikeABrowserReadsIt(t *testing.T) {
	t.Parallel()
	files := map[string]string{"index.html": "<html><body><p style=\"width:1px;\r\nheight:2px\">a</p></body></html>"}
	h := newHandler(t, files, func(c *static.Config) { c.Site = true })
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	if want := hashOf("width:1px;\nheight:2px"); !strings.Contains(csp, want) {
		t.Errorf("policy %q lacks %q", csp, want)
	}
}

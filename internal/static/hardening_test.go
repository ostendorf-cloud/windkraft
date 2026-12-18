// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

func TestPublicURLTakesTheSamePathsAsTheAPI(t *testing.T) {
	t.Parallel()
	for path, ok := range map[string]bool{
		"":                true,
		"/app":            true,
		"/app/":           true,
		"/apps/windkraft": true,
		"/a-b.c_d~e":      true,
		"/9lives":         true,
		"/.hidden":        false,
		"/a/.b":           false,
		"/-x":             false,
		"/a b":            false,
		"/a;b":            false,
		"/$x":             false,
		"/{x}":            false,
		"/`x":             false,
		"/a//b":           false,
		"/a/../b":         false,
		"/%2e%2e":         false,
	} {
		_, err := static.Load(lookupFrom(map[string]string{
			"WINDKRAFT_APP_MODE":       "site",
			"WINDKRAFT_APP_PUBLIC_URL": "https://example.com" + path,
		}))
		if (err == nil) != ok {
			t.Errorf("path %q: error = %v, want accepted = %t", path, err, ok)
		}
	}
}

func TestLinksRefuseCharactersThatAreCodeInSomeContext(t *testing.T) {
	t.Parallel()
	for _, char := range []string{"`", "$", "{", "}"} {
		for _, name := range []string{"IMPRINT_URL", "PRIVACY_URL", "REPOSITORY_URL"} {
			_, err := static.Load(lookupFrom(map[string]string{
				"WINDKRAFT_APP_MODE":    "site",
				"WINDKRAFT_APP_" + name: "https://example.com/a" + char + "b",
			}))
			if err == nil || !strings.Contains(err.Error(), "WINDKRAFT_APP_"+name) {
				t.Errorf("%s with %q: error = %v", name, char, err)
			}
		}
	}
}

func TestACompressedCopyOfAChangedFileIsNotServed(t *testing.T) {
	t.Parallel()
	files := tokenFiles()
	// The build wrote the copies before the settings changed the files, so they hold placeholders.
	files["_nuxt/favicon.js.br"] = "BROTLI " + baseToken
	files["_nuxt/favicon.js.gz"] = "GZIP " + baseToken
	files["sitemap.xml.gz"] = "GZIP " + originToken
	// A file without a placeholder keeps its copy.
	files["_nuxt/entry.js.br"] = "BROTLI OK"
	h := newHandler(t, files, underPath("https://example.com/app", "https://example.com", "/app"))
	for _, target := range []string{"/app/_nuxt/favicon.js.br", "/app/_nuxt/favicon.js.gz", "/app/sitemap.xml.gz"} {
		rec := do(t, h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "__wk_") {
			t.Errorf("%s: status %d, body %q, want 404 without a placeholder", target, rec.Code, rec.Body.String())
		}
	}
	if rec := do(t, h, http.MethodGet, "/app/_nuxt/entry.js.br", nil); rec.Code != http.StatusOK {
		t.Errorf("a copy of a file that did not change: status %d, want 200", rec.Code)
	}
}

func TestABareBasePathAtTheRootIsASlash(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"index.html": `<!DOCTYPE html><html><body><a href="` + baseToken + `">home</a><a href="` + baseToken + `/x">x</a>` +
			`<a href="` + originToken + baseToken + `">site</a><a href="` + originToken + baseToken + `/y">y</a></body></html>`,
	}
	root := newHandler(t, files, underPath("https://example.com", "https://example.com", ""))
	got, _ := body(t, root, "/")
	for _, want := range []string{`<a href="/">home</a>`, `<a href="/x">x</a>`, `<a href="https://example.com">site</a>`, `<a href="https://example.com/y">y</a>`} {
		if !strings.Contains(got, want) {
			t.Errorf("at the root: %q lacks %q", got, want)
		}
	}
	below := newHandler(t, files, underPath("https://example.com/app", "https://example.com", "/app"))
	got, _ = body(t, below, "/app/")
	for _, want := range []string{`<a href="/app">home</a>`, `<a href="/app/x">x</a>`, `<a href="https://example.com/app">site</a>`, `<a href="https://example.com/app/y">y</a>`} {
		if !strings.Contains(got, want) {
			t.Errorf("below /app: %q lacks %q", got, want)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

func TestLoadReadsTheLinks(t *testing.T) {
	t.Parallel()
	got, err := static.Load(lookupFrom(map[string]string{
		"WINDKRAFT_APP_MODE":           "site",
		"WINDKRAFT_APP_IMPRINT_URL":    "HTTPS://Example.com/imprint?lang=en",
		"WINDKRAFT_APP_PRIVACY_URL":    "https://example.com/privacy",
		"WINDKRAFT_APP_REPOSITORY_URL": "https://github.com/example/repo/",
		"WINDKRAFT_APP_DOCS_URL":       "https://docs.example.com",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.ImprintURL != "https://example.com/imprint?lang=en" || got.PrivacyURL != "https://example.com/privacy" {
		t.Errorf("legal links = %q, %q", got.ImprintURL, got.PrivacyURL)
	}
	if got.RepositoryURL != "https://github.com/example/repo/" {
		t.Errorf("repository = %q", got.RepositoryURL)
	}
}

func TestLoadLeavesEmptyLinksEmpty(t *testing.T) {
	t.Parallel()
	got, err := static.Load(lookupFrom(map[string]string{
		"WINDKRAFT_APP_API_URL":     "https://a.example.com",
		"WINDKRAFT_APP_IMPRINT_URL": "  ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.ImprintURL != "" || got.PrivacyURL != "" || got.RepositoryURL != "" {
		t.Errorf("links are not empty: %+v", got)
	}
}

func TestLoadRefusesABadLink(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"IMPRINT_URL", "PRIVACY_URL", "REPOSITORY_URL"} {
		for _, value := range []string{
			"example.com/imprint",
			"javascript:alert(1)",
			"ftp://example.com/x",
			"https://user:pw@example.com/x",
			"https://example.com/x#top",
			"https://example.com/a b",
			"https://example.com/\"onmouseover",
			"//example.com/x",
		} {
			_, err := static.Load(lookupFrom(map[string]string{
				"WINDKRAFT_APP_API_URL": "https://a.example.com",
				"WINDKRAFT_APP_" + name: value,
			}))
			if err == nil || !strings.Contains(err.Error(), "WINDKRAFT_APP_"+name) {
				t.Errorf("%s=%q: error = %v", name, value, err)
			}
		}
	}
}

func settingsOf(t *testing.T, h http.Handler, target string) map[string]string {
	t.Helper()
	rec := do(t, h, http.MethodGet, target, nil)
	if rec.Code != 200 {
		t.Fatalf("%s: status = %d", target, rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("%s: Cache-Control = %q", target, got)
	}
	if rec.Header().Get("ETag") == "" {
		t.Errorf("%s: no ETag", target)
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v", target, err)
	}
	return out
}

func TestAppConfigCarriesTheLegalLinks(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), func(c *static.Config) {
		c.ImprintURL = "https://example.com/imprint"
		c.PrivacyURL = "https://example.com/privacy"
		c.RepositoryURL = "https://github.com/example/repo"
	})
	got := settingsOf(t, h, "/config.json")
	want := map[string]string{
		"api_url":     apiURL,
		"imprint_url": "https://example.com/imprint",
		"privacy_url": "https://example.com/privacy",
	}
	if len(got) != len(want) {
		t.Fatalf("settings = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestAppConfigWithoutLinksHasNoKeys(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	got := settingsOf(t, h, "/config.json")
	if len(got) != 1 || got["api_url"] != apiURL {
		t.Errorf("settings = %v", got)
	}
}

func TestSiteConfigIsGenerated(t *testing.T) {
	t.Parallel()
	h := newHandler(t, siteFiles(), func(c *static.Config) {
		c.Site = true
		c.APIURL = ""
		c.DocsURL = "https://docs.example.com"
		c.RepositoryURL = "https://github.com/example/repo"
		c.ImprintURL = "https://example.com/imprint"
		c.PrivacyURL = "https://example.com/privacy"
	})
	got := settingsOf(t, h, "/site-config.json")
	want := map[string]string{
		"docs_url":       "https://docs.example.com",
		"repository_url": "https://github.com/example/repo",
		"imprint_url":    "https://example.com/imprint",
		"privacy_url":    "https://example.com/privacy",
	}
	if len(got) != len(want) {
		t.Fatalf("settings = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestSiteConfigWithoutSettingsIsAnEmptyObject(t *testing.T) {
	t.Parallel()
	h := newSite(t)
	if got := settingsOf(t, h, "/site-config.json"); len(got) != 0 {
		t.Errorf("settings = %v", got)
	}
}

func TestSiteConfigAnswersConditionalRequests(t *testing.T) {
	t.Parallel()
	h := newSite(t)
	first := do(t, h, http.MethodGet, "/site-config.json", nil)
	again := do(t, h, http.MethodGet, "/site-config.json", map[string]string{"If-None-Match": first.Header().Get("ETag")})
	if again.Code != http.StatusNotModified {
		t.Errorf("status = %d, want 304", again.Code)
	}
}

func TestAppDoesNotServeTheSiteConfig(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	if rec := do(t, h, http.MethodGet, "/site-config.json", nil); rec.Code == 200 && strings.Contains(rec.Body.String(), "imprint") {
		t.Errorf("the app mode served %q", rec.Body.String())
	}
}

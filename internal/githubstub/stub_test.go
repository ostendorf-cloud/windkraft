// SPDX-License-Identifier: Elastic-2.0

package githubstub_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
)

const callback = "http://localhost:8080/v1/auth/github/callback"

// authorize returns the status code and the Location header of the answer.
func authorize(t *testing.T, configured, requested string) (int, string) {
	t.Helper()
	stub := githubstub.New(githubstub.Config{ClientID: "id", ClientSecret: "secret", RedirectURI: configured})
	srv := httptest.NewServer(stub.Handler())
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	q := url.Values{"client_id": {"id"}, "redirect_uri": {requested}, "state": {"s"}}
	resp, err := client.Get(srv.URL + "/login/oauth/authorize?" + q.Encode()) //nolint:noctx // A test against a local server.
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

func TestAuthorizeRedirectsToTheConfiguredURI(t *testing.T) {
	t.Parallel()
	status, location := authorize(t, callback, callback)
	if status != http.StatusFound {
		t.Fatalf("status = %d, want %d", status, http.StatusFound)
	}
	loc, err := url.Parse(location)
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if got := loc.Scheme + "://" + loc.Host + loc.Path; got != callback {
		t.Errorf("redirect to %q, want %q", got, callback)
	}
	if loc.Query().Get("code") == "" || loc.Query().Get("state") != "s" {
		t.Errorf("location %q lacks the code or the state", loc)
	}
}

func TestAuthorizeRefusesOtherURIs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		configured string
		requested  string
	}{
		{"another URI", callback, "https://example.com/cb"},
		{"nothing configured", "", "https://example.com/cb"},
		{"nothing configured, nothing requested", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			status, location := authorize(t, tt.configured, tt.requested)
			if status < 400 || location != "" {
				t.Errorf("status = %d, location = %q, want an error without a redirect", status, location)
			}
		})
	}
}

func TestCommentsOfTheAppAreListed(t *testing.T) {
	t.Parallel()
	stub := githubstub.New(githubstub.Config{ClientID: "id", ClientSecret: "secret", RedirectURI: callback})
	srv := httptest.NewServer(stub.Handler())
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/stub/comments") //nolint:noctx // A test against a local server.
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Errorf("answer = %d %q, want 200 and an empty list", resp.StatusCode, body)
	}
}

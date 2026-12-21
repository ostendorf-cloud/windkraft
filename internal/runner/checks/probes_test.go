// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/condition"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

const goodDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// ghFake answers every call of gh with one output and records the arguments.
func ghFake(out checks.Output, calls *[][]string) checks.Exec {
	return func(_ context.Context, name string, args ...string) (checks.Output, error) {
		if calls != nil {
			*calls = append(*calls, append([]string{name}, args...))
		}
		return out, nil
	}
}

func TestProbePullRequestMerged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		out  checks.Output
		ok   bool
		want string
	}{
		{"merged", checks.Output{Stdout: `{"state":"MERGED"}`}, true, "merged"},
		{"open", checks.Output{Stdout: `{"state":"OPEN"}`}, false, "OPEN"},
		{"closed", checks.Output{Stdout: `{"state":"CLOSED"}`}, false, "CLOSED"},
		{"gh fails", checks.Output{ExitCode: 1, Stderr: "GraphQL: Could not resolve to a PullRequest\nmore"}, false, "Could not resolve"},
		{"garbage", checks.Output{Stdout: "not json"}, false, "cannot read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls [][]string
			p := &checks.Prober{Exec: ghFake(tt.out, &calls)}
			res := p.Probe(t.Context(), checks.Probe{Kind: condition.PullRequestMerged, Target: "https://github.com/o/r/pull/7"})
			if res.OK != tt.ok || !strings.Contains(res.Detail, tt.want) {
				t.Fatalf("Probe = %+v, want ok %v and %q", res, tt.ok, tt.want)
			}
			if got := strings.Join(calls[0], " "); got != "gh pr view https://github.com/o/r/pull/7 --json state" {
				t.Fatalf("gh was called as %q", got)
			}
		})
	}
}

func TestProbeRefusesATargetBeforeAnythingRuns(t *testing.T) {
	t.Parallel()
	p := &checks.Prober{Exec: func(context.Context, string, ...string) (checks.Output, error) {
		t.Error("a program ran for a refused target")
		return checks.Output{}, nil
	}}
	for _, in := range []checks.Probe{
		{Kind: condition.PullRequestMerged, Target: "--help"},
		{Kind: condition.PullRequestMerged, Target: "https://evil.example/o/r/pull/1"},
		{Kind: condition.ReleasePublished, Target: "https://github.com/o/r", Expect: "../../x"},
		{Kind: condition.HTTPVersion, Target: "file:///etc/passwd", Expect: "x"},
		{Kind: condition.HTTPVersion, Target: "http://127.0.0.1:1/"},
		{Kind: "reachable", Target: "https://x"},
	} {
		if res := p.Probe(t.Context(), in); res.OK || !strings.HasPrefix(res.Detail, "refused") {
			t.Errorf("Probe(%+v) = %+v, want refused", in, res)
		}
	}
}

func TestProbeReleasePublished(t *testing.T) {
	t.Parallel()
	var calls [][]string
	p := &checks.Prober{Exec: ghFake(checks.Output{}, &calls)}
	res := p.Probe(t.Context(), checks.Probe{Kind: condition.ReleasePublished, Target: "https://github.com/o/r", Expect: "v1.2.3"})
	if !res.OK {
		t.Fatalf("Probe = %+v, want ok", res)
	}
	if got := strings.Join(calls[0], " "); got != "gh api repos/o/r/git/ref/tags/v1.2.3" {
		t.Fatalf("gh was called as %q", got)
	}

	missing := &checks.Prober{Exec: ghFake(checks.Output{ExitCode: 1, Stderr: "gh: Not Found (HTTP 404)"}, nil)}
	res = missing.Probe(t.Context(), checks.Probe{Kind: condition.ReleasePublished, Target: "https://github.com/o/r", Expect: "v1.2.3"})
	if res.OK || !strings.Contains(res.Detail, "does not exist yet") {
		t.Fatalf("a 404 is not yet satisfied, got %+v", res)
	}

	broken := &checks.Prober{Exec: ghFake(checks.Output{ExitCode: 4, Stderr: "gh: authentication required"}, nil)}
	res = broken.Probe(t.Context(), checks.Probe{Kind: condition.ReleasePublished, Target: "https://github.com/o/r", Expect: "v1.2.3"})
	if res.OK || strings.Contains(res.Detail, "does not exist yet") {
		t.Fatalf("an error of gh is no 404, got %+v", res)
	}
}

// registry is a fake OCI registry that asks for an anonymous token.
func registry(t *testing.T, digest string, challenge bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") != "repository:o/r:pull" || r.URL.Query().Get("service") != "registry.test" {
			http.Error(w, "bad scope", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"token":"abc"}`))
	})
	mux.HandleFunc("/v2/o/r/manifests/", func(w http.ResponseWriter, r *http.Request) {
		if challenge && r.Header.Get("Authorization") != "Bearer abc" {
			w.Header().Set("Www-Authenticate", `Bearer realm="`+base+`/token",service="registry.test",scope="repository:o/r:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/missing") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodHead {
			t.Errorf("the manifest was asked with %s, not HEAD", r.Method)
		}
		w.Header().Set("Docker-Content-Digest", digest)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	base = srv.URL
	t.Cleanup(srv.Close)
	return srv
}

func TestProbeImagePublished(t *testing.T) {
	t.Parallel()
	other := "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	tests := []struct {
		name      string
		challenge bool
		tag       string
		expect    string
		ok        bool
		want      string
	}{
		{"exists", false, "1.0", "", true, "exists"},
		{"exists behind a token", true, "1.0", "", true, "exists"},
		{"digest matches", true, "1.0", goodDigest, true, "points to the digest"},
		{"digest differs", true, "1.0", other, false, "not to"},
		{"tag missing", true, "missing", "", false, "does not exist yet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := registry(t, goodDigest, tt.challenge)
			host := strings.TrimPrefix(srv.URL, "http://")
			p := &checks.Prober{RegistryScheme: "http", HTTP: srv.Client()}
			res := p.Probe(t.Context(), checks.Probe{Kind: condition.ImagePublished, Target: host + "/o/r:" + tt.tag, Expect: tt.expect})
			if res.OK != tt.ok || !strings.Contains(res.Detail, tt.want) {
				t.Fatalf("Probe = %+v, want ok %v and %q", res, tt.ok, tt.want)
			}
		})
	}
}

func TestProbeImageNeedsCredentials(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Www-Authenticate", `Basic realm="registry"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	p := &checks.Prober{RegistryScheme: "http", HTTP: srv.Client()}
	res := p.Probe(t.Context(), checks.Probe{Kind: condition.ImagePublished, Target: strings.TrimPrefix(srv.URL, "http://") + "/o/r:1"})
	if res.OK || !strings.Contains(res.Detail, "credentials") {
		t.Fatalf("Probe = %+v, want a clear detail about credentials", res)
	}
}

func TestProbeHTTPVersion(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/plain", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("windkraft 1.2.3 ready\n")) })
	mux.HandleFunc("/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"build":{"version":"1.2.3","number":42},"list":[{"v":"x"}]}`))
	})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "nope", http.StatusServiceUnavailable) })
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", checks.MaxProbeBody)))
		_, _ = w.Write([]byte("1.2.3"))
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://other.invalid/version", http.StatusFound)
	})
	mux.HandleFunc("/same", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/plain", http.StatusFound) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p := &checks.Prober{HTTP: srv.Client()}

	tests := []struct {
		name, path, expect, field string
		ok                        bool
		want                      string
	}{
		{"body holds the value", "/plain", "1.2.3", "", true, "holds"},
		{"body lacks the value", "/plain", "2.0.0", "", false, "does not hold"},
		{"json field equals", "/json", "1.2.3", "build.version", true, "is 1.2.3"},
		{"json number equals", "/json", "42", "build.number", true, "is 42"},
		{"json array index", "/json", "x", "list.0.v", true, "is x"},
		{"json field differs", "/json", "9.9.9", "build.version", false, "is 1.2.3, not 9.9.9"},
		{"json field missing", "/json", "1", "build.nope", false, "missing"},
		{"not json", "/plain", "1", "build.version", false, "not JSON"},
		{"not 200", "/gone", "1.2.3", "", false, "503"},
		{"body over 1 MiB", "/big", "1.2.3", "", false, "larger than 1 MiB"},
		{"redirect to another host", "/away", "1.2.3", "", false, "another host"},
		{"redirect on the same host", "/same", "1.2.3", "", true, "holds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := p.Probe(t.Context(), checks.Probe{Kind: condition.HTTPVersion, Target: srv.URL + tt.path, Expect: tt.expect, JSONField: tt.field})
			if res.OK != tt.ok || !strings.Contains(res.Detail, tt.want) {
				t.Fatalf("Probe = %+v, want ok %v and %q", res, tt.ok, tt.want)
			}
		})
	}
}

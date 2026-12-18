// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

const apiURL = "https://api.example.com"

const pageWithScripts = `<!DOCTYPE html><html><head>
<script type="importmap">{"imports":{"#entry":"/_nuxt/entry.js"}}</script>
<script src="/_nuxt/entry.js" type="module"></script>
<script>window.__NUXT__={config:{a:"<b>"}};</script>
</head><body><div id="__nuxt"></div></body></html>`

const pageWithoutScripts = `<!DOCTYPE html><html><head><link rel="stylesheet" href="/_nuxt/a.css"></head><body></body></html>`

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// largeJS is long enough to be worth compressing.
var largeJS = strings.Repeat("export const answer = 42;\n", 100)

// newDir writes a sample build into a temporary directory.
func newDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sampleFiles() map[string]string {
	return map[string]string{
		"index.html":               pageWithScripts,
		"plain/index.html":         pageWithoutScripts,
		"config.json":              `{"api_url":"http://from-the-directory"}`,
		"_nuxt/entry.js":           largeJS,
		"_nuxt/tiny.js":            "x",
		"_nuxt/builds/latest.json": `{"id":"1"}`,
		"_nuxt/a.css":              strings.Repeat("a{color:red}\n", 50),
		"favicon.ico":              "icon",
		"robots.txt":               "User-agent: *",
		"packed.js":                "plain",
		"packed.js.gz":             "gzipdata",
		"packed.js.br":             "brdata",
		".env":                     "SECRET=1",
		".git/config":              "secret",
	}
}

func newHandler(t *testing.T, files map[string]string, mutate func(*static.Config)) http.Handler {
	t.Helper()
	dir := newDir(t, files)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	cfg := static.Config{ListenAddr: ":3000", Dir: dir, APIURL: apiURL}
	if mutate != nil {
		mutate(&cfg)
	}
	app, err := static.NewApp(root.FS(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return static.Handler(app, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), static.NewMetrics())
}

func do(t *testing.T, h http.Handler, method, target string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://app.example.com"+target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestFallbackAndNotFound(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	tests := []struct {
		name   string
		target string
		status int
		body   string // a part the body must contain
	}{
		{"root", "/", 200, "__nuxt"},
		{"explicit index", "/index.html", 200, "__nuxt"},
		{"route of the app", "/en-US/login", 200, "__nuxt"},
		{"deep route", "/de-DE/tasks/123/steps", 200, "__nuxt"},
		{"directory with an index", "/plain", 200, "a.css"},
		{"missing file with extension", "/en-US/missing.js", 404, "not found"},
		{"missing file in the build directory", "/_nuxt/gone.css", 404, "not found"},
		{"existing file", "/robots.txt", 200, "User-agent"},
		{"dot file", "/.env", 404, "not found"},
		{"dot directory", "/.git/config", 404, "not found"},
		{"dot segment in the middle", "/a/.hidden/b", 404, "not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, tc.target, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("body %q does not contain %q", rec.Body.String(), tc.body)
			}
		})
	}
}

func TestTraversalIsRefused(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := sampleFiles()
	files["real.txt"] = "REAL"
	dir := newDir(t, files)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	// A symbolic link that leaves the root must not be followed.
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatalf("create the symbolic link: %v", err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "linkdir")); err != nil {
		t.Fatalf("create the symbolic link to a directory: %v", err)
	}
	cfg := static.Config{APIURL: apiURL}
	app, err := static.NewApp(root.FS(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := static.Handler(app, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), nil)

	tests := []struct {
		name   string
		target string
		body   string
	}{
		{"dot dot", "/../outside.txt", ""},
		{"many dot dot", "/../../../../etc/passwd", ""},
		{"encoded dot dot", "/%2e%2e/%2e%2e/etc/passwd", ""},
		{"encoded slash", "/..%2f..%2fetc/passwd", ""},
		{"double encoded", "/%252e%252e/etc/passwd", ""},
		{"backslash", "/..%5c..%5cetc%5cpasswd", ""},
		{"nul byte", "/real.txt%00.png", ""},
		{"dot dot behind a directory", "/_nuxt/../real.txt", "REAL"},
		{"symbolic link out of the root", "/link.txt", ""},
		{"file behind a symbolic link to a directory", "/linkdir/outside.txt", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, tc.target, nil)
			if strings.Contains(rec.Body.String(), "OUTSIDE") || strings.Contains(rec.Body.String(), "root:") {
				t.Fatalf("served a file outside the root: %q", rec.Body.String())
			}
			if tc.body != "" {
				if rec.Code != 200 || rec.Body.String() != tc.body {
					t.Fatalf("got %d %q, want 200 %q", rec.Code, rec.Body.String(), tc.body)
				}
				return
			}
			// A path with an extension is refused. A path without one is a
			// route of the app, which gets the index and no file.
			if rec.Code != 404 && !strings.Contains(rec.Body.String(), "__nuxt") {
				t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCacheHeaders(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	const immutable = "public, max-age=31536000, immutable"
	tests := []struct {
		target string
		want   string
	}{
		{"/_nuxt/entry.js", immutable},
		{"/_nuxt/a.css", immutable},
		{"/_nuxt/builds/latest.json", "no-cache"},
		{"/", "no-cache"},
		{"/index.html", "no-cache"},
		{"/en-US/login", "no-cache"},
		{"/favicon.ico", "no-cache"},
		{"/config.json", "no-cache"},
		{"/missing.js", "no-store"},
	}
	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, tc.target, nil)
			if got := rec.Header().Get("Cache-Control"); got != tc.want {
				t.Errorf("Cache-Control = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRevalidation(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	for _, target := range []string{"/_nuxt/entry.js", "/index.html", "/config.json"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			first := do(t, h, http.MethodGet, target, nil)
			etag := first.Header().Get("ETag")
			if etag == "" {
				t.Fatal("no ETag")
			}
			second := do(t, h, http.MethodGet, target, map[string]string{"If-None-Match": etag})
			if second.Code != http.StatusNotModified {
				t.Fatalf("status = %d, want 304", second.Code)
			}
		})
	}
}

func TestConfigJSONIsGenerated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		api  string
		want string
	}{
		{"plain origin", "https://api.example.com", `{"api_url":"https://api.example.com"}`},
		{"with a port", "http://127.0.0.1:8080", `{"api_url":"http://127.0.0.1:8080"}`},
		{"with a docs address", "https://api.example.com", `{"api_url":"https://api.example.com","docs_url":"https://docs.example.com"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHandler(t, sampleFiles(), func(c *static.Config) {
				c.APIURL = tc.api
				if strings.Contains(tc.want, "docs_url") {
					c.DocsURL = "https://docs.example.com"
				}
			})
			rec := do(t, h, http.MethodGet, "/config.json", nil)
			if rec.Code != 200 {
				t.Fatalf("status = %d", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
		})
	}
}

func TestTheAppIsNotIndexedAndASiteIs(t *testing.T) {
	t.Parallel()
	app := newHandler(t, sampleFiles(), nil)
	for _, target := range []string{"/en-US/login", "/_nuxt/entry.js", "/config.json", "/nope.js", "/healthz"} {
		if got := do(t, app, http.MethodGet, target, nil).Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Errorf("app %s: X-Robots-Tag = %q", target, got)
		}
	}
	site := newSite(t)
	for _, target := range []string{"/", "/nope"} {
		if got := do(t, site, http.MethodGet, target, nil).Header().Get("X-Robots-Tag"); got != "" {
			t.Errorf("site %s: X-Robots-Tag = %q, want none", target, got)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		method string
		target string
		proxy  bool
		status int
		hsts   bool
	}{
		{"page", http.MethodGet, "/en-US/login", false, 200, false},
		{"asset", http.MethodGet, "/_nuxt/entry.js", false, 200, false},
		{"config", http.MethodGet, "/config.json", false, 200, false},
		{"health", http.MethodGet, "/healthz", false, 200, false},
		{"not found", http.MethodGet, "/nope.js", false, 404, false},
		{"method refused", http.MethodPost, "/", false, 405, false},
		{"behind a TLS proxy", http.MethodGet, "/", true, 200, true},
		{"error behind a TLS proxy", http.MethodGet, "/nope.js", true, 404, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHandler(t, sampleFiles(), func(c *static.Config) { c.BehindTLSProxy = tc.proxy })
			rec := do(t, h, tc.method, tc.target, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			want := map[string]string{
				"X-Content-Type-Options":     "nosniff",
				"Referrer-Policy":            "same-origin",
				"Cross-Origin-Opener-Policy": "same-origin",
			}
			for k, v := range want {
				if got := rec.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
			if rec.Header().Get("Content-Security-Policy") == "" {
				t.Error("no Content-Security-Policy")
			}
			if rec.Header().Get("X-Request-ID") == "" {
				t.Error("no X-Request-ID")
			}
			if got := rec.Header().Get("Strict-Transport-Security") != ""; got != tc.hsts {
				t.Errorf("Strict-Transport-Security present = %t, want %t", got, tc.hsts)
			}
		})
	}
}

func TestHSTSOverTLS(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	req := httptest.NewRequest(http.MethodGet, "https://app.example.com/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Error("no Strict-Transport-Security for a request over TLS")
	}
}

func TestContentSecurityPolicy(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)

	importmap := `{"imports":{"#entry":"/_nuxt/entry.js"}}`
	config := `window.__NUXT__={config:{a:"<b>"}};`

	tests := []struct {
		name    string
		target  string
		want    []string
		notWant []string
	}{
		{
			name:   "two inline scripts",
			target: "/en-US/login",
			want: []string{
				"script-src 'self' " + hashOf(importmap) + " " + hashOf(config) + ";",
				"worker-src 'self'; manifest-src 'self'",
				"default-src 'self'",
				"connect-src 'self' https://api.example.com wss://api.example.com;",
				"img-src 'self' data: https://avatars.githubusercontent.com;",
				"style-src 'self';",
				"frame-ancestors 'none'",
				"base-uri 'self'",
				"form-action 'self'",
			},
			notWant: []string{"unsafe-inline", "unsafe-eval"},
		},
		{
			name:    "no inline script",
			target:  "/plain",
			want:    []string{"script-src 'self';"},
			notWant: []string{"sha256", "unsafe-inline", "unsafe-eval"},
		},
		{
			name:    "an asset has the base policy",
			target:  "/_nuxt/entry.js",
			want:    []string{"script-src 'self';", "frame-ancestors 'none'"},
			notWant: []string{"sha256", "unsafe-inline", "unsafe-eval"},
		},
		{
			name:    "an error has the base policy",
			target:  "/gone.js",
			want:    []string{"script-src 'self';"},
			notWant: []string{"sha256"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			csp := do(t, h, http.MethodGet, tc.target, nil).Header().Get("Content-Security-Policy")
			for _, w := range tc.want {
				if !strings.Contains(csp, w) {
					t.Errorf("policy %q does not contain %q", csp, w)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(csp, w) {
					t.Errorf("policy %q contains %q", csp, w)
				}
			}
		})
	}
}

func TestContentSecurityPolicyForPlainHTTPAPI(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), func(c *static.Config) { c.APIURL = "http://127.0.0.1:8080" })
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	if want := "connect-src 'self' http://127.0.0.1:8080 ws://127.0.0.1:8080;"; !strings.Contains(csp, want) {
		t.Errorf("policy %q does not contain %q", csp, want)
	}
}

func TestInlineStylesGetAHash(t *testing.T) {
	t.Parallel()
	const css = "body{margin:0}"
	files := map[string]string{"index.html": `<html><head><style>` + css + `</style></head></html>`}
	h := newHandler(t, files, nil)
	csp := do(t, h, http.MethodGet, "/", nil).Header().Get("Content-Security-Policy")
	if want := "style-src 'self' " + hashOf(css) + ";"; !strings.Contains(csp, want) {
		t.Errorf("policy %q does not contain %q", csp, want)
	}
}

func TestMethods(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	tests := []struct {
		method string
		status int
	}{
		{http.MethodGet, 200},
		{http.MethodHead, 200},
		{http.MethodPost, 405},
		{http.MethodPut, 405},
		{http.MethodDelete, 405},
		{http.MethodPatch, 405},
		{http.MethodOptions, 405},
		{"TRACE", 405},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, tc.method, "/", nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.status == 405 {
				if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
					t.Errorf("Allow = %q", got)
				}
			}
		})
	}
}

func TestHead(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	get := do(t, h, http.MethodGet, "/_nuxt/entry.js", nil)
	head := do(t, h, http.MethodHead, "/_nuxt/entry.js", nil)
	if head.Body.Len() != 0 {
		t.Errorf("HEAD answered a body of %d bytes", head.Body.Len())
	}
	for _, key := range []string{"Content-Type", "Cache-Control", "Content-Length", "ETag", "Content-Security-Policy"} {
		if diff := cmp.Diff(get.Header().Get(key), head.Header().Get(key)); diff != "" {
			t.Errorf("%s differs between GET and HEAD (-get +head):\n%s", key, diff)
		}
	}
}

func TestCompression(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)

	t.Run("gzip on the fly for text", func(t *testing.T) {
		t.Parallel()
		rec := do(t, h, http.MethodGet, "/_nuxt/entry.js", map[string]string{"Accept-Encoding": "gzip, deflate"})
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q", got)
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
			t.Error("no Vary: Accept-Encoding")
		}
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != largeJS {
			t.Error("the decompressed body differs")
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
			t.Errorf("Content-Type = %q", got)
		}
	})

	tests := []struct {
		name   string
		target string
		accept string
		want   string
	}{
		{"no Accept-Encoding", "/_nuxt/entry.js", "", ""},
		{"gzip refused with q=0", "/_nuxt/entry.js", "gzip;q=0", ""},
		{"a file that is too small", "/_nuxt/tiny.js", "gzip", ""},
		{"an image is not compressed", "/favicon.ico", "gzip", ""},
		{"precompressed gzip", "/packed.js", "gzip", "gzip"},
		{"precompressed brotli wins", "/packed.js", "gzip, br", "br"},
		{"brotli only", "/packed.js", "br;q=1.0", "br"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, tc.target, map[string]string{"Accept-Encoding": tc.accept})
			if got := rec.Header().Get("Content-Encoding"); got != tc.want {
				t.Fatalf("Content-Encoding = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("precompressed bytes are sent as they are", func(t *testing.T) {
		t.Parallel()
		rec := do(t, h, http.MethodGet, "/packed.js", map[string]string{"Accept-Encoding": "gzip"})
		if rec.Body.String() != "gzipdata" {
			t.Errorf("body = %q", rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
			t.Errorf("Content-Type = %q", got)
		}
	})

	t.Run("the encoded variant has its own ETag", func(t *testing.T) {
		t.Parallel()
		plain := do(t, h, http.MethodGet, "/_nuxt/entry.js", nil).Header().Get("ETag")
		zipped := do(t, h, http.MethodGet, "/_nuxt/entry.js", map[string]string{"Accept-Encoding": "gzip"}).Header().Get("ETag")
		if plain == zipped {
			t.Errorf("both answers have the ETag %q", plain)
		}
	})
}

func TestNewAppNeedsAnIndex(t *testing.T) {
	t.Parallel()
	dir := newDir(t, map[string]string{"other.html": "x"})
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if _, err := static.NewApp(root.FS(), static.Config{APIURL: apiURL}); err == nil {
		t.Fatal("want an error for a directory without index.html")
	}
}

func TestRequestID(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	tests := []struct {
		name   string
		header string
		keep   bool
	}{
		{"made when missing", "", false},
		{"kept when plausible", "abc-123", true},
		{"replaced when it has bad characters", "a b\"c", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, "/healthz", map[string]string{"X-Request-ID": tc.header})
			got := rec.Header().Get("X-Request-ID")
			if got == "" {
				t.Fatal("no request ID")
			}
			if (got == tc.header) != tc.keep {
				t.Errorf("request ID = %q for %q", got, tc.header)
			}
		})
	}
}

func TestHealthcheckAndShutdown(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := static.NewServer(ln.Addr().String(), h)
	done := make(chan error, 1)
	go func() {
		done <- static.Run(ctx, slog.New(slog.NewJSONHandler(io.Discard, nil)), static.Service{Server: srv, Listener: ln})
	}()

	if err := static.Healthcheck(ctx, ln.Addr().String()); err != nil {
		t.Fatalf("healthcheck: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
	if err := static.Healthcheck(context.Background(), ln.Addr().String()); err == nil {
		t.Error("the healthcheck passed after the shutdown")
	}
}

func TestServerLimits(t *testing.T) {
	t.Parallel()
	srv := static.NewServer(":0", http.NotFoundHandler())
	if srv.MaxHeaderBytes <= 0 || srv.MaxHeaderBytes > 64<<10 {
		t.Errorf("MaxHeaderBytes = %d", srv.MaxHeaderBytes)
	}
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.IdleTimeout == 0 {
		t.Error("a timeout is not set")
	}
	// The write deadline is set per write by the handler, not once per request.
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %s, want 0", srv.WriteTimeout)
	}
}

func TestBodiesAreIdenticalAcrossReads(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	first := do(t, h, http.MethodGet, "/", nil).Body.Bytes()
	second := do(t, h, http.MethodGet, "/en-US/login", nil).Body.Bytes()
	if !bytes.Equal(first, second) {
		t.Error("a route of the app does not serve the index")
	}
}

func TestConfigJSONIsNeverAFile(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	for _, target := range []string{"/config.json", "//config.json", "/./config.json", "/config.json/", "/x/../config.json", "/%2e/config.json"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, http.MethodGet, target, nil)
			if rec.Code != 200 || strings.Contains(rec.Body.String(), "from-the-directory") ||
				!strings.Contains(rec.Body.String(), apiURL) {
				t.Fatalf("got %d %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestDocumentETagComesFromContent(t *testing.T) {
	t.Parallel()
	etagOf := func(content string, mtime time.Time) string {
		dir := newDir(t, map[string]string{"index.html": content})
		if err := os.Chtimes(filepath.Join(dir, "index.html"), mtime, mtime); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		cfg := static.Config{APIURL: apiURL}
		app, err := static.NewApp(root.FS(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		h := static.Handler(app, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), nil)
		rec := do(t, h, http.MethodGet, "/", nil)
		if rec.Header().Get("Last-Modified") != "" {
			t.Error("a document has a Last-Modified header")
		}
		return rec.Header().Get("ETag")
	}
	now := time.Now()
	same := etagOf("<html>a</html>", now)
	if same == "" || same != etagOf("<html>a</html>", now.Add(-time.Hour)) {
		t.Error("the ETag depends on the mtime")
	}
	if same == etagOf("<html>b</html>", now) {
		t.Error("the ETag ignores the content")
	}
}

func TestCarriageReturnInInlineCodeFailsAtStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		html string
	}{
		{"script", "<html><script>var a=1;\r\nvar b=2;</script></html>"},
		{"style", "<html><style>a{}\r\nb{}</style></html>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := newDir(t, map[string]string{"index.html": "<html></html>", "sub/page.html": tc.html})
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			_, err = static.NewApp(root.FS(), static.Config{APIURL: apiURL})
			if err == nil || !strings.Contains(err.Error(), "sub/page.html") || !strings.Contains(err.Error(), "carriage return") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestRangeOnAGzipAnswer(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	full := do(t, h, http.MethodGet, "/_nuxt/entry.js", map[string]string{"Accept-Encoding": "gzip"})
	part := do(t, h, http.MethodGet, "/_nuxt/entry.js", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=2-9"})
	if part.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", part.Code)
	}
	if got := part.Header().Get("Content-Encoding"); got != "gzip" {
		t.Errorf("Content-Encoding = %q", got)
	}
	if diff := cmp.Diff(full.Body.Bytes()[2:10], part.Body.Bytes()); diff != "" {
		t.Errorf("the range is not a slice of the gzip body (-want +got):\n%s", diff)
	}
}

func TestIfNoneMatchAcrossVariants(t *testing.T) {
	t.Parallel()
	h := newHandler(t, sampleFiles(), nil)
	for _, target := range []string{"/_nuxt/entry.js", "/"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			plain := do(t, h, http.MethodGet, target, nil).Header().Get("ETag")
			zipped := do(t, h, http.MethodGet, target, map[string]string{"Accept-Encoding": "gzip"}).Header().Get("ETag")
			tests := []struct {
				name   string
				etag   string
				accept string
				want   int
			}{
				{"plain tag, plain request", plain, "", 304},
				{"gzip tag, gzip request", zipped, "gzip", 304},
				{"plain tag, gzip request", plain, "gzip", 200},
				{"gzip tag, plain request", zipped, "", 200},
			}
			for _, tc := range tests {
				rec := do(t, h, http.MethodGet, target, map[string]string{"If-None-Match": tc.etag, "Accept-Encoding": tc.accept})
				if rec.Code != tc.want {
					t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
				}
			}
		})
	}
}

func TestMetrics(t *testing.T) {
	t.Parallel()
	dir := newDir(t, sampleFiles())
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	cfg := static.Config{APIURL: apiURL}
	app, err := static.NewApp(root.FS(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := static.NewMetrics()
	h := static.Handler(app, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), metrics)
	for _, target := range []string{"/", "/en-US/login", "/_nuxt/entry.js", "/favicon.ico", "/config.json", "/healthz", "/nope.js", "/a/b/c/d/e"} {
		do(t, h, http.MethodGet, target, nil)
	}
	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`windkraft_app_http_requests_total{kind="index",status="200"} 3`,
		`windkraft_app_http_requests_total{kind="asset",status="200"} 2`,
		`windkraft_app_http_requests_total{kind="config",status="200"} 1`,
		`windkraft_app_http_requests_total{kind="health",status="200"} 1`,
		`windkraft_app_http_requests_total{kind="not_found",status="404"} 1`,
		`windkraft_app_http_request_duration_seconds_bucket{kind="index",le="+Inf"} 3`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
}

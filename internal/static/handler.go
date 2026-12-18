// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"

	// hashedPrefix is the directory of the build whose files carry a content
	// hash in their name. buildsPrefix inside it holds files that do not.
	hashedPrefix = "_nuxt/"
	buildsPrefix = "_nuxt/builds/"

	indexName      = "index.html"
	notFoundName   = "404.html"
	configPath     = "/config.json"
	healthPath     = "/healthz"
	minGzipBytes   = 256
	maxGzipBytes   = 8 << 20
	headerEncoding = "Content-Encoding"
)

// contentTypes covers the types a build ships. The system table of types is
// missing in an image without files, so the common ones are listed here.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
	".xml":         "application/xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".avif":        "image/avif",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".wasm":        "application/wasm",
	".md":          "text/markdown; charset=utf-8",
}

// compressible lists the extensions that gzip on the fly helps.
var compressible = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".json": true,
	".map": true, ".webmanifest": true, ".svg": true, ".txt": true, ".xml": true,
	".md": true,
}

// App serves the built app and its generated settings.
type App struct {
	fsys       fs.FS
	overlay    *overlay
	site       bool
	configBody []byte
	configETag string
	baseCSP    string
	documents  map[string]document

	mu   sync.Mutex
	gzip map[string]gzipEntry
}

type gzipEntry struct {
	etag string
	body []byte
}

// NewApp reads the files below fsys once. It writes the settings of cfg into
// the files that hold a placeholder, parses every HTML document for inline code
// and builds its policy, and generates the settings file of the web app. The
// root must hold an index.html. It fails when a placeholder is left in a file.
// In the mode site there is no settings file: the pages carry their settings.
func NewApp(fsys fs.FS, cfg Config) (*App, error) {
	if _, err := fs.Stat(fsys, indexName); err != nil {
		return nil, fmt.Errorf("the app directory needs an %s: %w", indexName, err)
	}
	over, err := substitute(fsys, cfg)
	if err != nil {
		return nil, err
	}
	apiOrigin := ""
	if cfg.APIURL != "" {
		apiOrigin, _ = splitPublicURL(cfg.APIURL)
	}
	policies, err := documentPolicies(over, cfg.Site, apiOrigin)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(settingsOf(cfg))
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", configPath, err)
	}
	body = append(body, '\n')
	sum := sha256.Sum256(body)
	return &App{
		fsys:       over,
		overlay:    over,
		site:       cfg.Site,
		configBody: body,
		configETag: `"` + hex.EncodeToString(sum[:8]) + `"`,
		baseCSP:    policy(cfg.Site, apiOrigin, inlineHashes{}),
		documents:  policies,
		gzip:       map[string]gzipEntry{},
	}, nil
}

// settingsOf lists the settings the web app reads at run time from /config.json.
// An empty value is left out.
func settingsOf(cfg Config) map[string]string {
	settings := map[string]string{"api_url": cfg.APIURL}
	for key, value := range map[string]string{
		"docs_url":    cfg.DocsURL,
		"imprint_url": cfg.ImprintURL,
		"privacy_url": cfg.PrivacyURL,
	} {
		if value != "" {
			settings[key] = value
		}
	}
	return settings
}

// BaseCSP is the policy of every answer that is not an HTML document.
func (a *App) BaseCSP() string { return a.baseCSP }

// ServeHTTP serves a GET or HEAD request. The caller checks the method.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.site && cleanPath(r.URL.Path) == configPath {
		a.serveConfig(w, r)
		return
	}
	name, ok := a.resolve(r.URL.Path)
	if !ok || a.isStaleCompanion(name) {
		a.notFound(w, r)
		return
	}
	if err := a.serveFile(w, r, name); err != nil {
		// The headers of the file do not apply to the error answer.
		h := w.Header()
		for _, key := range []string{"ETag", headerEncoding, "Vary"} {
			h.Del(key)
		}
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", a.baseCSP)
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		loggerFrom(r.Context()).ErrorContext(r.Context(), "serve file", "file", name, "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

// isStaleCompanion reports whether name is the precompressed copy (.br or .gz) of a file that the
// settings changed. The copy still holds the placeholders of the build, so it must not be served,
// also not when somebody asks for it by name.
func (a *App) isStaleCompanion(name string) bool {
	for _, suffix := range []string{".br", ".gz"} {
		if original, found := strings.CutSuffix(name, suffix); found {
			_, changed := a.overlay.files[original]
			return changed
		}
	}
	return false
}

// notFound answers 404. The mode site sends its own 404.html as the body.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	if doc, found := a.documents[notFoundName]; a.site && found {
		if body, err := fs.ReadFile(a.fsys, notFoundName); err == nil {
			h.Set("Content-Type", contentTypes[".html"])
			h.Set("Content-Security-Policy", doc.csp)
			h.Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		}
	}
	http.Error(w, "not found", http.StatusNotFound)
}

func (a *App) serveConfig(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", cacheRevalidate)
	h.Set("ETag", a.configETag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.configBody))
}

// cleanPath returns the path in its normal form with a leading slash.
func cleanPath(urlPath string) string { return path.Clean("/" + urlPath) }

// resolve maps a URL path to the name of the file to serve, below the root.
// In the mode app a path that is no file and has no extension is a route of the
// app and gets the index. In the mode site such a path is not found, and a
// directory without an index.html is not found either. It reports false for a
// path that must not be served.
func (a *App) resolve(urlPath string) (string, bool) {
	if strings.ContainsAny(urlPath, "\x00\\") {
		return "", false
	}
	name := strings.TrimPrefix(cleanPath(urlPath), "/")
	if name == "" {
		return indexName, true
	}
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return "", false
		}
	}
	info, err := fs.Stat(a.fsys, name)
	switch {
	case err == nil && info.IsDir():
		if index := name + "/" + indexName; a.isFile(index) {
			return index, true
		}
		return indexName, !a.site
	case err == nil:
		return name, true
	case path.Ext(name) == "":
		return indexName, !a.site
	default:
		return "", false
	}
}

func (a *App) isFile(name string) bool {
	info, err := fs.Stat(a.fsys, name)
	return err == nil && info.Mode().IsRegular()
}

// cacheControl is long for files with a hash in their name and revalidates
// everything else.
func cacheControl(name string) string {
	if strings.HasPrefix(name, hashedPrefix) && !strings.HasPrefix(name, buildsPrefix) {
		return cacheImmutable
	}
	return cacheRevalidate
}

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, name string) error {
	ext := strings.ToLower(path.Ext(name))
	h := w.Header()
	contentType, ok := contentTypes[ext]
	if !ok {
		contentType = mime.TypeByExtension(ext)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	_, written := a.overlay.files[name]
	if written {
		// The settings changed the content under a name that does not change.
		h.Set("Cache-Control", cacheRevalidate)
	} else {
		h.Set("Cache-Control", cacheControl(name))
	}
	if ext == ".html" {
		if doc, found := a.documents[name]; found {
			h.Set("Content-Security-Policy", doc.csp)
		}
	}
	if compressible[ext] {
		h.Add("Vary", "Accept-Encoding")
	}

	accept := r.Header.Get("Accept-Encoding")
	for _, enc := range []struct{ coding, suffix string }{{"br", ".br"}, {"gzip", ".gz"}} {
		// A file that was written again has no valid companion from the build.
		if written || !acceptsCoding(accept, enc.coding) || !compressible[ext] {
			continue
		}
		served, err := a.serveEncoded(w, r, name, name+enc.suffix, enc.coding)
		if err != nil || served {
			return err
		}
	}

	f, err := a.fsys.Open(name)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fs.ErrNotExist
	}
	etag := a.fileETag(name, info, "")
	modTime := info.ModTime()
	if ext == ".html" {
		// The content hash is the validator of a document, not its mtime.
		modTime = time.Time{}
	}

	if acceptsCoding(accept, "gzip") && compressible[ext] &&
		info.Size() >= minGzipBytes && info.Size() <= maxGzipBytes {
		body, err := a.gzipped(name, etag, f)
		if err != nil {
			return err
		}
		if body != nil {
			h.Set(headerEncoding, "gzip")
			h.Set("ETag", a.fileETag(name, info, "-gzip"))
			http.ServeContent(w, r, name, modTime, bytes.NewReader(body))
			return nil
		}
	}
	h.Set("ETag", etag)
	return serveReader(w, r, name, modTime, f)
}

// serveEncoded serves a file the build compressed ahead of time. It reports
// false when no such file exists.
func (a *App) serveEncoded(w http.ResponseWriter, r *http.Request, name, encodedName, coding string) (bool, error) {
	f, err := a.fsys.Open(encodedName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("open %s: %w", encodedName, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false, nil //nolint:nilerr // A broken companion file falls back to the plain file.
	}
	w.Header().Set(headerEncoding, coding)
	w.Header().Set("ETag", a.fileETag(name, info, "-"+coding))
	modTime := info.ModTime()
	if _, isDocument := a.documents[name]; isDocument {
		modTime = time.Time{}
	}
	return true, serveReader(w, r, name, modTime, f)
}

// gzipped returns the gzip form of a file, from memory when the file did not
// change. It returns nil when the gzip form is not smaller.
func (a *App) gzipped(name, etag string, f io.Reader) ([]byte, error) {
	a.mu.Lock()
	entry, found := a.gzip[name]
	a.mu.Unlock()
	if found && entry.etag == etag {
		if len(entry.body) == 0 {
			return nil, nil
		}
		return entry.body, nil
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("gzip %s: %w", name, err)
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, fmt.Errorf("gzip %s: %w", name, err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("gzip %s: %w", name, err)
	}
	body := buf.Bytes()
	if len(body) >= len(raw) {
		body = []byte{}
	}
	a.mu.Lock()
	a.gzip[name] = gzipEntry{etag: etag, body: body}
	a.mu.Unlock()
	if len(body) == 0 {
		return nil, nil
	}
	return body, nil
}

func serveReader(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, f fs.File) error {
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, modTime, rs)
		return nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	http.ServeContent(w, r, name, modTime, bytes.NewReader(data))
	return nil
}

// fileETag is the validator of a file. A document gets the hash of its
// bytes, any other file its mtime and size.
func (a *App) fileETag(name string, info fs.FileInfo, suffix string) string {
	if doc, ok := a.documents[name]; ok {
		return `"` + doc.etag + suffix + `"`
	}
	if f, ok := a.overlay.files[name]; ok {
		return `"` + f.etag + suffix + `"`
	}
	return fmt.Sprintf(`"%x-%x%s"`, info.ModTime().UnixNano(), info.Size(), suffix)
}

// acceptsCoding reports whether an Accept-Encoding header allows a coding.
func acceptsCoding(header, coding string) bool {
	for part := range strings.SplitSeq(header, ",") {
		token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(token), coding) {
			continue
		}
		params = strings.ReplaceAll(strings.ToLower(params), " ", "")
		if q, found := strings.CutPrefix(params, "q="); found {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v <= 0 {
				return false
			}
		}
		return true
	}
	return false
}

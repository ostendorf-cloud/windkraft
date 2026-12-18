// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// A site is built once, with tokens in place of everything an operator chooses
// when the container starts. The server writes the real values into the files
// when it starts, in memory, before it computes the hashes of the policy and the
// validators of the files. A token is a string that no build writes by chance.
//
//   - BaseToken stands for the base path of the site: "" at the root of a host,
//     "/app" below a path. Nuxt writes it as app.baseURL, with a trailing slash.
//   - A value token has the form of an address: https://__wk_<name>__.invalid.
//     It stands for the value of the setting <name>. The origin of the site is
//     the setting "origin".
//
// An element of an HTML document with an attribute that holds the token of an
// empty setting is removed. A line of a text file with such a token is removed.
// Anywhere else an empty setting becomes an empty string.
//
//nolint:gosec // These are placeholders, not credentials.
const (
	// BaseToken is the placeholder of the base path.
	BaseToken = "/__wk_base__"

	valueTokenPrefix = "https://__wk_"
	valueTokenSuffix = "__.invalid"
	tokenMarker      = "__wk_"
	tokenMarkerEnc   = "%5F%5Fwk"
)

// anyAttribute names the attribute of an element that stays while at least one of
// the settings in its value is set. Any other attribute with a token of an empty
// setting removes the element at once.
const anyAttribute = "data-wk-any"

// ValueToken returns the placeholder of the setting name.
func ValueToken(name string) string { return valueTokenPrefix + name + valueTokenSuffix }

// substitutable lists the extensions of the files that may hold a token.
var substitutable = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".json": true, ".map": true,
	".xml": true, ".txt": true, ".md": true, ".webmanifest": true, ".svg": true,
}

// originWithBase lists the files of the documentation layer that write the
// origin of the site and leave out its base path. The server adds the path.
var originWithBase = map[string]bool{"llms.txt": true, "llms-full.txt": true, "rss.xml": true}

// voidElements have no end tag.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// tokenValues returns the value of every setting that a file may name.
func tokenValues(cfg Config) map[string]string {
	values := map[string]string{
		"origin":         cfg.PublicOrigin,
		"docs_url":       cfg.DocsURL,
		"repository_url": cfg.RepositoryURL,
		"imprint_url":    cfg.ImprintURL,
		"privacy_url":    cfg.PrivacyURL,
		"webapp_url":     cfg.WebAppURL,
		// The path of the web app, when it lives on the host of this site: the
		// landing page keeps crawlers out of it with robots.txt.
		"webapp_path": sameHostPath(cfg.PublicOrigin, cfg.WebAppURL),
		// The sitemap of the documentation, when it is on the host of this site: a
		// robots.txt names only sitemaps of its own host.
		"docs_sitemap": sitemapOf(cfg.PublicOrigin, cfg.DocsURL),
	}
	return values
}

// sameHostPath returns the path of target with a trailing slash when target is
// on the origin and has a path. Otherwise it returns "".
func sameHostPath(origin, target string) string {
	targetOrigin, basePath := splitPublicURL(target)
	if target == "" || targetOrigin != origin || basePath == "" {
		return ""
	}
	return basePath + "/"
}

func sitemapOf(origin, docs string) string {
	docsOrigin, basePath := splitPublicURL(docs)
	if docs == "" || docsOrigin != origin {
		return ""
	}
	return docsOrigin + basePath + "/sitemap_index.xml"
}

// overlay is a file system with some files replaced by their substituted form.
type overlay struct {
	base  fs.FS
	files map[string]*memFile
}

// substituted is one file after substitution.
type memFile struct {
	data    []byte
	modTime time.Time
	etag    string
}

type memHandle struct {
	*bytes.Reader
	name string
	file *memFile
}

func (h *memHandle) Stat() (fs.FileInfo, error) {
	return memInfo{name: path.Base(h.name), file: h.file}, nil
}
func (h *memHandle) Close() error { return nil }

type memInfo struct {
	name string
	file *memFile
}

func (i memInfo) Name() string       { return i.name }
func (i memInfo) Size() int64        { return int64(len(i.file.data)) }
func (i memInfo) Mode() fs.FileMode  { return 0o444 }
func (i memInfo) ModTime() time.Time { return i.file.modTime }
func (i memInfo) IsDir() bool        { return false }
func (i memInfo) Sys() any           { return nil }

// Open implements fs.FS.
func (o *overlay) Open(name string) (fs.File, error) {
	if f, ok := o.files[name]; ok {
		return &memHandle{Reader: bytes.NewReader(f.data), name: name, file: f}, nil
	}
	return o.base.Open(name)
}

// ReadDir implements fs.ReadDirFS. A substituted file keeps its name.
func (o *overlay) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(o.base, name) }

// Stat implements fs.StatFS.
func (o *overlay) Stat(name string) (fs.FileInfo, error) {
	if f, ok := o.files[name]; ok {
		return memInfo{name: path.Base(name), file: f}, nil
	}
	return fs.Stat(o.base, name)
}

// substitute writes the values of cfg into every file below fsys that holds a
// token and returns the resulting file system. It fails when a token is left in
// any file, so a placeholder never reaches a browser or a crawler.
func substitute(fsys fs.FS, cfg Config) (*overlay, error) {
	out := &overlay{base: fsys, files: map[string]*memFile{}}
	values := tokenValues(cfg)
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A link is not followed: the server serves regular files only.
		if !d.Type().IsRegular() || !substitutable[strings.ToLower(path.Ext(name))] {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if !bytes.Contains(data, []byte(tokenMarker)) && !bytes.Contains(data, []byte(BaseToken)) &&
			!bytes.Contains(data, []byte(tokenMarkerEnc)) {
			return nil
		}
		changed, err := substituteFile(name, data, cfg, values)
		if err != nil {
			return err
		}
		if left := leftoverToken(changed); left != "" {
			return fmt.Errorf("%s: the placeholder %q is left after substitution: the build wrote a placeholder that the server does not know", name, left)
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", name, err)
		}
		sum := sha256.Sum256(changed)
		out.files[name] = &memFile{data: changed, modTime: info.ModTime(), etag: hex.EncodeToString(sum[:12])}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("write the settings into the files: %w", err)
	}
	return out, nil
}

// leftoverToken returns the first placeholder found in data, or "".
func leftoverToken(data []byte) string {
	for _, marker := range []string{tokenMarker, tokenMarkerEnc, BaseToken} {
		if i := bytes.Index(data, []byte(marker)); i >= 0 {
			end := min(i+len(marker)+24, len(data))
			return string(data[i:end])
		}
	}
	return ""
}

// substituteFile returns the content of one file with the values written in.
func substituteFile(name string, data []byte, cfg Config, values map[string]string) ([]byte, error) {
	ext := strings.ToLower(path.Ext(name))
	empty := emptyTokens(values)
	switch {
	case ext == ".html" && len(empty) > 0:
		var err error
		if data, err = removeElements(data, empty); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	case ext == ".txt" || ext == ".md":
		data = removeLines(data, empty)
	}
	// A build may write the base path twice: the sitemap module adds it to an address that has it.
	// The slash may be escaped in a payload or in JSON, so the three forms are folded.
	text := string(data)
	for _, slash := range []string{"/", unicodeSlash, `\/`} {
		token := strings.ReplaceAll(BaseToken, "/", slash)
		text = strings.ReplaceAll(text, token+token, token)
	}
	// The pairs that come first win when two match at the same place. An address that is the origin
	// and the bare base path is the origin and the path, at the root of a host just the origin.
	origin := values["origin"]
	if originWithBase[path.Base(name)] && path.Dir(name) == "." {
		origin += cfg.BasePath
	}
	originAndBase := ValueToken("origin") + BaseToken
	pairs := []string{originAndBase, origin + cfg.BasePath}
	pairs = appendEscaped(pairs, originAndBase, origin+cfg.BasePath)
	for key, value := range values {
		if key == "origin" {
			value = origin
		}
		pairs = append(pairs, ValueToken(key), value)
		pairs = appendEscaped(pairs, ValueToken(key), value)
	}
	// A base path followed by a slash is the path and the slash. A bare one is the path, or a slash at
	// the root of a host: an attribute that holds only the base path must not become empty.
	bare := cfg.BasePath
	if bare == "" {
		bare = "/"
	}
	pairs = append(pairs, BaseToken+"/", cfg.BasePath+"/")
	pairs = appendEscaped(pairs, BaseToken+"/", cfg.BasePath+"/")
	pairs = append(pairs, BaseToken, bare)
	pairs = appendEscaped(pairs, BaseToken, bare)
	return []byte(strings.NewReplacer(pairs...).Replace(text)), nil
}

// unicodeSlash is how the payload of Nuxt writes a slash in a string: a backslash and u002F.
const unicodeSlash = "\\" + "u002F"

// appendEscaped adds the pair in the two forms in which a build writes a slash
// inside a string: the payload of Nuxt writes /, JSON may write \/.
func appendEscaped(pairs []string, token, value string) []string {
	for _, escape := range []string{unicodeSlash, `\/`} {
		pairs = append(pairs, strings.ReplaceAll(token, "/", escape), strings.ReplaceAll(value, "/", escape))
	}
	return pairs
}

// emptyTokens lists the tokens of the settings that are empty.
func emptyTokens(values map[string]string) []string {
	var out []string
	for key, value := range values {
		if value == "" && key != "origin" {
			out = append(out, ValueToken(key))
		}
	}
	slices.Sort(out)
	return out
}

func containsAny(s string, tokens []string) bool {
	for _, token := range tokens {
		if strings.Contains(s, token) {
			return true
		}
	}
	return false
}

// removeLines drops every line that holds a token of an empty setting.
func removeLines(data []byte, empty []string) []byte {
	if len(empty) == 0 {
		return data
	}
	lines := strings.SplitAfter(string(data), "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !containsAny(line, empty) {
			kept = append(kept, line)
		}
	}
	return []byte(strings.Join(kept, ""))
}

// removeElements drops every element of an HTML document that has an attribute
// value with a token of an empty setting, together with its content.
func removeElements(data []byte, empty []string) ([]byte, error) {
	if !containsAny(string(data), empty) {
		return data, nil
	}
	var out bytes.Buffer
	z := html.NewTokenizer(bytes.NewReader(data))
	skipping, depth := "", 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("parse html: %w", err)
			}
			return out.Bytes(), nil
		}
		raw := z.Raw()
		if skipping != "" {
			name, _ := z.TagName()
			switch {
			case tt == html.StartTagToken && string(name) == skipping:
				depth++
			case tt == html.EndTagToken && string(name) == skipping:
				depth--
				if depth == 0 {
					skipping = ""
				}
			}
			continue
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		// The raw bytes are only valid until the next call, and TagAttr moves on.
		rawCopy := bytes.Clone(raw)
		name, hasAttr := z.TagName()
		tag := string(name)
		hit := false
		for hasAttr {
			var key, val []byte
			key, val, hasAttr = z.TagAttr()
			if string(key) == anyAttribute {
				// The element stays while one of the settings it names is set.
				fields := strings.Fields(string(val))
				all := len(fields) > 0
				for _, field := range fields {
					all = all && containsAny(field, empty)
				}
				hit = hit || all
			} else if containsAny(string(val), empty) {
				hit = true
			}
		}
		if !hit {
			out.Write(rawCopy)
			continue
		}
		if tt == html.StartTagToken && !voidElements[tag] {
			skipping, depth = tag, 1
		}
	}
}

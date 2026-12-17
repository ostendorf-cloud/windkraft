// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"

	"golang.org/x/net/html"
)

// avatarHost is where GitHub serves the avatar of a user.
const avatarHost = "https://avatars.githubusercontent.com"

// inlineHashes holds the CSP hashes of the inline code of one HTML document.
type inlineHashes struct {
	scripts []string
	styles  []string
	// styleAttrs holds the hashes of the values of style attributes.
	styleAttrs []string
}

// hashSource returns the CSP source of the SHA-256 hash of body.
func hashSource(body []byte) string {
	sum := sha256.Sum256(body)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// hashInline parses an HTML document and returns the SHA-256 CSP source of
// every inline script and inline style, and in the mode site every style
// attribute. A script with a src attribute is external and needs no hash.
func hashInline(doc io.Reader, site bool) (inlineHashes, error) {
	var out inlineHashes
	z := html.NewTokenizer(doc)
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return inlineHashes{}, fmt.Errorf("parse html: %w", err)
			}
			return out, nil
		case html.SelfClosingTagToken:
			if _, _, err := hashAttributes(z, site, &out); err != nil {
				return inlineHashes{}, err
			}
		case html.StartTagToken:
			tag, external, err := hashAttributes(z, site, &out)
			if err != nil {
				return inlineHashes{}, err
			}
			if tag != "script" && tag != "style" {
				continue
			}
			body := readRawText(z)
			if external || len(bytes.TrimSpace(body)) == 0 {
				continue
			}
			if bytes.ContainsRune(body, '\r') {
				// A browser turns a carriage return into a line feed before it
				// hashes the code, so the hash of the raw bytes would not match.
				return inlineHashes{}, fmt.Errorf("an inline %s contains a carriage return: use line feeds only", tag)
			}
			source := hashSource(body)
			if tag == "script" {
				out.scripts = appendUnique(out.scripts, source)
			} else {
				out.styles = appendUnique(out.styles, source)
			}
		}
	}
}

// hashAttributes reads the attributes of the current tag. It adds the hash of
// every style attribute to out, and reports the name of the tag and whether it
// is a script with a src attribute.
func hashAttributes(z *html.Tokenizer, site bool, out *inlineHashes) (tag string, external bool, err error) {
	name, hasAttr := z.TagName()
	tag = string(name)
	for hasAttr {
		var key, val []byte
		key, val, hasAttr = z.TagAttr()
		switch {
		case tag == "script" && string(key) == "src" && len(bytes.TrimSpace(val)) > 0:
			external = true
		case site && string(key) == "style" && len(val) > 0:
			// The tokenizer turns a carriage return into a line feed, as a browser does.
			out.styleAttrs = appendUnique(out.styleAttrs, hashSource(val))
		}
	}
	return tag, external, nil
}

// readRawText returns the raw text between a start tag of a raw text element
// and its end tag. The browser hashes exactly these bytes.
func readRawText(z *html.Tokenizer) []byte {
	var body []byte
	for {
		switch z.Next() {
		case html.TextToken:
			body = append(body, z.Raw()...)
		default:
			return body
		}
	}
}

func appendUnique(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}

// policy builds the Content-Security-Policy for the API origin and the hashes
// of the inline code of one document. It never contains unsafe-inline or
// unsafe-eval. The mode site has no avatars, takes the API origin only when one
// is set, lets the hashes of the style attributes of a document count, allows
// WebAssembly and allows its own pages in a frame.
func policy(site bool, apiOrigin string, h inlineHashes) string {
	connect := []string{"'self'"}
	if apiOrigin != "" {
		connect = append(connect, apiOrigin)
		if ws := websocketOrigin(apiOrigin); ws != "" {
			connect = append(connect, ws)
		}
	}
	images := "img-src 'self' data: " + avatarHost
	if site {
		images = "img-src 'self' data:"
	}
	scriptSources := []string{"'self'"}
	if site {
		// The search of the site runs SQLite as WebAssembly in the browser. The
		// source allows WebAssembly and no eval of text.
		scriptSources = append(scriptSources, "'wasm-unsafe-eval'")
	}
	directives := []string{
		"default-src 'self'",
		"script-src " + strings.Join(append(scriptSources, h.scripts...), " "),
		"style-src " + strings.Join(append([]string{"'self'"}, h.styles...), " "),
	}
	frameAncestors := "frame-ancestors 'none'"
	if site {
		// A hash covers an attribute only together with unsafe-hashes. The empty
		// style is always allowed: a script sets it to clear a style, and it styles nothing.
		attrs := append([]string{"'unsafe-hashes'", hashSource(nil)}, h.styleAttrs...)
		directives = append(directives, "style-src-attr "+strings.Join(attrs, " "))
		// The landing page of the site shows one of its own pages in a frame.
		frameAncestors = "frame-ancestors 'self'"
	}
	directives = append(directives,
		images,
		"connect-src "+strings.Join(connect, " "),
		"font-src 'self'",
		"worker-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		frameAncestors,
		"base-uri 'self'",
		"form-action 'self'",
	)
	return strings.Join(directives, "; ")
}

// websocketOrigin turns http://host into ws://host and https://host into
// wss://host.
func websocketOrigin(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "http":
		return "ws://" + u.Host
	case "https":
		return "wss://" + u.Host
	}
	return ""
}

// document is what the server knows about one HTML file from its bytes.
type document struct {
	csp  string
	etag string
}

// documentPolicies parses every HTML file below the root and returns the
// policy and the content hash of each, keyed by its name in the file system.
func documentPolicies(fsys fs.FS, site bool, apiOrigin string) (map[string]document, error) {
	out := map[string]document{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(path.Ext(name), ".html") {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		hashes, err := hashInline(bytes.NewReader(data), site)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		sum := sha256.Sum256(data)
		out[name] = document{csp: policy(site, apiOrigin, hashes), etag: hex.EncodeToString(sum[:12])}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan the app files: %w", err)
	}
	return out, nil
}

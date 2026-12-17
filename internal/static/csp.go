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
}

// hashInline parses an HTML document and returns the SHA-256 CSP source of
// every inline script and inline style. A script with a src attribute is
// external and needs no hash.
func hashInline(doc io.Reader) (inlineHashes, error) {
	var out inlineHashes
	z := html.NewTokenizer(doc)
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return inlineHashes{}, fmt.Errorf("parse html: %w", err)
			}
			return out, nil
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			if tag != "script" && tag != "style" {
				continue
			}
			external := false
			for hasAttr {
				var key, val []byte
				key, val, hasAttr = z.TagAttr()
				if tag == "script" && string(key) == "src" && len(bytes.TrimSpace(val)) > 0 {
					external = true
				}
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
			sum := sha256.Sum256(body)
			source := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
			if tag == "script" {
				out.scripts = appendUnique(out.scripts, source)
			} else {
				out.styles = appendUnique(out.styles, source)
			}
		}
	}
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
// unsafe-eval.
func policy(apiOrigin string, h inlineHashes) string {
	connect := []string{"'self'", apiOrigin}
	if ws := websocketOrigin(apiOrigin); ws != "" {
		connect = append(connect, ws)
	}
	directives := []string{
		"default-src 'self'",
		"script-src " + strings.Join(append([]string{"'self'"}, h.scripts...), " "),
		"style-src " + strings.Join(append([]string{"'self'"}, h.styles...), " "),
		"img-src 'self' data: " + avatarHost,
		"connect-src " + strings.Join(connect, " "),
		"font-src 'self'",
		"worker-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	}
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
func documentPolicies(fsys fs.FS, apiOrigin string) (map[string]document, error) {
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
		hashes, err := hashInline(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		sum := sha256.Sum256(data)
		out[name] = document{csp: policy(apiOrigin, hashes), etag: hex.EncodeToString(sum[:12])}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan the app files: %w", err)
	}
	return out, nil
}

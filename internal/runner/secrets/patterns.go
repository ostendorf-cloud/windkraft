// SPDX-License-Identifier: Elastic-2.0

package secrets

import (
	"bytes"
	"regexp"
)

// token is the shape of one kind of token. The shapes are tight, so ordinary
// text does not match.
type token struct {
	kind     string
	prefixes []string
	re       *regexp.Regexp
	// max is the longest token of this shape, in bytes.
	max int
	// chars are the bytes a token of this shape is made of.
	chars func(byte) bool
	// exact says that the token has one length: a longer run of its bytes is no token.
	exact bool
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
func isWord(c byte) bool   { return isAlnum(c) || c == '_' }
func isURL64(c byte) bool  { return isWord(c) || c == '-' }
func isDotted(c byte) bool { return isURL64(c) || c == '.' }

func shape(kind, re string, maxLen int, chars func(byte) bool, exact bool, prefixes ...string) token {
	return token{kind: kind, prefixes: prefixes, re: regexp.MustCompile("^(?:" + re + ")"), max: maxLen, chars: chars, exact: exact}
}

var tokens = []token{
	shape("GitHub token", `gh[pour]_[A-Za-z0-9]{36,251}`, 255, isWord, false, "ghp_", "gho_", "ghu_", "ghr_"),
	shape("GitHub token", `ghs_(?:[0-9]+_eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}|[A-Za-z0-9]{36,251})`, 700, isDotted, false, "ghs_"),
	shape("GitHub token", `github_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}`, 93, isWord, false, "github_pat_"),
	shape("windkraft token", `wk[rptoehu]_[A-Za-z0-9_-]{43}`, 47, isURL64, true, "wkr_", "wkp_", "wkt_", "wko_", "wke_", "wkh_", "wku_"),
	shape("Anthropic key", `sk-ant-[a-z]{3,5}[0-9]{2}-[A-Za-z0-9_-]{60,300}`, 320, isURL64, false, "sk-ant-"),
	shape("OpenAI key", `sk-(?:(?:proj|svcacct|admin)-[A-Za-z0-9_-]{80,300}|(?:(?:proj|svcacct|admin)-)?[A-Za-z0-9_-]{20,150}T3BlbkFJ[A-Za-z0-9_-]{20,150}|[A-Za-z0-9]{48})`, 320, isURL64, false, "sk-"),
	shape("Google API key", `AIza[A-Za-z0-9_-]{35}`, 39, isURL64, true, "AIza"),
	shape("Google client secret", `GOCSPX-[A-Za-z0-9_-]{28}`, 35, isURL64, true, "GOCSPX-"),
	shape("GitLab token", `gl(?:pat|dt|rt|ptt)-[A-Za-z0-9_-]{20,64}(?:\.[0-9a-z]{2}\.[0-9a-z]{9})?`, 90, isDotted, false, "glpat-", "gldt-", "glrt-", "glptt-"),
	shape("npm token", `npm_[A-Za-z0-9]{36}`, 40, isWord, true, "npm_"),
	shape("Slack token", `xox[abprs]-[0-9]{8,14}-[A-Za-z0-9-]{20,80}`, 110, isURL64, false, "xoxa-", "xoxb-", "xoxp-", "xoxr-", "xoxs-"),
}

// span is a secret, or the possible start of one, in a buffer.
type span struct {
	start, end int
	match      Match
}

// find returns the secrets of buf and the first position from which the end of
// buf can still become a secret, or change one, when more bytes follow. It is
// len(buf) when nothing can.
func (s *Set) find(buf []byte) (spans []span, open int) {
	open = len(buf)
	if s != nil {
		for _, v := range s.values {
			for from := 0; ; {
				i := bytes.Index(buf[from:], v.bytes)
				if i < 0 {
					break
				}
				spans = append(spans, span{from + i, from + i + len(v.bytes), v.match})
				from += i + len(v.bytes)
			}
			open = min(open, partial(buf, v.bytes))
		}
	}
	for _, t := range tokens {
		for _, prefix := range t.prefixes {
			p := []byte(prefix)
			open = min(open, partial(buf, p))
			for from := 0; ; from++ {
				i := bytes.Index(buf[from:], p)
				if i < 0 {
					break
				}
				from += i
				window := buf[from:min(len(buf), from+t.max)]
				if len(buf)-from <= t.max && all(window[len(p):], t.chars) {
					open = min(open, from) // It can still grow.
				}
				loc := t.re.FindIndex(window)
				if loc == nil {
					continue
				}
				end := from + loc[1]
				if t.exact && end < len(buf) && t.chars(buf[end]) {
					continue
				}
				spans = append(spans, span{from, end, Match{Source: Pattern, Name: t.kind}})
			}
		}
	}
	keys, keyOpen := findKeys(buf)
	return append(spans, keys...), min(open, keyOpen)
}

func all(b []byte, ok func(byte) bool) bool {
	for _, c := range b {
		if !ok(c) {
			return false
		}
	}
	return true
}

// partial returns where the longest end of buf starts that is a start of v, but
// not all of it, or len(buf).
func partial(buf, v []byte) int {
	for i := max(0, len(buf)-len(v)+1); i < len(buf); i++ {
		if buf[i] == v[0] && bytes.HasPrefix(v, buf[i:]) {
			return i
		}
	}
	return len(buf)
}

const (
	beginKey = "-----BEGIN "
	endKey   = "-----END "
	// maxKey is the longest private key block that is searched.
	maxKey = 16 << 10
	// minKeyBody is the least base64 a block holds to count as a key, so an
	// example with an ellipsis is none. The shortest real key has 64.
	minKeyBody = 48
	// maxHeader is longer than any line that begins a key block.
	maxHeader = 80
)

var (
	keyHeader        = regexp.MustCompile(`^-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----`)
	keyHeaderPartial = regexp.MustCompile(`^-----BEGIN [A-Z0-9 ]{0,60}-{0,5}$`)
	keyFooter        = regexp.MustCompile(`^-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----`)
	// keyFields are the lines an armored key can hold before its body.
	keyFields = [][]byte{[]byte("Proc-Type:"), []byte("DEK-Info:"), []byte("Version:"), []byte("Comment:"), []byte("Charset:")}
)

// findKeys finds private key blocks with a body, also with the line breaks
// written out as in JSON.
func findKeys(buf []byte) (spans []span, open int) {
	open = partial(buf, []byte(beginKey))
	for from := 0; ; from++ {
		i := bytes.Index(buf[from:], []byte(beginKey))
		if i < 0 {
			return spans, open
		}
		from += i
		head := keyHeader.Find(buf[from:])
		if head == nil {
			if rest := buf[from:]; len(rest) < maxHeader && keyHeaderPartial.Match(rest) {
				open = min(open, from)
			}
			continue
		}
		end, body, more := keyBody(buf[from:min(len(buf), from+maxKey)], len(head))
		if more && len(buf)-from < maxKey {
			open = min(open, from)
		}
		if body >= minKeyBody {
			spans = append(spans, span{from, from + end, Match{Source: Pattern, Name: "private key"}})
		}
	}
}

// keyBody reads a key block from pos on. It returns where the block ends, how
// many bytes of base64 it holds and whether more bytes could still belong to it.
func keyBody(b []byte, pos int) (end, body int, more bool) {
	end = pos
	lineStart := false
	for pos < len(b) {
		rest := b[pos:]
		c := rest[0]
		switch c {
		case ' ', '\t', '\r', '\n':
			pos, lineStart = pos+1, true
			continue
		case '\\':
			if len(rest) == 1 {
				return end, body, true
			}
			switch rest[1] {
			case 'n', 'r', 't':
				pos, lineStart = pos+2, true
			case '/', '\\':
				pos++
			default:
				return end, body, false
			}
			continue
		case '-':
			if footer := keyFooter.Find(rest); footer != nil {
				return pos + len(footer), body, false
			}
			return end, body, len(rest) < maxHeader && (bytes.HasPrefix([]byte(endKey), rest) || bytes.HasPrefix(rest, []byte(endKey)))
		}
		if lineStart {
			lineStart = false
			skipped := false
			for _, field := range keyFields {
				if bytes.HasPrefix(field, rest) {
					return end, body, true
				}
				if bytes.HasPrefix(rest, field) {
					n := bytes.IndexAny(rest, "\r\n\\")
					if n < 0 {
						return end, body, true
					}
					pos, skipped = pos+n, true
					break
				}
			}
			if skipped {
				continue
			}
		}
		if !isAlnum(c) && c != '+' && c != '/' && c != '=' {
			return end, body, false
		}
		pos++
		body++
		end = pos
	}
	return end, body, true
}

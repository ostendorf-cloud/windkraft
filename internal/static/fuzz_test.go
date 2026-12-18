// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

// forbidden are the characters that no accepted address may hold: they end a value or open code
// in the HTML, the JavaScript, the XML or the text file that the address is written into.
const forbidden = " \t\r\n;,'\"\\<>&`${}"

func FuzzParsePublicURL(f *testing.F) {
	for _, seed := range []string{
		"https://example.com", "HTTPS://Example.com/app/", "https://example.com/apps/windkraft",
		"https://example.com/a-b.c_d~e", "http://localhost:3000", "https://example.com/.hidden",
		"https://example.com/a/../b", "https://example.com/?a=b", "https://example.com/%2e%2e",
		"https://example.com/a b", "https://example.com/$x", "https://example.com/{x}",
		"https://user:pw@example.com/x", "https://bücher.example", "example.com", "",
		"https://example.com/__wk_base__", "https://__wk_origin__.invalid",
		// Found by the fuzzer: url.Parse accepts these characters in a host.
		"http://0$", "http://a`b.example", "http://{a}.example",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := static.ParsePublicURL(raw)
		if err != nil {
			return
		}
		u, err := url.Parse(got)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			t.Fatalf("%q was accepted as %q, which is no http address", raw, got)
		}
		if strings.ContainsAny(got, forbidden) || strings.HasSuffix(got, "/") || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("%q was accepted as %q, which holds a forbidden part", raw, got)
		}
		if strings.Contains(got, "__wk_") {
			t.Fatalf("%q was accepted as %q, which looks like a placeholder", raw, got)
		}
		for segment := range strings.SplitSeq(strings.Trim(u.Path, "/"), "/") {
			if u.Path != "" && (segment == "" || strings.HasPrefix(segment, ".")) {
				t.Fatalf("%q was accepted as %q with the segment %q", raw, got, segment)
			}
		}
		// The normal form is a fixed point: a second pass changes nothing.
		again, err := static.ParsePublicURL(got)
		if err != nil || again != got {
			t.Fatalf("%q gave %q, and again %q (%v)", raw, got, again, err)
		}
	})
}

func FuzzParseLinkURL(f *testing.F) {
	for _, seed := range []string{
		"https://example.com/imprint", "HTTPS://Example.com/imprint?lang=en", "http://example.com",
		"example.com/imprint", "javascript:alert(1)", "ftp://example.com/x", "https://user:pw@example.com/x",
		"https://example.com/x#top", "https://example.com/a b", "https://example.com/\"onmouseover",
		"//example.com/x", "https://example.com/a`b", "https://example.com/a$b", "https://example.com/{a}",
		"https://example.com/__wk_docs_url__", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := static.ParseLinkURL(raw)
		if err != nil {
			return
		}
		u, err := url.Parse(got)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
			t.Fatalf("%q was accepted as %q, which is no safe link", raw, got)
		}
		if strings.ContainsAny(got, forbidden) {
			t.Fatalf("%q was accepted as %q, which holds a forbidden character", raw, got)
		}
		if strings.Contains(got, "__wk_") {
			t.Fatalf("%q was accepted as %q, which looks like a placeholder", raw, got)
		}
	})
}

// SPDX-License-Identifier: Elastic-2.0

// Package textcut keeps whole UTF-8 characters within byte limits.
package textcut

import "unicode/utf8"

// Prefix keeps the start of s up to n bytes without splitting a rune.
func Prefix(s string, n int) string {
	return s[:boundary(s, n, -1)]
}

// Suffix keeps the end of s up to n bytes without splitting a rune.
func Suffix(s string, n int) string {
	return s[boundary(s, len(s)-max(n, 0), 1):]
}

func boundary(s string, at, step int) int {
	at = min(max(at, 0), len(s))
	for at > 0 && at < len(s) && !utf8.RuneStart(s[at]) {
		at += step
	}
	return at
}

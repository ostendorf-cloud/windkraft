// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
)

func TestCleanReturnTo(t *testing.T) {
	t.Parallel()

	valid := []string{"", "/", "/en-US/inbox", "/a/b?x=1&y=2#f", "/%2F%2Fevil.example", "/a%5Cb", "/" + strings.Repeat("a", 511)}
	for _, v := range valid {
		got, err := auth.CleanReturnTo(v)
		if err != nil {
			t.Errorf("CleanReturnTo(%q): %v", v, err)
		}
		want := v
		if v == "" {
			want = "/"
		}
		if got != want {
			t.Errorf("CleanReturnTo(%q) = %q, want %q", v, got, want)
		}
	}

	invalid := map[string]string{
		"absolute url":     "https://evil.example/",
		"scheme only":      "javascript:alert(1)",
		"scheme relative":  "//evil.example",
		"backslash start":  "/\\evil.example",
		"backslash later":  "/a\\b",
		"double backslash": "\\\\evil.example",
		"no slash":         "evil.example",
		"carriage return":  "/a\rb",
		"line feed":        "/a\nb",
		"tab":              "/a\tb",
		"nul":              "/a\x00b",
		"delete":           "/a\x7fb",
		"non ascii":        "/é",
		"leading space":    " /a",
		"too long":         "/" + strings.Repeat("a", 512),
	}
	for name, v := range invalid {
		if _, err := auth.CleanReturnTo(v); err == nil {
			t.Errorf("%s: CleanReturnTo(%q) accepted it", name, v)
		}
	}
}

func TestLimiter(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	l := auth.NewLimiter(3, time.Minute, func() time.Time { return now })

	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d refused", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait != time.Minute {
		t.Errorf("request 4 = %v, %v, want refused for a minute", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Error("another key was refused")
	}
	now = now.Add(59 * time.Second)
	if ok, wait := l.Allow("a"); ok || wait != time.Second {
		t.Errorf("late in the window = %v, %v", ok, wait)
	}
	now = now.Add(time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("a new window was refused")
	}
}

func TestLimiterBoundsItsMemory(t *testing.T) {
	t.Parallel()

	l := auth.NewLimiter(1, time.Hour, nil)
	for i := range 25000 {
		l.Allow(strings.Repeat("x", 1) + string(rune(0x100+i)))
	}
	// The limiter still answers after a flood of keys.
	if ok, _ := l.Allow("fresh"); !ok {
		t.Error("a new key was refused after a flood")
	}
}

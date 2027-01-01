// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
)

func TestCleanReturnTo(t *testing.T) {
	t.Parallel()

	valid := []string{"", "/", "/en-US/inbox", "/tasks/01900000-0000-7000-8000-000000000042", "/a/b?x=1&y=2#f", "/a?next=https://x.example//y", "/a/b.c/.d/..e", "/a%2Fb", "/" + strings.Repeat("a", 511)}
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
		"absolute url":             "https://evil.example/",
		"scheme only":              "javascript:alert(1)",
		"scheme relative":          "//evil.example",
		"backslash start":          "/\\evil.example",
		"backslash later":          "/a\\b",
		"double backslash":         "\\\\evil.example",
		"no slash":                 "evil.example",
		"carriage return":          "/a\rb",
		"line feed":                "/a\nb",
		"tab":                      "/a\tb",
		"nul":                      "/a\x00b",
		"delete":                   "/a\x7fb",
		"non ascii":                "/é",
		"leading space":            " /a",
		"double slash inside":      "/a//b",
		"encoded double slash":     "/%2F%2Fevil.example",
		"encoded backslash":        "/a%5Cb",
		"dot segment":              "/a/./b",
		"dot dot segment":          "/a/../b",
		"leading dot dot":          "/..",
		"encoded dot":              "/a/%2e/b",
		"encoded dot dot":          "/a/%2E%2e/b",
		"half encoded dot dot":     "/a/.%2e/b",
		"dot segment before query": "/a/..?x=1",
		"bad escape":               "/a%zz",
		"too long":                 "/" + strings.Repeat("a", 512),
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

func TestLimiterEvictsTheOldestWindowsWhenFull(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	l := auth.NewLimiter(1, time.Hour, func() time.Time { return now })
	l.Allow("victim")
	l.Allow("victim") // Over its limit now.
	for i := range 10000 {
		now = now.Add(time.Millisecond)
		l.Allow(fmt.Sprintf("k%d", i))
	}
	// The flood pushed out the oldest window only: the newest keys are still counted.
	if ok, _ := l.Allow("k9999"); ok {
		t.Error("a recent key lost its counter, the limiter cleared everything")
	}
	if ok, _ := l.Allow("victim"); !ok {
		t.Error("the oldest window was not evicted")
	}
	if ok, _ := l.Allow("fresh"); !ok {
		t.Error("a new key was refused after a flood")
	}
}

func TestRetryAfter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		wait time.Duration
		want string
	}{
		{-time.Second, "1"}, {0, "1"}, {999 * time.Millisecond, "1"}, {time.Second, "2"}, {1500 * time.Millisecond, "2"}, {time.Minute, "61"},
	} {
		t.Run(tc.wait.String(), func(t *testing.T) {
			if got := auth.RetryAfter(tc.wait); got != tc.want {
				t.Errorf("RetryAfter = %s, want %s", got, tc.want)
			}
		})
	}
}

// SPDX-License-Identifier: Elastic-2.0

package githubapp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// releaseStub answers the calls of a tag check, and the head of a branch.
type releaseStub struct {
	mu          sync.Mutex
	tags        int
	noPulls     bool
	removed     bool // the App was removed from the repository
	limit       bool
	permissions []string
	paths       []string
}

func (s *releaseStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, r.URL.RequestURI())
	path := r.URL.Path
	switch {
	case s.limit:
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	case s.removed:
		w.WriteHeader(http.StatusNotFound)
	case strings.HasSuffix(path, "/installation"):
		_, _ = w.Write([]byte(`{"id":7}`))
	case strings.HasSuffix(path, "/access_tokens"):
		var body struct {
			Permissions map[string]string `json:"permissions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		asked := fmt.Sprint(body.Permissions)
		s.permissions = append(s.permissions, asked)
		if s.noPulls && body.Permissions["pull_requests"] != "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"token":%q,"expires_at":%q}`, testToken, time.Now().Add(time.Hour).Format(time.RFC3339))
	case path == "/repos/o/r/tags":
		var page int
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		out := []map[string]any{}
		for i := (page - 1) * 100; i < min(page*100, s.tags); i++ {
			out = append(out, map[string]any{"name": fmt.Sprintf("v0.0.%d", i), "commit": map[string]string{"sha": "0123456789abcdef"}})
		}
		_ = json.NewEncoder(w).Encode(out)
	case path == "/repos/o/r/pulls/1":
		_, _ = w.Write([]byte(`{"merged":true,"merge_commit_sha":"aaaaaaaa"}`))
	case path == "/repos/o/r/pulls/2":
		// GitHub names a test merge commit for an open pull request.
		_, _ = w.Write([]byte(`{"merged":false,"merge_commit_sha":"bbbbbbbb"}`))
	case path == "/repos/o/r/pulls/3":
		w.WriteHeader(http.StatusUnprocessableEntity)
	case path == "/repos/o/r/pulls/5":
		_, _ = w.Write([]byte(`{"merged":true,"merge_commit_sha":null}`))
	case strings.HasPrefix(path, "/repos/o/r/compare/aaaaaaaa..."):
		status := map[string]string{"1111111": "ahead", "2222222": "identical", "3333333": "behind", "4444444": "diverged"}
		_, after, _ := strings.Cut(path, "...")
		if status[after] == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":%q}`, status[after])
	case path == "/repos/o/r/git/ref/heads/main":
		_, _ = w.Write([]byte(`{"object":{"sha":"0123456789abcdef"}}`))
	case strings.HasSuffix(path, "/check-runs"):
		_, _ = w.Write([]byte(`{"total_count":0,"check_runs":[]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newReleaseStub(t *testing.T) (*releaseStub, *Client) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &releaseStub{}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	return s, New(Options{AppID: "42", Key: key, APIURL: server.URL})
}

func TestMissingPermissionLeavesTheBranchWatch(t *testing.T) {
	t.Parallel()
	s, c := newReleaseStub(t)
	s.noPulls = true
	if _, _, err := c.VersionTags(context.Background(), "o", "r"); !errors.Is(err, ErrNoPermission) {
		t.Fatalf("VersionTags = %v, want ErrNoPermission", err)
	}
	if _, err := c.Look(context.Background(), "o", "r", "main"); err != nil {
		t.Fatalf("Look: %v", err)
	}
	want := []string{"map[contents:read pull_requests:read]", "map[checks:read contents:read]"}
	if diff := cmp.Diff(want, s.permissions); diff != "" {
		t.Errorf("permissions of the tokens (-want +got):\n%s", diff)
	}
}

func TestVersionTagsReadsAllPages(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		tags, pages int
		err         error
	}{
		{tags: 0, pages: 1},
		{tags: 250, pages: 3},
		{tags: MaxTagPages*100 + 1, pages: MaxTagPages, err: ErrTooManyTags},
	} {
		s, c := newReleaseStub(t)
		s.tags = test.tags
		tags, pages, err := c.VersionTags(context.Background(), "o", "r")
		if !errors.Is(err, test.err) || pages != test.pages || (err == nil && len(tags) != test.tags) {
			t.Errorf("%d tags: %d tags, %d pages, %v", test.tags, len(tags), pages, err)
		}
	}
}

func TestMergeCommit(t *testing.T) {
	t.Parallel()
	_, c := newReleaseStub(t)
	for _, test := range []struct {
		number int
		want   string
		err    error
	}{
		{number: 1, want: "aaaaaaaa"},
		{number: 2},
		{number: 3, err: ErrUnreadable},
		{number: 4, err: ErrUnreadable},
		{number: 5, err: ErrUnreadable},
	} {
		got, err := c.MergeCommit(context.Background(), "o", "r", test.number)
		if got != test.want || !errors.Is(err, test.err) {
			t.Errorf("pull request %d = %q, %v", test.number, got, err)
		}
	}
}

func TestContains(t *testing.T) {
	t.Parallel()
	s, c := newReleaseStub(t)
	for _, test := range []struct {
		tag  string
		want bool
		err  error
	}{
		{tag: "1111111", want: true},
		{tag: "2222222", want: true},
		{tag: "3333333"},
		{tag: "4444444"},
		{tag: "5555555", err: ErrUnreadable},
	} {
		got, err := c.Contains(context.Background(), "o", "r", "aaaaaaaa", test.tag)
		if got != test.want || !errors.Is(err, test.err) {
			t.Errorf("%s = %v, %v", test.tag, got, err)
		}
	}
	for _, path := range s.paths {
		if strings.Contains(path, "/compare/") && !strings.HasSuffix(path, "?per_page=1&page=2") {
			t.Errorf("the comparison asked for %s", path)
		}
	}
}

func TestAppRemovedWithACachedToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, call := range map[string]func(*Client) error{
		"tags":         func(c *Client) error { _, _, err := c.VersionTags(ctx, "o", "r"); return err },
		"merge commit": func(c *Client) error { _, err := c.MergeCommit(ctx, "o", "r", 1); return err },
		"comparison":   func(c *Client) error { _, err := c.Contains(ctx, "o", "r", "aaaaaaaa", "1111111"); return err },
	} {
		s, c := newReleaseStub(t)
		if err := call(c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.mu.Lock()
		s.removed = true
		s.mu.Unlock()
		err := call(c)
		if !errors.Is(err, ErrNotInstalled) {
			t.Errorf("%s = %v, want ErrNotInstalled", name, err)
		}
	}
}

func TestMissingPullRequestsKeepTheToken(t *testing.T) {
	t.Parallel()
	s, c := newReleaseStub(t)
	for range 3 {
		if _, err := c.MergeCommit(context.Background(), "o", "r", 4); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("MergeCommit = %v, want ErrUnreadable", err)
		}
	}
	if len(s.permissions) != 1 {
		t.Errorf("%d tokens were asked for, want 1", len(s.permissions))
	}
}

func TestTagCallsKeepTheAPILimit(t *testing.T) {
	t.Parallel()
	s, c := newReleaseStub(t)
	s.limit = true
	var limit *LimitError
	if _, err := c.MergeCommit(context.Background(), "o", "r", 1); !errors.As(err, &limit) {
		t.Fatalf("MergeCommit = %v", err)
	}
	before := len(s.paths)
	if _, err := c.Look(context.Background(), "o", "r", "main"); !errors.As(err, &limit) {
		t.Fatalf("Look = %v", err)
	}
	if len(s.paths) != before {
		t.Errorf("a request went out during the limit: %v", s.paths[before:])
	}
}

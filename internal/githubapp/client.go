// SPDX-License-Identifier: Elastic-2.0

// Package githubapp talks to GitHub as one App per client. Each token is
// limited to one repository and the permissions of one operation.
package githubapp

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// requestTimeout bounds one request.
	requestTimeout = 20 * time.Second
	// maxAnswer is the most the client reads of one answer.
	maxAnswer = 8 << 20
	// maxPages bounds the pages of check runs, 100 runs each.
	maxPages = 10
	// renewBefore is how long before its end a token is no longer used.
	renewBefore = 5 * time.Minute
	// defaultBackoff is the pause after an API limit that names no time.
	defaultBackoff = time.Minute
	// maxBackoff caps the pause.
	maxBackoff = time.Hour
)

// ErrNotInstalled says that the App is not installed on the repository.
var ErrNotInstalled = errors.New("the GitHub App is not installed on the repository")

// ErrNoPermission says that the installation lacks a permission a call needs.
var ErrNoPermission = errors.New("the GitHub App lacks a permission on the repository")

// The permissions of the tokens. They stay apart: GitHub refuses a token
// that asks for a permission the installation does not have, and an App without
// Pull requests: read must keep its watch of the default branch.
var (
	issuePermissions  = permissions{name: "issues", access: map[string]string{"issues": "write", "metadata": "read"}}
	branchPermissions = permissions{name: "branch", access: map[string]string{"checks": "read", "contents": "read"}}
	tagPermissions    = permissions{name: "tags", access: map[string]string{"contents": "read", "pull_requests": "read"}}
)

type permissions struct {
	name   string
	access map[string]string
}

// LimitError says that GitHub limits the requests until a time.
type LimitError struct{ Until time.Time }

func (e *LimitError) Error() string {
	return "GitHub limits the requests until " + e.Until.UTC().Format(time.RFC3339)
}

// statusError is an answer with an unexpected status. It holds no text of the answer.
type statusError struct {
	what   string
	status int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GitHub answered %d to %s", e.status, e.what)
}

// CheckRun is one check run of a commit.
type CheckRun struct {
	Name       string
	URL        string
	Status     string
	Conclusion string
}

// Head is the head commit of a branch and its check runs.
type Head struct {
	SHA  string
	Runs []CheckRun
}

// Options are the inputs of a Client.
type Options struct {
	AppID string
	Key   *rsa.PrivateKey
	// APIURL is the address of the API without a trailing slash.
	APIURL string
	// HTTP and Now are for tests.
	HTTP *http.Client
	Now  func() time.Time
}

// Client talks to the API of GitHub as one App. It is safe for concurrent use.
type Client struct {
	appID  string
	key    *rsa.PrivateKey
	base   string
	http   *http.Client
	now    func() time.Time
	mu     sync.Mutex
	tokens map[string]installationToken // by "owner/repo" in lower case and the permissions
	until  map[string]time.Time         // the API limit, by owner in lower case
}

type installationToken struct {
	value   string
	expires time.Time
}

// New returns a Client.
func New(o Options) *Client {
	c := &Client{
		appID: o.AppID, key: o.Key, base: strings.TrimRight(o.APIURL, "/"), now: o.Now,
		tokens: map[string]installationToken{}, until: map[string]time.Time{},
	}
	// A redirect could send credentials or a comment to another repository.
	client := &http.Client{}
	if o.HTTP != nil {
		*client = *o.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.http = client
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Look returns the head commit of the branch and all its latest check runs.
func (c *Client) Look(ctx context.Context, owner, repo, branch string) (Head, error) {
	var head Head
	err := c.limitedByOwner(owner, func() (err error) {
		head, err = c.look(ctx, owner, repo, branch)
		return err
	})
	return head, err
}

// limitedByOwner runs a call unless the API limit of the owner is still on, and
// stores the limit the call met.
func (c *Client) limitedByOwner(owner string, call func() error) error {
	if err := c.cooldown(owner); err != nil {
		return err
	}
	err := call()
	var limit *LimitError
	if errors.As(err, &limit) {
		return c.pause(owner, limit.Until)
	}
	return err
}

func (c *Client) cooldown(owner string) error {
	c.mu.Lock()
	until := c.until[strings.ToLower(owner)]
	c.mu.Unlock()
	if c.now().Before(until) {
		return &LimitError{Until: until}
	}
	return nil
}

func (c *Client) pause(owner string, until time.Time) error {
	key := strings.ToLower(owner)
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.until[key]) {
		c.until[key] = until
	}
	return &LimitError{Until: c.until[key]}
}

func (c *Client) look(ctx context.Context, owner, repo, branch string) (Head, error) {
	token, err := c.token(ctx, owner, repo, branchPermissions)
	if err != nil {
		return Head{}, err
	}
	base := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	segments := strings.Split(branch, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err = c.do(ctx, http.MethodGet, base+"/git/ref/heads/"+strings.Join(segments, "/"), token, nil, &ref, "the head of the branch")
	var status *statusError
	switch {
	case errors.As(err, &status) && status.status == http.StatusNotFound:
		c.forgetRefused(owner, repo, err)
		return Head{}, errors.New("the default branch does not exist on GitHub")
	case errors.As(err, &status):
		c.forgetRefused(owner, repo, err)
		return Head{}, err
	case err != nil:
		return Head{}, err
	case !validSHA(ref.Object.SHA):
		return Head{}, errors.New("GitHub named no head commit")
	}
	head := Head{SHA: ref.Object.SHA}
	for page := 1; ; page++ {
		var out struct {
			TotalCount int `json:"total_count"`
			CheckRuns  []struct {
				Name       string `json:"name"`
				HTMLURL    string `json:"html_url"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		path := base + "/commits/" + head.SHA + "/check-runs?filter=latest&per_page=100&page=" + strconv.Itoa(page)
		if err := c.do(ctx, http.MethodGet, path, token, nil, &out, "the check runs"); err != nil {
			c.forgetRefused(owner, repo, err)
			return Head{}, err
		}
		for _, r := range out.CheckRuns {
			head.Runs = append(head.Runs, CheckRun{Name: r.Name, URL: r.HTMLURL, Status: r.Status, Conclusion: r.Conclusion})
		}
		if len(out.CheckRuns) == 0 || len(head.Runs) >= out.TotalCount {
			return head, nil
		}
		if page >= maxPages {
			// A part of the runs could hide a failed one.
			return Head{}, fmt.Errorf("the commit has more than %d check runs", maxPages*100)
		}
	}
}

func validSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

// forgetRefused drops the token after an answer that a removed App gets too, so
// the next look asks for the installation again.
func (c *Client) forgetRefused(owner, repo string, err error) {
	var status *statusError
	if errors.As(err, &status) && (status.status == http.StatusUnauthorized || status.status == http.StatusNotFound) {
		c.forget(owner, repo)
	}
}

func (c *Client) forget(owner, repo string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range []permissions{branchPermissions, tagPermissions, issuePermissions} {
		delete(c.tokens, tokenKey(owner, repo, p))
	}
}

func tokenKey(owner, repo string, p permissions) string {
	return strings.ToLower(owner+"/"+repo) + " " + p.name
}

// token returns a token of the installation on the repository, limited to the
// repository and to the permissions.
func (c *Client) token(ctx context.Context, owner, repo string, p permissions) (string, error) {
	key := tokenKey(owner, repo, p)
	c.mu.Lock()
	t, ok := c.tokens[key]
	c.mu.Unlock()
	if ok && c.now().Add(renewBefore).Before(t.expires) {
		return t.value, nil
	}
	installation, signed, err := c.installation(ctx, owner, repo, p)
	if err != nil {
		return "", err
	}
	body := map[string]any{
		"repositories": []string{repo},
		"permissions":  p.access,
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := "/app/installations/" + strconv.FormatInt(installation, 10) + "/access_tokens"
	if err := c.send(ctx, p.issueOwner(owner), http.MethodPost, path, signed, body, &out, "the request for a token"); err != nil {
		var status *statusError
		if errors.As(err, &status) && status.status == http.StatusUnprocessableEntity {
			return "", ErrNoPermission
		}
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("GitHub gave no token")
	}
	c.mu.Lock()
	c.tokens[key] = installationToken{value: out.Token, expires: out.ExpiresAt}
	c.mu.Unlock()
	return out.Token, nil
}

// installation returns the installation of the App on the repository and the
// token of the App itself that asked for it. Without one it drops the tokens of
// the repository and returns ErrNotInstalled.
func (c *Client) installation(ctx context.Context, owner, repo string, p permissions) (int64, string, error) {
	now := c.now()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: c.appID,
		// GitHub refuses a time in its future, so the clock may be a minute ahead.
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
		ExpiresAt: jwt.NewNumericDate(now.Add(9 * time.Minute)),
	}).SignedString(c.key)
	if err != nil {
		return 0, "", errors.New("cannot sign the token of the GitHub App")
	}
	var out struct {
		ID int64 `json:"id"`
	}
	path := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/installation"
	err = c.send(ctx, p.issueOwner(owner), http.MethodGet, path, signed, nil, &out, "the installation of the App")
	var status *statusError
	if errors.As(err, &status) && (status.status == http.StatusNotFound || (p.name == issuePermissions.name && status.status == http.StatusMovedPermanently)) {
		c.forget(owner, repo)
		return 0, "", ErrNotInstalled
	}
	if err != nil {
		return 0, "", err
	}
	return out.ID, signed, nil
}

func (c *Client) do(ctx context.Context, method, path, bearer string, body, into any, what string) error {
	return c.send(ctx, "", method, path, bearer, body, into, what)
}

// Checks and tags apply their capped backoff around the whole operation.
func (p permissions) issueOwner(owner string) string {
	if p.name == issuePermissions.name {
		return owner
	}
	return ""
}

func (c *Client) send(ctx context.Context, issueOwner, method, path, bearer string, body, into any, what string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s: %w", what, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return fmt.Errorf("build %s: %w", what, err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "windkraft")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if issueOwner != "" {
		if err := c.cooldown(issueOwner); err != nil {
			return err
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub does not answer %s", what)
	}
	defer func() { _ = resp.Body.Close() }()
	if until, limited := c.limited(resp, issueOwner != ""); limited {
		if issueOwner != "" {
			return c.pause(issueOwner, until)
		}
		return &LimitError{Until: until}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{what: what, status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return fmt.Errorf("read %s: %w", what, err)
	}
	if len(raw) > maxAnswer {
		return fmt.Errorf("the answer to %s is too large", what)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("GitHub sent no JSON for %s", what)
	}
	return nil
}

// limited reports whether the answer is an API limit, and until when.
func (c *Client) limited(resp *http.Response, issues bool) (time.Time, bool) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	now := c.now()
	var until time.Time
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
		until = now.Add(time.Duration(s) * time.Second)
	} else if at, err := http.ParseTime(resp.Header.Get("Retry-After")); issues && err == nil {
		until = at
	} else if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if at, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			until = time.Unix(at, 0)
		}
	} else if resp.StatusCode == http.StatusForbidden {
		return time.Time{}, false
	}
	if !until.After(now) {
		until = now.Add(defaultBackoff)
	}
	if !issues && until.After(now.Add(maxBackoff)) {
		until = now.Add(maxBackoff)
	}
	return until, true
}

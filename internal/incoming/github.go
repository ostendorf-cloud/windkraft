// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

const (
	githubSignatureHeader = "X-Hub-Signature-256"
	githubEventHeader     = "X-GitHub-Event"
	githubAPIVersion      = "2022-11-28"
	// jwtLifetime is the life of the JWT of the App. GitHub allows 10 minutes.
	jwtLifetime = 9 * time.Minute
	// tokenMargin is how long before its end a cached installation token is replaced.
	tokenMargin = 5 * time.Minute
	// maxAPIBody bounds what windkraft reads from an API.
	maxAPIBody = 8 << 20
	// maxListPages bounds the pages of one list.
	maxListPages = 30
)

// GitHub is the adapter of the issues of GitHub repositories, through a GitHub
// App. Its rights are Issues (read and write) and Metadata (read).
type GitHub struct {
	appID  string
	key    *rsa.PrivateKey
	secret []byte
	api    string
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	installs map[string]int64
	tokens   map[int64]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
}

// GitHubOptions are the inputs of the GitHub adapter.
type GitHubOptions struct {
	AppID         string
	Key           *rsa.PrivateKey
	WebhookSecret string
	// APIURL is the base of the API without a trailing slash.
	APIURL string
	Client *http.Client
	Now    func() time.Time
}

// NewGitHub returns the adapter.
func NewGitHub(o GitHubOptions) *GitHub {
	g := &GitHub{
		appID: o.AppID, key: o.Key, secret: []byte(o.WebhookSecret), api: strings.TrimRight(o.APIURL, "/"),
		client: o.Client, now: o.Now, installs: map[string]int64{}, tokens: map[int64]cachedToken{},
	}
	if g.client == nil {
		g.client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if g.now == nil {
		g.now = time.Now
	}
	return g
}

// Kind implements Adapter.
func (*GitHub) Kind() string { return KindGitHub }

// Verify checks X-Hub-Signature-256: "sha256=" and the HMAC-SHA256 of the raw
// body, compared in constant time.
func (g *GitHub) Verify(r *http.Request, body []byte) error {
	return VerifyGitHubSignature(g.secret, r, body)
}

// VerifyGitHubSignature checks the original delivery bytes with the receiving App's secret.
func VerifyGitHubSignature(secret []byte, r *http.Request, body []byte) error {
	got, ok := strings.CutPrefix(r.Header.Get(githubSignatureHeader), "sha256=")
	if !ok {
		return ErrBadSignature
	}
	sum, err := hex.DecodeString(got)
	if err != nil {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	if !hmac.Equal(sum, mac.Sum(nil)) {
		return ErrBadSignature
	}
	return nil
}

type githubIssue struct {
	NodeID  string `json:"node_id"`
	Number  int64  `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

func (i githubIssue) issue(sourceKey string) Issue {
	labels := make([]string, 0, len(i.Labels))
	for _, l := range i.Labels {
		labels = append(labels, l.Name)
	}
	return Issue{
		SourceKey: sourceKey, ExternalID: i.NodeID, NumberLabel: "#" + strconv.FormatInt(i.Number, 10), URL: i.HTMLURL,
		Title: i.Title, Body: i.Body, Author: i.User.Login, Labels: labels, Open: i.State == "open",
	}
}

// Parse reads an `issues` delivery. Other events, other actions and the ping
// give no issue.
func (g *GitHub) Parse(h http.Header, body []byte) ([]Issue, error) {
	if h.Get(githubEventHeader) != "issues" {
		return nil, nil
	}
	var p struct {
		Action     string      `json:"action"`
		Issue      githubIssue `json:"issue"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("parse the delivery: %w", err)
	}
	switch p.Action {
	case "opened", "edited", "labeled", "unlabeled", "reopened", "closed", "deleted":
	default:
		return nil, nil
	}
	if p.Issue.NodeID == "" || p.Repository.FullName == "" || p.Issue.PullRequest != nil {
		return nil, nil
	}
	is := p.Issue.issue(strings.ToLower(p.Repository.FullName))
	if p.Action == "deleted" || p.Action == "closed" {
		is.Open = false
	}
	return []Issue{is}, nil
}

// List returns the open issues of the repository changed since the time.
func (g *GitHub) List(ctx context.Context, src sqlcgen.Source, since time.Time) ([]Issue, error) {
	var out []Issue
	for page := 1; page <= maxListPages; page++ {
		q := url.Values{"state": {"open"}, "since": {since.UTC().Format(time.RFC3339)}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var batch []githubIssue
		if _, err := g.repoCall(ctx, src.ExternalKey, http.MethodGet, "/issues?"+q.Encode(), nil, &batch); err != nil {
			return nil, err
		}
		for _, i := range batch {
			if i.PullRequest != nil {
				continue
			}
			out = append(out, i.issue(src.ExternalKey))
		}
		if len(batch) < 100 {
			break
		}
	}
	return out, nil
}

// Report writes the status comment, or edits it when the item has one. A
// comment that was deleted on GitHub is written again.
func (g *GitHub) Report(ctx context.Context, src sqlcgen.Source, item sqlcgen.IncomingItem, text string) (string, error) {
	payload := map[string]string{"body": text}
	var out struct {
		ID int64 `json:"id"`
	}
	if item.StatusCommentID != nil && *item.StatusCommentID != "" {
		id, err := strconv.ParseInt(*item.StatusCommentID, 10, 64)
		if err != nil {
			return "", errors.New("the stored comment ID is not a number")
		}
		status, err := g.repoCall(ctx, src.ExternalKey, http.MethodPatch, "/issues/comments/"+strconv.FormatInt(id, 10), payload, &out)
		if err == nil {
			return *item.StatusCommentID, nil
		}
		if status != http.StatusNotFound {
			return "", err
		}
	}
	number := strings.TrimPrefix(item.NumberLabel, "#")
	if _, err := strconv.ParseInt(number, 10, 64); err != nil {
		return "", errors.New("the item has no issue number")
	}
	if _, err := g.repoCall(ctx, src.ExternalKey, http.MethodPost, "/issues/"+number+"/comments", payload, &out); err != nil {
		return "", err
	}
	return strconv.FormatInt(out.ID, 10), nil
}

// CanRead asks GitHub for the permission of the login on the repository. The
// ID of the account must be the one of the person, so a login that another
// account took over counts for nothing.
func (g *GitHub) CanRead(ctx context.Context, repo string, who Reader) (bool, error) {
	var out struct {
		Permission string `json:"permission"`
		User       *struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	path := "/collaborators/" + url.PathEscape(who.Login) + "/permission"
	status, err := g.repoCall(ctx, repo, http.MethodGet, path, nil, &out)
	if status == http.StatusNotFound {
		// The cached token may be of an installation that no longer has the
		// repository: look again before this counts as a no.
		g.mu.Lock()
		id := g.installs[repo]
		g.mu.Unlock()
		g.forget(repo, id)
		status, err = g.repoCall(ctx, repo, http.MethodGet, path, nil, &out)
		if status == http.StatusNotFound {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	switch out.Permission {
	case "read", "write", "admin":
		return out.User != nil && out.User.ID == who.GitHubID, nil
	}
	return false, nil
}

// repoCall calls a path below /repos/{owner}/{repo} with an installation token.
// It returns the status of that call, and 0 when the call was not reached.
func (g *GitHub) repoCall(ctx context.Context, repo, method, path string, in, out any) (int, error) {
	if strings.Count(repo, "/") != 1 {
		return 0, errors.New("the source is not owner/repo")
	}
	base := "/repos/" + repo
	for attempt := 0; ; attempt++ {
		id, err := g.installation(ctx, repo)
		if err != nil {
			return 0, err
		}
		token, status, err := g.token(ctx, id)
		if status == http.StatusNotFound && attempt == 0 {
			// The App was installed again: the installation has a new ID.
			g.forget(repo, id)
			continue
		}
		if err != nil {
			return 0, err
		}
		status, err = g.do(ctx, method, base+path, token, in, out)
		if status == http.StatusUnauthorized && attempt == 0 {
			// The token ended early or the installation changed: mint a new one.
			g.forget(repo, id)
			continue
		}
		return status, err
	}
}

// forget drops the cached installation of a repository and its token.
func (g *GitHub) forget(repo string, installation int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.tokens, installation)
	delete(g.installs, repo)
}

func (g *GitHub) installation(ctx context.Context, repo string) (int64, error) {
	g.mu.Lock()
	id, ok := g.installs[repo]
	g.mu.Unlock()
	if ok {
		return id, nil
	}
	jwt, err := g.jwt()
	if err != nil {
		return 0, err
	}
	var out struct {
		ID int64 `json:"id"`
	}
	status, err := g.do(ctx, http.MethodGet, "/repos/"+repo+"/installation", jwt, nil, &out)
	// GitHub answers 301 for a repository that was renamed.
	if status == http.StatusNotFound || status == http.StatusMovedPermanently {
		return 0, fmt.Errorf("find the installation of the App: %w: %w", ErrNotInstalled, err)
	}
	if err != nil {
		return 0, fmt.Errorf("find the installation of the App: %w", err)
	}
	g.mu.Lock()
	g.installs[repo] = out.ID
	g.mu.Unlock()
	return out.ID, nil
}

// token returns the token of the installation. The status is the one of the
// request for a new token, and 0 for a cached one.
func (g *GitHub) token(ctx context.Context, installation int64) (string, int, error) {
	g.mu.Lock()
	t, ok := g.tokens[installation]
	g.mu.Unlock()
	if ok && g.now().Add(tokenMargin).Before(t.expires) {
		return t.token, 0, nil
	}
	jwt, err := g.jwt()
	if err != nil {
		return "", 0, err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	status, err := g.do(ctx, http.MethodPost, "/app/installations/"+strconv.FormatInt(installation, 10)+"/access_tokens", jwt, nil, &out)
	if err != nil {
		return "", status, fmt.Errorf("mint an installation token: %w", err)
	}
	if out.Token == "" {
		return "", status, errors.New("mint an installation token: the answer has no token")
	}
	g.mu.Lock()
	g.tokens[installation] = cachedToken{token: out.Token, expires: out.ExpiresAt}
	g.mu.Unlock()
	return out.Token, status, nil
}

// jwt signs the JWT of the App: RS256, issued a minute in the past for clock
// drift, valid for under 10 minutes.
func (g *GitHub) jwt() (string, error) {
	now := g.now()
	enc := base64.RawURLEncoding
	head := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(jwtLifetime).Unix(), "iss": g.appID})
	if err != nil {
		return "", err
	}
	signing := head + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, g.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("sign the JWT: %w", err)
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// do sends one request and decodes a JSON answer. It returns the status.
func (g *GitHub) do(ctx context.Context, method, path, bearer string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.api+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	req.Header.Set("User-Agent", "windkraft")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s %s: %w", method, apiPathForError(path), err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("read the answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("%s %s: GitHub answered %d", method, apiPathForError(path), resp.StatusCode)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode the answer: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// apiPathForError drops the query: it can hold a time only, but stays short.
func apiPathForError(p string) string {
	path, _, _ := strings.Cut(p, "?")
	return path
}

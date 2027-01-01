// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

const (
	githubSignatureHeader = "X-Hub-Signature-256"
	githubEventHeader     = "X-GitHub-Event"
)

// GitHub maps signed deliveries and GitHub App responses to incoming issues.
type GitHub struct {
	secret []byte
	client *githubapp.Client
}

// GitHubOptions are the inputs of the GitHub adapter.
type GitHubOptions struct {
	WebhookSecret string
	Client        *githubapp.Client
}

// NewGitHub returns the adapter.
func NewGitHub(o GitHubOptions) *GitHub {
	return &GitHub{secret: []byte(o.WebhookSecret), client: o.Client}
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

func mapIssue(i githubapp.Issue, sourceKey string) Issue {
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
		Action     string          `json:"action"`
		Issue      githubapp.Issue `json:"issue"`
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
	is := mapIssue(p.Issue, strings.ToLower(p.Repository.FullName))
	if p.Action == "deleted" || p.Action == "closed" {
		is.Open = false
	}
	return []Issue{is}, nil
}

// List returns the open issues of the repository changed since the time.
func (g *GitHub) List(ctx context.Context, src sqlcgen.Source, since time.Time) ([]Issue, error) {
	issues, err := g.client.ListIssues(ctx, src.ExternalKey, since)
	if err != nil {
		return nil, err
	}
	out := make([]Issue, 0, len(issues))
	for _, i := range issues {
		out = append(out, mapIssue(i, src.ExternalKey))
	}
	return out, nil
}

// Report writes the status comment, or edits it when the item has one. A
// comment that was deleted on GitHub is written again.
func (g *GitHub) Report(ctx context.Context, src sqlcgen.Source, item sqlcgen.IncomingItem, text string) (string, error) {
	if item.StatusCommentID != nil && *item.StatusCommentID != "" {
		id, err := strconv.ParseInt(*item.StatusCommentID, 10, 64)
		if err != nil || id <= 0 {
			return "", errors.New("the stored comment ID is not a number")
		}
		err = g.client.EditComment(ctx, src.ExternalKey, id, text)
		if err == nil {
			return *item.StatusCommentID, nil
		}
		if !errors.Is(err, githubapp.ErrCommentMissing) {
			return "", err
		}
	}
	number, err := strconv.ParseInt(strings.TrimPrefix(item.NumberLabel, "#"), 10, 64)
	if err != nil || number <= 0 {
		return "", errors.New("the item has no issue number")
	}
	id, err := g.client.CreateComment(ctx, src.ExternalKey, number, text)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}

// CanRead asks GitHub for the permission of the login on the repository. The
// ID of the account must be the one of the person, so a login that another
// account took over counts for nothing.
func (g *GitHub) CanRead(ctx context.Context, repo string, who Reader) (bool, error) {
	permission, id, err := g.client.Collaborator(ctx, repo, who.Login)
	if errors.Is(err, githubapp.ErrNotInstalled) {
		return false, ErrNotInstalled
	}
	if err != nil {
		return false, err
	}
	switch permission {
	case "read", "write", "admin":
		return id > 0 && id == who.GitHubID, nil
	}
	return false, nil
}

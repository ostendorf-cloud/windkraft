// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

const (
	maxAPIBody            = 8 << 20
	maxListPages          = 30
	linearSignatureHeader = "Linear-Signature"
	// linearMaxAge is how old the timestamp of a delivery may be, and how far
	// ahead of the clock.
	linearMaxAge = 60 * time.Second
)

// linearClosedStates are the types of workflow state of an issue that is over.
var linearClosedStates = []string{"completed", "canceled", "duplicate"}

// Linear is the adapter of the issues of Linear teams, through a personal API
// key. The key needs the rights Read and Create comments.
type Linear struct {
	key    string
	secret []byte
	api    string
	client *http.Client
	now    func() time.Time
	// users is the Linear email of each GitHub login in lower case.
	users map[string]string
}

// LinearOptions are the inputs of the Linear adapter.
type LinearOptions struct {
	APIKey        string
	WebhookSecret string
	APIURL        string
	Client        *http.Client
	Now           func() time.Time
	// Users names the Linear email of each GitHub login in lower case. A person
	// without an entry may read no team.
	Users map[string]string
}

// NewLinear returns the adapter.
func NewLinear(o LinearOptions) *Linear {
	l := &Linear{key: o.APIKey, secret: []byte(o.WebhookSecret), api: o.APIURL, client: o.Client, now: o.Now, users: o.Users}
	if l.client == nil {
		l.client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if l.now == nil {
		l.now = time.Now
	}
	return l
}

// Kind implements Adapter.
func (*Linear) Kind() string { return KindLinear }

// Verify checks the hex HMAC-SHA256 of the raw body in Linear-Signature, in
// constant time, and that webhookTimestamp is at most 60 seconds off.
func (l *Linear) Verify(r *http.Request, body []byte) error {
	sum, err := hex.DecodeString(r.Header.Get(linearSignatureHeader))
	if err != nil || len(sum) == 0 {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, l.secret)
	mac.Write(body)
	if !hmac.Equal(sum, mac.Sum(nil)) {
		return ErrBadSignature
	}
	var p struct {
		Timestamp int64 `json:"webhookTimestamp"`
	}
	if err := json.Unmarshal(body, &p); err != nil || p.Timestamp == 0 {
		return ErrBadSignature
	}
	age := l.now().Sub(time.UnixMilli(p.Timestamp))
	if age > linearMaxAge || age < -linearMaxAge {
		return ErrBadSignature
	}
	return nil
}

type linearIssue struct {
	ID          string `json:"id"`
	Identifier  string `json:"identifier"`
	Number      int64  `json:"number"`
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	TeamID      string `json:"teamId"`
	ProjectID   string `json:"projectId"`
	Team        *struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	} `json:"team"`
	Project *struct {
		ID string `json:"id"`
	} `json:"project"`
	State *struct {
		Type string `json:"type"`
	} `json:"state"`
	Creator *struct {
		Email string `json:"email"`
	} `json:"creator"`
	// Labels is a list in a webhook and a connection in a query.
	Labels json.RawMessage `json:"labels"`
}

func (i linearIssue) labelNames() []string {
	var list []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(i.Labels, &list) != nil {
		var conn struct {
			Nodes []struct {
				Name string `json:"name"`
			} `json:"nodes"`
		}
		if json.Unmarshal(i.Labels, &conn) != nil {
			return nil
		}
		list = conn.Nodes
	}
	out := make([]string, 0, len(list))
	for _, l := range list {
		out = append(out, l.Name)
	}
	return out
}

func (i linearIssue) issue() Issue {
	team, project := i.TeamID, i.ProjectID
	if i.Team != nil && i.Team.ID != "" {
		team = i.Team.ID
	}
	if i.Project != nil && i.Project.ID != "" {
		project = i.Project.ID
	}
	label := i.Identifier
	if label == "" && i.Team != nil && i.Team.Key != "" {
		label = i.Team.Key + "-" + strconv.FormatInt(i.Number, 10)
	}
	if label == "" {
		label = "#" + strconv.FormatInt(i.Number, 10)
	}
	open := i.State == nil || !slices.Contains(linearClosedStates, i.State.Type)
	author := ""
	if i.Creator != nil {
		author = i.Creator.Email
	}
	return Issue{
		SourceKey: team, ProjectKey: project, ExternalID: i.ID, NumberLabel: label, URL: i.URL, Title: i.Title,
		Body: i.Description, Author: author, Labels: i.labelNames(), Open: open,
	}
}

// Parse reads a delivery of an issue: create, update and remove.
func (l *Linear) Parse(_ http.Header, body []byte) ([]Issue, error) {
	var p struct {
		Action string      `json:"action"`
		Type   string      `json:"type"`
		URL    string      `json:"url"`
		Data   linearIssue `json:"data"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("parse the delivery: %w", err)
	}
	if p.Type != "Issue" || (p.Action != "create" && p.Action != "update" && p.Action != "remove") {
		return nil, nil
	}
	if p.Data.URL == "" {
		p.Data.URL = p.URL
	}
	is := p.Data.issue()
	if p.Action == "remove" {
		is.Open = false
	}
	if is.ExternalID == "" || is.SourceKey == "" {
		return nil, nil
	}
	return []Issue{is}, nil
}

const linearListQuery = `query($filter: IssueFilter, $after: String) {
  issues(filter: $filter, first: 100, after: $after) {
    nodes { id identifier number title description url creator { email } team { id key } project { id } labels { nodes { name } } state { type } }
    pageInfo { hasNextPage endCursor }
  }
}`

// SplitKey splits the external key of a Linear source into team and project.
func SplitKey(key string) (team, project string) {
	team, project, _ = strings.Cut(key, "/")
	return team, project
}

type linearNode struct {
	ID string `json:"id"`
}

const linearAccessQuery = `query($team: ID!, $email: String!) {
  teams(filter: {id: {eq: $team}}) { nodes { id visibility members(filter: {email: {eqIgnoreCase: $email}}, first: 1) { nodes { id } } } }
  users(filter: {email: {eqIgnoreCase: $email}}) { nodes { id canAccessAnyPublicTeam } }
}`

// CanRead looks up the Linear user of the person. They may read a team they are
// a member of, and a public team unless Linear limits them to their teams, as it
// does for guests. A private or restricted team needs membership.
func (l *Linear) CanRead(ctx context.Context, externalKey string, who Reader) (bool, error) {
	email := l.users[strings.ToLower(who.Login)]
	if email == "" {
		return false, nil
	}
	team, _ := SplitKey(externalKey)
	var data struct {
		Teams struct {
			Nodes []struct {
				ID         string `json:"id"`
				Visibility string `json:"visibility"`
				Members    struct {
					Nodes []linearNode `json:"nodes"`
				} `json:"members"`
			} `json:"nodes"`
		} `json:"teams"`
		Users struct {
			Nodes []struct {
				ID                     string `json:"id"`
				CanAccessAnyPublicTeam bool   `json:"canAccessAnyPublicTeam"`
			} `json:"nodes"`
		} `json:"users"`
	}
	if err := l.query(ctx, linearAccessQuery, map[string]any{"team": team, "email": email}, &data); err != nil {
		return false, err
	}
	for _, t := range data.Teams.Nodes {
		for _, u := range data.Users.Nodes {
			member := slices.Contains(t.Members.Nodes, linearNode{ID: u.ID})
			if member || (t.Visibility == "public" && u.CanAccessAnyPublicTeam) {
				return true, nil
			}
		}
	}
	return false, nil
}

// List returns the open issues of the team, and of the project when the
// source names one, updated after the time.
func (l *Linear) List(ctx context.Context, src sqlcgen.Source, since time.Time) ([]Issue, error) {
	team, project := SplitKey(src.ExternalKey)
	filter := map[string]any{
		"team":      map[string]any{"id": map[string]any{"eq": team}},
		"updatedAt": map[string]any{"gt": since.UTC().Format(time.RFC3339)},
		"state":     map[string]any{"type": map[string]any{"nin": linearClosedStates}},
	}
	if project != "" {
		filter["project"] = map[string]any{"id": map[string]any{"eq": project}}
	}
	var out []Issue
	var after *string
	for range maxListPages {
		var data struct {
			Issues struct {
				Nodes    []linearIssue `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := l.query(ctx, linearListQuery, map[string]any{"filter": filter, "after": after}, &data); err != nil {
			return nil, err
		}
		for _, n := range data.Issues.Nodes {
			is := n.issue()
			// The issue keeps its own project, so a reconcile run of the team
			// source picks the same source as the webhook does.
			is.SourceKey = team
			out = append(out, is)
		}
		if !data.Issues.PageInfo.HasNextPage {
			break
		}
		end := data.Issues.PageInfo.EndCursor
		after = &end
	}
	return out, nil
}

// Report writes the status comment, or edits it when the item has one.
func (l *Linear) Report(ctx context.Context, _ sqlcgen.Source, item sqlcgen.IncomingItem, text string) (string, error) {
	if item.StatusCommentID != nil && *item.StatusCommentID != "" {
		var out struct {
			CommentUpdate struct {
				Success bool `json:"success"`
			} `json:"commentUpdate"`
		}
		err := l.query(ctx, `mutation($id: String!, $body: String!) { commentUpdate(id: $id, input: {body: $body}) { success } }`,
			map[string]any{"id": *item.StatusCommentID, "body": text}, &out)
		if err == nil && !out.CommentUpdate.Success {
			err = errors.New("Linear did not update the comment")
		}
		return *item.StatusCommentID, err
	}
	var out struct {
		CommentCreate struct {
			Success bool `json:"success"`
			Comment struct {
				ID string `json:"id"`
			} `json:"comment"`
		} `json:"commentCreate"`
	}
	err := l.query(ctx, `mutation($issue: String!, $body: String!) { commentCreate(input: {issueId: $issue, body: $body}) { success comment { id } } }`,
		map[string]any{"issue": item.ExternalID, "body": text}, &out)
	if err != nil {
		return "", err
	}
	if !out.CommentCreate.Success || out.CommentCreate.Comment.ID == "" {
		return "", errors.New("Linear did not create the comment")
	}
	return out.CommentCreate.Comment.ID, nil
}

// query sends one GraphQL request. The key is sent as it is, without a scheme.
func (l *Linear) query(ctx context.Context, q string, vars map[string]any, out any) error {
	raw, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.api, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", l.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "windkraft")
	resp, err := l.client.Do(req)
	if err != nil {
		return fmt.Errorf("call Linear: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &envelope)
	switch {
	case len(envelope.Errors) > 0:
		return fmt.Errorf("Linear answered %d with an error: %s", resp.StatusCode, envelope.Errors[0].Message)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("Linear answered %d", resp.StatusCode)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("decode the answer: %w", err)
	}
	return nil
}

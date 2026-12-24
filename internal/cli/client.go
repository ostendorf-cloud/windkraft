// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const (
	// requestTimeout bounds one call to the server.
	requestTimeout = 30 * time.Second
	// maxResponse bounds what the client reads of an answer.
	maxResponse = 16 << 20
	// pageSize is the page size the client asks for: the most the API allows.
	pageSize = 200
)

// errSamePage ends a walk through a list that would never end.
var errSamePage = errors.New("the server returned the same page twice, so the search is incomplete")

// Client calls the API with an API token.
type Client struct {
	base  string
	token Secret
	http  *http.Client
	agent string
	// reason says why a write happens. The token of the orchestrator needs it.
	reason string
	// message is the message of a person a write answers.
	message string
}

// Server is the address of the server the client talks to.
func (c *Client) Server() string { return c.base }

// NewClient builds a client for the settings. userAgent names the program.
func NewClient(cfg Config, userAgent string) *Client {
	return &Client{
		base: cfg.Server, token: cfg.Token, agent: userAgent,
		http: &http.Client{
			// Closing the idle connections of the shared transport, as
			// httptest.Server.Close does, can break a request of this client.
			Transport: http.DefaultTransport.(*http.Transport).Clone(),
			Timeout:   requestTimeout,
			// A redirect would carry the token to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// ProblemError is an error answer of the server.
type ProblemError struct {
	Status int
	Code   gen.ErrorCode
	Title  string
	Detail string
	Fields []gen.FieldError
	// Tasks are the tasks the problem is about.
	Tasks []gen.ProblemTask
}

// Error describes the problem on one line.
func (e *ProblemError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "the server answered %d %s", e.Status, e.Code)
	if e.Title != "" {
		b.WriteString(": " + e.Title)
	}
	if e.Detail != "" {
		b.WriteString(". " + e.Detail)
	}
	for _, f := range e.Fields {
		fmt.Fprintf(&b, "; %s: %s", f.Field, f.Code)
	}
	if e.Status == http.StatusUnauthorized {
		b.WriteString(". The token is not valid, expired or revoked")
	}
	return b.String()
}

// do sends a request and decodes a JSON answer into out, when out is not nil.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	data, _, err := c.send(ctx, method, path, query, body, maxResponse)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("the answer of the server is not valid: %w", err)
	}
	return nil
}

// yamlBody is a request body that is sent as it is, as YAML.
type yamlBody []byte

// send sends a request and returns the body and the headers of a successful
// answer. It reads at most limit bytes of the body.
func (c *Client) send(ctx context.Context, method, path string, query url.Values, body any, limit int64) ([]byte, http.Header, error) {
	target := c.base + "/v1" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	contentType := "application/json"
	switch b := body.(type) {
	case nil:
	case yamlBody:
		reader, contentType = bytes.NewReader(b), "application/yaml"
	case rawBody:
		reader, contentType = bytes.NewReader(b), "application/octet-stream"
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("encode the request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, nil, fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+string(c.token))
	req.Header.Set("Accept", "application/json, application/problem+json")
	req.Header.Set("User-Agent", c.agent)
	if method != http.MethodGet {
		if err := c.setReason(ctx, req); err != nil {
			return nil, nil, err
		}
		c.setMessage(ctx, req)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The error of the http package names the URL and never a header.
		return nil, nil, &UnreachableError{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, &UnreachableError{Err: fmt.Errorf("read the answer: %w", err)}
	}
	if int64(len(data)) > limit {
		return nil, nil, errors.New("the answer of the server is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil, problemOf(resp.StatusCode, data)
	}
	// Only the orchestrator is answered with a proposal: the write it asked
	// for has not happened.
	if resp.StatusCode == http.StatusAccepted && c.orchestrates() {
		var entry gen.OrchestratorLogEntry
		if err := json.Unmarshal(data, &entry); err != nil {
			return nil, nil, fmt.Errorf("the answer of the server is not valid: %w", err)
		}
		return nil, nil, &ProposedError{Entry: entry}
	}
	return data, resp.Header, nil
}

// problemOf turns an error answer into an error. An answer that is no problem
// document, for example from a proxy, yields the status alone.
func problemOf(status int, data []byte) error {
	var p gen.Problem
	if err := json.Unmarshal(data, &p); err != nil || p.Code == "" {
		return &ProblemError{Status: status, Title: http.StatusText(status)}
	}
	e := &ProblemError{Status: status, Code: p.Code, Title: p.Title}
	if p.Detail != nil {
		e.Detail = *p.Detail
	}
	if p.Errors != nil {
		e.Fields = *p.Errors
	}
	if p.Tasks != nil {
		e.Tasks = *p.Tasks
	}
	return e
}

// TaskFilter narrows ListTasks.
type TaskFilter struct {
	ProjectID *uuid.UUID
	States    []gen.TaskState
	// StepStatuses narrows active tasks by what happens in their step.
	StepStatuses []gen.StepStatus
	// Release is next or a version, or empty for every task.
	Release string
	// Search is the words to search for, or empty for no search.
	Search string
}

func (f TaskFilter) query(limit int, cursor string) url.Values {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if f.ProjectID != nil {
		q.Set("project_id", f.ProjectID.String())
	}
	if len(f.States) > 0 {
		states := make([]string, len(f.States))
		for i, s := range f.States {
			states[i] = string(s)
		}
		q.Set("state", strings.Join(states, ","))
	}
	if len(f.StepStatuses) > 0 {
		statuses := make([]string, len(f.StepStatuses))
		for i, s := range f.StepStatuses {
			statuses[i] = string(s)
		}
		q.Set("step_status", strings.Join(statuses, ","))
	}
	if f.Release != "" {
		q.Set("release", f.Release)
	}
	if f.Search != "" {
		q.Set("q", f.Search)
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

// ParseStepStatus reads one step status of a task.
func ParseStepStatus(v string) (gen.StepStatus, error) {
	switch s := gen.StepStatus(strings.ToLower(strings.TrimSpace(v))); s {
	case gen.StepStatusWaiting, gen.StepStatusRunning, gen.StepStatusWaitingForPerson, gen.StepStatusChecking:
		return s, nil
	default:
		return "", fmt.Errorf("%q is not a step status: use waiting, running, waiting_for_person or checking", v)
	}
}

// ListTasks returns at most limit tasks, newest first, or with a search in its
// order.
func (c *Client) ListTasks(ctx context.Context, f TaskFilter, limit int) ([]gen.TaskSummary, error) {
	var out []gen.TaskSummary
	cursor := ""
	for len(out) < limit {
		var page gen.TaskList
		if err := c.do(ctx, http.MethodGet, "/tasks", f.query(min(limit-len(out), pageSize), cursor), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CreateTask files a task.
func (c *Client) CreateTask(ctx context.Context, in gen.TaskCreate) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks", nil, in, &out)
	return out, err
}

// SimilarTasks returns the open tasks with a title similar to title, the most
// alike first, with closed also the closed ones that take repeats. A nil project
// means every project.
func (c *Client) SimilarTasks(ctx context.Context, title string, project *uuid.UUID, closed bool) ([]gen.SimilarTask, error) {
	query := url.Values{"title": {title}}
	if closed {
		query.Set("closed", "true")
	}
	if project != nil {
		query.Set("project_id", project.String())
	}
	var out gen.SimilarTaskList
	err := c.do(ctx, http.MethodGet, "/tasks/similar", query, nil, &out)
	return out.Items, err
}

// GetTask returns one task by its ID.
func (c *Client) GetTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodGet, "/tasks/"+id.String(), nil, nil, &out)
	return out, err
}

// FindTask returns the task a person names by ID or by number. It sends a
// number as the search of the list, which puts the task with that number first.
// Tasks that only hold the digits in their text are passed over. A server
// without the search ignores it, so the client walks the list, newest first,
// until it finds the number.
func (c *Client) FindTask(ctx context.Context, ref string) (gen.Task, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetTask(ctx, id)
	}
	number, err := strconv.Atoi(ref)
	if err != nil || number < 1 {
		return gen.Task{}, fmt.Errorf("%q is neither a task ID nor a task number", ref)
	}
	filter := TaskFilter{Search: strconv.Itoa(number)}
	cursor := ""
	for {
		var page gen.TaskList
		if err := c.do(ctx, http.MethodGet, "/tasks", filter.query(pageSize, cursor), nil, &page); err != nil {
			return gen.Task{}, err
		}
		for _, t := range page.Items {
			if t.Number == number {
				return c.GetTask(ctx, t.Id)
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		if *page.NextCursor == cursor {
			return gen.Task{}, errSamePage
		}
		cursor = *page.NextCursor
	}
	return gen.Task{}, fmt.Errorf("no task with the number %d", number)
}

// RespondToTask answers the human step the task waits on and returns the
// task after the move.
func (c *Client) RespondToTask(ctx context.Context, id uuid.UUID, in gen.HumanResponse) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/respond", nil, in, &out)
	return out, err
}

// ListComments returns all comments of a task, oldest first.
func (c *Client) ListComments(ctx context.Context, id uuid.UUID) ([]gen.Comment, error) {
	var out []gen.Comment
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.CommentList
		if err := c.do(ctx, http.MethodGet, "/tasks/"+id.String()+"/comments", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// CreateComment writes a comment on a task.
func (c *Client) CreateComment(ctx context.Context, id uuid.UUID, body string) (gen.Comment, error) {
	var out gen.Comment
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/comments", nil, gen.CommentCreate{Body: body}, &out)
	return out, err
}

// MoveTask moves a task in needs_attention to a step.
func (c *Client) MoveTask(ctx context.Context, id uuid.UUID, stepKey string) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/move", nil, gen.TaskMove{StepKey: stepKey}, &out)
	return out, err
}

// RebindTask moves a task in needs_attention to another runner. A nil runner
// lets the scheduler choose, so the body leaves out runner_id.
func (c *Client) RebindTask(ctx context.Context, id uuid.UUID, runnerID *uuid.UUID) (gen.Task, error) {
	body := map[string]any{}
	if runnerID != nil {
		body["runner_id"] = runnerID.String()
	}
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/rebind", nil, body, &out)
	return out, err
}

// ListRunners returns all runners, following the cursor.
func (c *Client) ListRunners(ctx context.Context) ([]gen.Runner, error) {
	var out []gen.Runner
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.RunnerList
		if err := c.do(ctx, http.MethodGet, "/runners", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// DeleteRunner deletes a runner. discardUnpushed confirms that commits of its
// tasks that were never pushed may be lost.
func (c *Client) DeleteRunner(ctx context.Context, id uuid.UUID, discardUnpushed bool) error {
	var q url.Values
	if discardUnpushed {
		q = url.Values{"discard_unpushed": {"true"}}
	}
	return c.do(ctx, http.MethodDelete, "/runners/"+id.String(), q, nil, nil)
}

// TaskList names the tasks of a problem, for example `#4, #9`.
func (e *ProblemError) TaskList() string {
	numbers := make([]string, len(e.Tasks))
	for i, t := range e.Tasks {
		numbers[i] = "#" + strconv.Itoa(t.Number)
	}
	return strings.Join(numbers, ", ")
}

// FindRunner returns the ID of the runner a person names by ID or by exact
// name. An ID passes through without a lookup. A name must match exactly one
// runner.
func (c *Client) FindRunner(ctx context.Context, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	runners, err := c.ListRunners(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	var found []uuid.UUID
	for _, r := range runners {
		if r.Name == ref {
			found = append(found, r.Id)
		}
	}
	switch len(found) {
	case 0:
		return uuid.Nil, fmt.Errorf("no runner with the name %q", ref)
	case 1:
		return found[0], nil
	default:
		return uuid.Nil, fmt.Errorf("%d runners have the name %q: use the ID", len(found), ref)
	}
}

// PassOnTask passes an item of the orchestrator to a person.
// level may be empty: only the orchestrator sends one.
func (c *Client) PassOnTask(ctx context.Context, id uuid.UUID, reason string, level gen.NotificationLevel) (gen.Task, error) {
	body := gen.TaskPassOn{Reason: reason}
	if level != "" {
		body.Level = &level
	}
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/pass-on", nil, body, &out)
	return out, err
}

// HoldTask holds a waiting task. until is a task it waits for, or nil.
func (c *Client) HoldTask(ctx context.Context, id uuid.UUID, reason string, until *uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/hold", nil, gen.TaskHoldCreate{Reason: reason, UntilTaskId: until}, &out)
	return out, err
}

// EndTaskHold ends the hold of a task.
func (c *Client) EndTaskHold(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodDelete, "/tasks/"+id.String()+"/hold", nil, nil, &out)
	return out, err
}

// SetTaskLevel says how urgent the item of a task is. Only the token of the
// orchestrator may.
func (c *Client) SetTaskLevel(ctx context.Context, id uuid.UUID, level gen.NotificationLevel) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPut, "/tasks/"+id.String()+"/level", nil, gen.TaskLevelSet{Level: level}, &out)
	return out, err
}

// ParseLevel reads a level of urgency.
func ParseLevel(s string) (gen.NotificationLevel, error) {
	level := gen.NotificationLevel(strings.TrimSpace(s))
	if !level.Valid() {
		return "", fmt.Errorf("%q is not a level: use normal, important or urgent", s)
	}
	return level, nil
}

// RetryTask runs the step of a task in needs_attention again.
func (c *Client) RetryTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/retry", nil, nil, &out)
	return out, err
}

// AcknowledgeTask marks a finished task as seen. The call is idempotent.
func (c *Client) AcknowledgeTask(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/acknowledge", nil, nil, nil)
}

// AcknowledgeAllInboxDone marks all finished tasks as seen.
func (c *Client) AcknowledgeAllInboxDone(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/inbox/done/acknowledge", nil, nil, nil)
}

// CancelTask cancels a task.
func (c *Client) CancelTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	return c.CancelTaskWithReason(ctx, id, nil)
}

// CancelTaskWithReason cancels a task and says why. A nil reason sends no body.
func (c *Client) CancelTaskWithReason(ctx context.Context, id uuid.UUID, reason *gen.CancelReason) (gen.Task, error) {
	var body any
	if reason != nil {
		body = gen.TaskCancel{Reason: reason}
	}
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/cancel", nil, body, &out)
	return out, err
}

// UpdateTask changes the title, the description or the priority of a task.
func (c *Client) UpdateTask(ctx context.Context, id uuid.UUID, in gen.TaskUpdate) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPatch, "/tasks/"+id.String(), nil, in, &out)
	return out, err
}

// DeferTask parks a task in the backlog.
func (c *Client) DeferTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/defer", nil, nil, &out)
	return out, err
}

// ActivateTask starts a task from the backlog.
func (c *Client) ActivateTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/activate", nil, nil, &out)
	return out, err
}

// ListInbox returns at most limit items that wait for a person or the
// orchestrator, across all projects, in the order of the server.
func (c *Client) ListInbox(ctx context.Context, limit int, audience string) ([]gen.InboxItem, error) {
	var out []gen.InboxItem
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}, "audience": {audience}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.InboxList
		if err := c.do(ctx, http.MethodGet, "/inbox", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

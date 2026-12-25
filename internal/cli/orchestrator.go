// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	// reasonHeader says why the orchestrator does something.
	reasonHeader = "Windkraft-Log-Reason"
	// maxReason is the most characters the server takes as a reason.
	maxReason = 1000
)

var (
	// ErrReasonRequired says that a write with the token of the orchestrator
	// has no reason.
	ErrReasonRequired = errors.New("a change with the token of the orchestrator needs a log reason: --log-reason, or log_reason in a tool call")
	// ErrReasonInvalid says that a reason cannot be sent.
	ErrReasonInvalid = fmt.Errorf("the log reason is one line of at most %d characters", maxReason)
)

// ProposedError says that a write was not performed: it waits for a person.
type ProposedError struct {
	Entry gen.OrchestratorLogEntry
}

// Error describes the proposal on one line.
func (e *ProposedError) Error() string {
	return fmt.Sprintf("the action waits for a person: entry %s of the log of the orchestrator", e.Entry.Id)
}

type reasonKey struct{}

// ContextWithReason returns a context that gives the calls made with it their
// reason.
func ContextWithReason(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, reasonKey{}, reason)
}

// WithReason sets the reason of the writes of the client and returns it.
func (c *Client) WithReason(reason string) *Client {
	c.reason = reason
	return c
}

// PassOnLogReason turns the text passed on with an item into its log reason. The
// text may have several lines and a header may not, so all white space becomes
// single spaces. Other control characters are dropped, because a header cannot
// hold them either.
func PassOnLogReason(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
}

// Orchestrates reports whether the client holds the token of the orchestrator.
func (c *Client) Orchestrates() bool { return c.orchestrates() }

func (c *Client) orchestrates() bool {
	return strings.HasPrefix(string(c.token), token.OrchestratorPrefix)
}

// setReason adds the reason to a write. The orchestrator is refused here, so
// that a call without one never reaches the server.
func (c *Client) setReason(ctx context.Context, req *http.Request) error {
	reason := c.reason
	if v, ok := ctx.Value(reasonKey{}).(string); ok && strings.TrimSpace(v) != "" {
		reason = v
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		if c.orchestrates() {
			return ErrReasonRequired
		}
		return nil
	}
	if !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > maxReason || strings.ContainsAny(reason, "\r\n\x00") {
		return ErrReasonInvalid
	}
	req.Header.Set(reasonHeader, reason)
	return nil
}

// GetOrchestrator returns the mode, the authority and the token of the
// orchestrator, without the token value.
func (c *Client) GetOrchestrator(ctx context.Context) (gen.Orchestrator, error) {
	var out gen.Orchestrator
	err := c.do(ctx, http.MethodGet, "/orchestrator", nil, nil, &out)
	return out, err
}

// OrchestratorLogFilter narrows ListOrchestratorLog. An empty value takes all.
type OrchestratorLogFilter struct {
	State string
	Key   string
}

// ListOrchestratorLog returns at most limit entries of the log, newest first.
func (c *Client) ListOrchestratorLog(ctx context.Context, f OrchestratorLogFilter, limit int) ([]gen.OrchestratorLogEntry, error) {
	var out []gen.OrchestratorLogEntry
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		for name, value := range map[string]string{"state": f.State, "key": f.Key, "cursor": cursor} {
			if value != "" {
				q.Set(name, value)
			}
		}
		var page gen.OrchestratorLogList
		if err := c.do(ctx, http.MethodGet, "/orchestrator/log", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	return out, nil
}

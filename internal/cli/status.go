// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// The sizes of the lists in a status. They keep the answer small: a status is
// the question a cheap session asks often.
const (
	statusInbox       = 10
	statusDone        = 5
	statusInitiatives = 20
)

// statusStates are the states of an initiative that still need a look.
var statusStates = []gen.InitiativeState{
	gen.InitiativeStateAsking, gen.InitiativeStateConceptReady, gen.InitiativeStateWaitingForOwner, gen.InitiativeStateBuilding,
}

// Status is the short answer to "what needs me?". It holds counts and short
// items, never a description or a round.
type Status struct {
	// Instance is the label of the server, left out without one.
	Instance *StatusInstance `json:"instance,omitempty"`
	// Blockers is what a person must change before runs start. A server older than the list
	// leaves it out.
	Blockers *[]gen.RunBlocker `json:"blockers,omitempty"`
	NeedsYou StatusNeedsYou    `json:"needs_you"`
	// Running are the active tasks with a running run or check.
	Running int `json:"running"`
	// WaitingForSlot are the active tasks that wait for a free slot.
	WaitingForSlot int                `json:"waiting_for_slot"`
	DoneUnseen     StatusDone         `json:"done_unseen"`
	Initiatives    []StatusInitiative `json:"initiatives"`
}

// StatusInstance is the label an operator gave a server, and its color.
type StatusInstance struct {
	Label string `json:"label"`
	Color string `json:"color"`
}

// instance reads the label of the server. A server without the operation and
// every failure count as no label: the label must not break a status.
func (c *Client) instance(ctx context.Context) *StatusInstance {
	var in gen.Instance
	if err := c.do(ctx, http.MethodGet, "/instance", nil, nil, &in); err != nil || in.Label == nil || *in.Label == "" {
		return nil
	}
	out := &StatusInstance{Label: *in.Label}
	if in.Color != nil {
		out.Color = string(*in.Color)
	}
	return out
}

// StatusNeedsYou are the tasks that wait for a person.
type StatusNeedsYou struct {
	Total int               `json:"total"`
	Items []StatusNeedsItem `json:"items"`
}

// StatusNeedsItem is one task that waits for a person.
type StatusNeedsItem struct {
	Audience         gen.AttentionAudience `json:"audience"`
	EscalationReason *string               `json:"escalation_reason,omitempty"`
	Number           int                   `json:"number"`
	Title            string                `json:"title"`
	Project          string                `json:"project"`
	Reason           string                `json:"reason"`
	HumanKind        string                `json:"human_kind,omitempty"`
	WaitingSince     time.Time             `json:"waiting_since"`
}

// StatusDone are the finished tasks the person has not seen.
type StatusDone struct {
	Total int              `json:"total"`
	Items []StatusDoneItem `json:"items"`
}

// StatusDoneItem is one finished task.
type StatusDoneItem struct {
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Project string    `json:"project"`
	DoneAt  time.Time `json:"done_at"`
}

// StatusInitiative is one initiative in an open state.
type StatusInitiative struct {
	Number          int       `json:"number"`
	Title           string    `json:"title"`
	State           string    `json:"state"`
	CurrentVersion  *int      `json:"current_version"`
	ApprovedVersion *int      `json:"approved_version"`
	StateChangedAt  time.Time `json:"state_changed_at"`
}

// Status asks the server six small questions, one after the other: the inbox, the finished
// tasks, the initiatives in an open state, the scheduler, the label of the instance and what
// blocks runs.
func (c *Client) Status(ctx context.Context) (Status, error) {
	out := Status{
		NeedsYou:    StatusNeedsYou{Items: []StatusNeedsItem{}},
		DoneUnseen:  StatusDone{Items: []StatusDoneItem{}},
		Initiatives: []StatusInitiative{},
	}
	var inbox gen.InboxList
	if err := c.do(ctx, http.MethodGet, "/inbox", url.Values{"limit": {strconv.Itoa(statusInbox)}, "audience": {"owner"}}, nil, &inbox); err != nil {
		return Status{}, err
	}
	out.NeedsYou.Total = inbox.Total
	for _, i := range inbox.Items {
		item := StatusNeedsItem{
			Audience: i.Audience, EscalationReason: i.Task.EscalationReason,
			Number: i.Task.Number, Title: i.Task.Title, Project: i.ProjectName,
			Reason: string(i.Reason), WaitingSince: i.WaitingSince,
		}
		switch {
		case i.HumanKind != nil:
			item.HumanKind = string(*i.HumanKind)
		case i.Reason == gen.InboxReasonNeedsAttention && i.Task.AttentionReason != nil:
			item.Reason += "/" + string(*i.Task.AttentionReason)
		}
		out.NeedsYou.Items = append(out.NeedsYou.Items, item)
	}
	var done gen.InboxDoneList
	if err := c.do(ctx, http.MethodGet, "/inbox/done", url.Values{"limit": {strconv.Itoa(statusDone)}}, nil, &done); err != nil {
		return Status{}, err
	}
	out.DoneUnseen.Total = done.Total
	for _, d := range done.Items {
		out.DoneUnseen.Items = append(out.DoneUnseen.Items, StatusDoneItem{
			Number: d.Task.Number, Title: d.Task.Title, Project: d.ProjectName, DoneAt: d.DoneAt,
		})
	}
	var inits gen.InitiativeList
	q := InitiativeFilter{States: statusStates}.query(statusInitiatives, "")
	if err := c.do(ctx, http.MethodGet, "/initiatives", q, nil, &inits); err != nil {
		return Status{}, err
	}
	for _, i := range inits.Items {
		out.Initiatives = append(out.Initiatives, StatusInitiative{
			Number: i.Number, Title: i.Title, State: string(i.State),
			CurrentVersion: i.CurrentVersion, ApprovedVersion: i.ApprovedVersion, StateChangedAt: i.StateChangedAt,
		})
	}
	var scheduler gen.Scheduler
	if err := c.do(ctx, http.MethodGet, "/scheduler", nil, nil, &scheduler); err != nil {
		return Status{}, err
	}
	out.Running, out.WaitingForSlot = scheduler.RunningTasks, scheduler.Waiting
	out.Instance = c.instance(ctx)
	var blockers gen.RunBlockerList
	var problem *ProblemError
	switch err := c.do(ctx, http.MethodGet, "/run-blockers", nil, nil, &blockers); {
	case err == nil:
		out.Blockers = &blockers.Items
	// A newer command line tool can meet an older server, which does not know the list.
	case !errors.As(err, &problem) || problem.Status != http.StatusNotFound:
		return Status{}, err
	}
	return out, nil
}

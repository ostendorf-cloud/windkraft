// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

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

// StatusNeedsYou is what waits for a person.
type StatusNeedsYou struct {
	Total int               `json:"total"`
	Items []StatusNeedsItem `json:"items"`
}

// StatusNeedsItem is one item of the inbox: a waiting task or an open proposal
// of the orchestrator.
type StatusNeedsItem struct {
	Audience gen.AttentionAudience `json:"audience"`
	// PersonReason says why the item needs a person, and PassedOnReason what
	// the one who passed it on wrote.
	PersonReason   *gen.PersonReason `json:"person_reason,omitempty"`
	PassedOnReason *string           `json:"passed_on_reason,omitempty"`
	// Number, Title and Project are empty for a proposal without a task.
	Number  int    `json:"number,omitempty"`
	Title   string `json:"title,omitempty"`
	Project string `json:"project,omitempty"`
	// Priority and PriorityGroup of the task explain the place in the order. The
	// group is null without priority groups and without a task.
	Priority      gen.Priority            `json:"priority,omitempty"`
	PriorityGroup *gen.PriorityGroupPlace `json:"priority_group"`
	Reason        string                  `json:"reason"`
	HumanKind     string                  `json:"human_kind,omitempty"`
	WaitingSince  time.Time               `json:"waiting_since"`
	// Proposal is set for a proposal of the orchestrator.
	Proposal *StatusProposal `json:"proposal,omitempty"`
	// OpenProposals counts the proposals the row of a task stands for.
	OpenProposals int `json:"open_proposals,omitempty"`
}

// StatusProposal is what the orchestrator proposes.
type StatusProposal struct {
	ID        uuid.UUID `json:"id"`
	Operation string    `json:"operation"`
	// Reason is the text of the orchestrator.
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

// ProposalNote says where a proposal is decided.
const ProposalNote = "Only the web app can accept or decline a proposal."

// NeedsItem is the short form of an item of the inbox.
func NeedsItem(i gen.InboxItem) StatusNeedsItem {
	out := StatusNeedsItem{Audience: i.Audience, Reason: string(i.Reason), WaitingSince: i.WaitingSince}
	if i.Task != nil {
		out.Number, out.Title = i.Task.Number, i.Task.Title
		out.Priority, out.PriorityGroup = i.Task.Priority, i.Task.PriorityGroup
	}
	if i.ProjectName != nil {
		out.Project = *i.ProjectName
	}
	if p := i.Proposal; p != nil {
		out.Proposal = &StatusProposal{ID: p.Id, Operation: p.Operation, Reason: p.Reason, Note: ProposalNote}
		return out
	}
	out.OpenProposals = i.OpenProposals
	if i.Task == nil {
		return out
	}
	out.PersonReason, out.PassedOnReason = i.Task.PersonReason, i.Task.PassedOnReason
	switch {
	case i.HumanKind != nil:
		out.HumanKind = string(*i.HumanKind)
	case i.Reason == gen.InboxReasonNeedsAttention && i.Task.AttentionReason != nil:
		out.Reason += "/" + string(*i.Task.AttentionReason)
	}
	return out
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
	if err := c.do(ctx, http.MethodGet, "/inbox", url.Values{"limit": {strconv.Itoa(statusInbox)}, "audience": {"person"}}, nil, &inbox); err != nil {
		return Status{}, err
	}
	out.NeedsYou.Total = inbox.Total
	for _, i := range inbox.Items {
		out.NeedsYou.Items = append(out.NeedsYou.Items, NeedsItem(i))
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

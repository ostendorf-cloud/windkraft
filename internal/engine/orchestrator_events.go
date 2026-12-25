// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The kinds of what wakes a turn of the built-in orchestrator, as
// orchestrator_events stores them.
const (
	WakeMessage       = "message"
	WakePersonDecided = "person_decided"
	WakeTaskWaiting   = "task_waiting"
	WakeTaskAttention = "task_attention"
	WakeTaskDone      = "task_done"
	WakeTaskCanceled  = "task_canceled"
	WakeRunSlow       = "run_slow"
	WakeReleaseDone   = "release_done"
	WakeReleaseHeld   = "release_held"
	WakeTime          = "time"
	WakeFallback      = "fallback"
	// WakeRoundEnded: a round of opinions the orchestrator asked for ended.
	WakeRoundEnded = "round_ended"
	// WakeReleasePublished: a version was published for the first time.
	WakeReleasePublished = "release_published"
	// WakeFreeSlots: runner slots are free and the backlog has a task the
	// orchestrator may start.
	WakeFreeSlots = "free_slots"
)

// WakeWindow is how long a change of a task waits, so that what follows it goes
// into the same turn.
const WakeWindow = 60 * time.Second

// WakeEvent is one thing that wakes a turn.
type WakeEvent struct {
	Kind string
	// TaskID, RunID, MessageID, EntryID and ProjectID name the object.
	TaskID    *uuid.UUID
	RunID     *uuid.UUID
	MessageID *uuid.UUID
	EntryID   *uuid.UUID
	ProjectID *uuid.UUID
	RoundID   *uuid.UUID
	Release   string
	// Detail is a line for the brief.
	Detail string
	// Object tells an object apart that no ID above names, such as a question.
	Object string
	// Delay is how long the event waits before it is due.
	Delay time.Duration
}

// dedupe names the kind and the object: an open event of both exists once. The
// object is the narrowest one: two entries of one task are two objects.
func (e WakeEvent) dedupe() string {
	key := e.Kind + ":" + e.Object
	// Accepting an entry and taking it back are two decisions on one object, so
	// what a person decided is told apart by what it says.
	if e.Kind == WakePersonDecided {
		sum := sha256.Sum256([]byte(e.Detail))
		key += ":" + hex.EncodeToString(sum[:8])
	}
	for _, id := range []*uuid.UUID{e.RoundID, e.EntryID, e.MessageID, e.RunID, e.TaskID, e.ProjectID} {
		if id != nil {
			return key + ":" + id.String() + ":" + e.Release
		}
	}
	return key
}

// WakeOrchestrator writes an event in the transaction of the change it reports.
// While the orchestrator is off it writes nothing.
func (t *Tx) WakeOrchestrator(ctx context.Context, e WakeEvent) error {
	o, err := t.q.GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode == string(gen.ModeOff) {
		return nil
	}
	p := sqlcgen.InsertOrchestratorEventParams{
		Kind: e.Kind, TaskID: e.TaskID, RunID: e.RunID, MessageID: e.MessageID, EntryID: e.EntryID, ProjectID: e.ProjectID,
		OpinionRoundID: e.RoundID, Dedupe: e.dedupe(), DueAt: t.s.now().Add(e.Delay),
	}
	if e.Release != "" {
		p.Release = &e.Release
	}
	if e.Detail != "" {
		// What a person decided is stored whole: the contract bounds it.
		d := strings.ReplaceAll(e.Detail, "\x00", "")
		if e.Kind != WakePersonDecided {
			d = bound(d)
		}
		p.Detail = &d
	}
	if err := t.q.InsertOrchestratorEvent(ctx, p); err != nil {
		return fmt.Errorf("write an event for the orchestrator: %w", err)
	}
	if e.Delay == 0 {
		t.After(func(context.Context) { t.s.Wake() })
	}
	return nil
}

// wakeForChange writes what a transition of a task means for the orchestrator.
// What it did itself wakes nobody.
func (t *Tx) wakeForChange(ctx context.Context, before Task, cmd Command, c Change) error {
	if cmd.Orchestrator {
		return nil
	}
	after := c.Task
	id := after.ID
	var events []WakeEvent
	if r := c.Effects.CloseRequest; r != nil && r.UserID != nil && !r.ByOrchestrator && r.Resolution == "answered" {
		events = append(events, WakeEvent{Kind: WakePersonDecided, TaskID: &id, Detail: "A person answered the task."})
	}
	switch {
	case before.State != StateDone && after.State == StateDone:
		events = append(events, WakeEvent{Kind: WakeTaskDone, TaskID: &id, Delay: WakeWindow})
	case before.State != StateCanceled && after.State == StateCanceled && cmd.UserID != nil:
		events = append(events, WakeEvent{Kind: WakeTaskCanceled, TaskID: &id, Delay: WakeWindow})
	case inInbox(after) && after.AttentionAudience == gen.AttentionAudienceOrchestrator &&
		(!inInbox(before) || before.AttentionAudience != after.AttentionAudience || c.Effects.OpenRequest != nil ||
			!sameTime(before.AttentionAt, after.AttentionAt)):
		kind := WakeTaskWaiting
		if after.State == StateNeedsAttention {
			kind = WakeTaskAttention
		}
		events = append(events, WakeEvent{Kind: kind, TaskID: &id, Delay: WakeWindow})
	}
	for _, e := range events {
		if err := t.WakeOrchestrator(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

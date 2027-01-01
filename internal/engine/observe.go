// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Observer receives the events the domain metrics count. A nil Observer does
// nothing. Every method is called after the commit and must not block.
type Observer interface {
	// RunEnded is called once for a run that ended. The state is the final
	// state of the run and d the time from its start, or from its creation when
	// it never started.
	RunEnded(agentType, state string, d time.Duration)
	// RunStarted is called when a run was created for a waiting task. queueWait
	// is the time the task waited, counted from the start of the wait.
	RunStarted(agentType string, queueWait time.Duration)
	// PersonWaitEnded is called when a request that waited for a person was
	// closed. resolution is answered or canceled and d the time it waited for a
	// person, without the time it waited for the orchestrator. A request that
	// never was a person's is not reported.
	PersonWaitEnded(resolution string, d time.Duration)
}

// ReturnObserver is the part of an Observer that counts the rework rounds.
type ReturnObserver interface {
	// TaskReturned is called for a result that sends a task back to an earlier
	// step. reason is one of the values of gen.ReturnReason.
	TaskReturned(reason string)
}

// Alert events.
const (
	AlertTaskNeedsAttention = "task_needs_attention"
	AlertTaskWaitingTooLong = "task_waiting_too_long"
	AlertNoRunnerConnected  = "no_runner_connected"
	AlertRunnerNotReady     = "runner_not_ready"
	AlertRunnerDisconnected = "runner_disconnected"
	// AlertRentalKept: the end of a rental is stuck, so its server still costs money.
	AlertRentalKept = "rental_kept"
)

// Alert statuses and severities.
const (
	AlertFiring   = "firing"
	AlertResolved = "resolved"

	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Alert is a message for an operator.
type Alert struct {
	Event    string
	Status   string
	Severity string
	Message  string
	// TaskID, TaskNumber and ProjectID are set when the alert is about a task.
	TaskID     *uuid.UUID
	TaskNumber int64
	ProjectID  *uuid.UUID
	RunID      *uuid.UUID
	RunnerID   *uuid.UUID
	// Reason is the attention reason of task_needs_attention and the cause of
	// runner_not_ready.
	Reason     string
	OccurredAt time.Time
}

// Alerter sends alerts. A nil Alerter does nothing. Alert is called after the
// commit or from the scheduler and must not block.
type Alerter interface {
	Alert(ctx context.Context, a Alert)
}

// Alert sends an alarm after the commit. Without an alerter it does nothing.
func (t *Tx) Alert(a Alert) {
	alerter := t.s.alerter
	if alerter == nil {
		return
	}
	t.After(func(ctx context.Context) { alerter.Alert(ctx, a) })
}

// endRun ends a run and queues the observation of its end for after the
// commit. A run that ended already gives no error and no observation.
func (t *Tx) endRun(ctx context.Context, p sqlcgen.EndRunParams) error {
	row, err := t.q.EndRun(ctx, p)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("end run: %w", err)
	}
	if obs := t.s.observer; obs != nil && row.EndedAt != nil {
		from := row.CreatedAt
		if row.StartedAt != nil {
			from = *row.StartedAt
		}
		d := max(row.EndedAt.Sub(from), 0)
		agentType, state := row.AgentType, row.State
		t.After(func(context.Context) { obs.RunEnded(agentType, state, d) })
	}
	return nil
}

// unsentDetail is the detail of a run whose start frame could not be sent.
const unsentDetail = "The start frame could not be sent."

// endUnsentRun ends a run whose start frame could not be sent as lost, and marks
// it, so that it counts as no run of the task. d is the detail of the run.
func (t *Tx) endUnsentRun(ctx context.Context, runID uuid.UUID, d string) error {
	if err := t.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d, NotSent: true}); err != nil {
		return err
	}
	if err := t.q.MarkLostRunNotSent(ctx, runID); err != nil {
		return fmt.Errorf("mark run not sent: %w", err)
	}
	return nil
}

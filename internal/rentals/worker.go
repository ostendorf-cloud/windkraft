// SPDX-License-Identifier: Elastic-2.0

package rentals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const (
	// interval is how often the worker looks when nobody wakes it.
	interval = 30 * time.Second
	// prepareLimit is how long a rental may wait for its purchase.
	prepareLimit = time.Hour
	// retryAfter is the pause after a removal or a call of the cloud that failed.
	retryAfter = 10 * time.Minute
	// lostAfter is how long a machine may be without a connection before somebody hears of it.
	lostAfter = 10 * time.Minute
	// remindAfter is the pause between two messages about the same hold-up.
	remindAfter = 24 * time.Hour
	// passLimit bounds one look at one rental, so that no rental holds up the others for long.
	passLimit = 3 * time.Minute
)

// RunWorker ends the rentals until ctx ends. Without a token it returns at once.
func (s *Service) RunWorker(ctx context.Context) {
	if s.cloud == nil {
		return
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if err := s.Pass(ctx); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "look after the rentals", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
	}
}

// Pass looks once at every rental that did not end.
func (s *Service) Pass(ctx context.Context) error {
	ids, err := sqlcgen.New(s.pool).ListLiveRentals(ctx)
	if err != nil {
		return fmt.Errorf("list the live rentals: %w", err)
	}
	var errs []error
	for _, id := range ids {
		if err := s.pass(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("rental %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) pass(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, passLimit)
	defer cancel()
	q := sqlcgen.New(s.pool)
	r, err := get(ctx, q, id)
	if err != nil {
		return err
	}
	due := false
	switch gen.RentalState(r.State) {
	case gen.RentalPreparing:
		due = s.now().Sub(r.CreatedAt) >= prepareLimit
	case gen.RentalActive:
		if r.ServerID == nil {
			// The server was bought by now or is about to be. The next pass looks again.
			if _, err := s.seeServers(ctx, q, &r); err != nil {
				s.logger.WarnContext(ctx, "look for the server of a rental", slog.String("rental_id", id.String()), slog.Any("error", err))
			}
		}
		due = r.EndsAt != nil && !s.now().Before(*r.EndsAt)
	case gen.RentalEnding:
		return s.end(ctx, q, r)
	case gen.RentalEnded:
		return nil
	}
	if !due {
		return nil
	}
	if _, err := q.EndRental(ctx, sqlcgen.EndRentalParams{ID: id}); err != nil {
		return fmt.Errorf("start the end: %w", err)
	}
	s.changed(r.HostID)
	if r, err = get(ctx, q, id); err != nil {
		return err
	}
	return s.end(ctx, q, r)
}

// heldUp is a step of the end that cannot go on. A reason makes it a message to the person.
type heldUp struct {
	// reason is one of the reasons of engine.NotifyRental, or empty for a normal wait.
	reason   string
	sentence string
	// cause goes to the log only.
	cause error
	// pause keeps the worker from trying again before retryAfter.
	pause bool
}

func wait(sentence string) *heldUp { return &heldUp{sentence: sentence} }

// end does the next open step of the end, and the ones after it while nothing holds them up.
func (s *Service) end(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetRentalRow) error {
	s.mu.Lock()
	now := s.now()
	if s.again[r.ID] {
		delete(s.retryAt, r.ID)
	}
	paused := now.Before(s.retryAt[r.ID])
	s.mu.Unlock()
	// In every pass: somebody may have resumed the runner in between.
	if r.HostID != nil {
		if err := s.hosts.PauseRentalRunner(ctx, *r.HostID); err != nil {
			return fmt.Errorf("pause the runner: %w", err)
		}
	}
	if paused {
		return nil
	}
	held, err := s.steps(ctx, q, &r)
	if err != nil {
		return err
	}
	if held == nil {
		s.forget(r.ID)
		return nil
	}
	return s.hold(ctx, q, r, *held)
}

// forget drops what the worker remembers of a rental that ended.
func (s *Service) forget(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.retryAt, id)
	delete(s.lostSince, id)
	delete(s.again, id)
}

func (s *Service) steps(ctx context.Context, q *sqlcgen.Queries, r *sqlcgen.GetRentalRow) (*heldUp, error) {
	if r.RunnerID != nil {
		if held, err := s.emptyRunner(ctx, q, *r); held != nil || err != nil {
			return held, err
		}
	}
	if r.HostID != nil {
		if held, err := s.removeRunner(ctx, q, *r); held != nil || err != nil {
			return held, err
		}
	}
	if held, err := s.clearCloud(ctx, q, r); held != nil || err != nil {
		return held, err
	}
	return s.finish(ctx, *r)
}

// emptyRunner waits until nothing runs on the runner, and stops the runs when somebody asked for it.
func (s *Service) emptyRunner(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetRentalRow) (*heldUp, error) {
	runs, err := q.ListLiveRunsOfRunner(ctx, *r.RunnerID)
	if err != nil {
		return nil, fmt.Errorf("list live runs: %w", err)
	}
	if len(runs) > 0 {
		if r.StopRuns {
			for _, run := range runs {
				// A run that ended meanwhile, or whose runner is away, shows in the next pass.
				if err := s.engine.StopRunByUser(ctx, run.ID); err != nil {
					s.logger.WarnContext(ctx, "stop a run of a rental", slog.String("run_id", run.ID.String()), slog.Any("error", err))
				}
			}
		}
		return wait(count(len(runs), "live run on the runner has to end first.", "live runs on the runner have to end first.")), nil
	}
	checking, err := q.CountCheckingTasksOfRunner(ctx, *r.RunnerID)
	if err != nil {
		return nil, fmt.Errorf("count the checking tasks: %w", err)
	}
	if checking > 0 {
		return wait(count(int(checking), "check on the runner has to end first.", "checks on the runner have to end first.")), nil
	}
	return nil, nil
}

func count(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

// removeRunner takes the runner from the machine, which proves first that all work is pushed.
func (s *Service) removeRunner(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetRentalRow) (*heldUp, error) {
	hostID := *r.HostID
	last, err := q.LastHostOperation(ctx, hostID)
	none := db.IsNoRows(err)
	if err != nil && !none {
		return nil, fmt.Errorf("last host operation: %w", err)
	}
	// A set-up that still runs could register a runner after this look.
	if !none && last.State == string(gen.HostOperationStateRunning) {
		return wait("An operation on the host still runs."), nil
	}
	if r.RunnerID == nil {
		return nil, nil
	}
	had, err := q.RunnerEverHadWork(ctx, *r.RunnerID)
	if err != nil {
		return nil, fmt.Errorf("look whether the runner had work: %w", err)
	}
	if !had {
		return refused(s.hosts.DeleteRentalRunner(ctx, hostID, true))
	}
	if !s.hosts.Connected(hostID) {
		return s.unreachable(ctx, q, r)
	}
	s.mu.Lock()
	delete(s.lostSince, r.ID)
	again := s.again[r.ID]
	s.mu.Unlock()
	if !none && last.Kind == string(gen.HostOperationKindRemove) && last.State == string(gen.HostOperationStateFailed) &&
		last.EndedAt != nil && s.now().Before(last.EndedAt.Add(retryAfter)) && !again {
		return failedRemoval(last.Steps)
	}
	held, err := refused(ignore(s.hosts.StartRentalRemoval(ctx, hostID)))
	if held != nil || err != nil {
		return held, err
	}
	s.mu.Lock()
	delete(s.again, r.ID)
	s.mu.Unlock()
	return wait("Windkraft proves that all work is pushed and removes the runner."), nil
}

func ignore(_ gen.HostOperation, err error) error { return err }

// refused turns a refusal into what holds the end up.
func refused(err error) (*heldUp, error) {
	if p, ok := errors.AsType[*problem.Error](err); ok {
		return &heldUp{reason: engine.ReasonRentalCleanupFailed, sentence: "The runner could not be removed: " + p.Detail, cause: err, pause: true}, nil
	}
	return nil, err
}

// failedRemoval reads from the steps of a removal why it failed.
func failedRemoval(raw []byte) (*heldUp, error) {
	var steps []gen.HostStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("read the steps of the removal: %w", err)
	}
	i := slices.IndexFunc(steps, func(s gen.HostStep) bool { return s.State == gen.HostStepStateFailed })
	if i < 0 {
		return &heldUp{reason: engine.ReasonRentalCleanupFailed, sentence: "The runner could not be removed."}, nil
	}
	if steps[i].Key == "unpushed-work" {
		return &heldUp{reason: engine.ReasonRentalUnsavedWork, sentence: steps[i].Message}, nil
	}
	return &heldUp{reason: engine.ReasonRentalCleanupFailed, sentence: "The runner could not be removed: " + steps[i].Message}, nil
}

// unreachable keeps a server whose work nobody can check. Only when the cloud says that the server
// is gone, there is nothing left to keep.
func (s *Service) unreachable(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetRentalRow) (*heldUp, error) {
	if r.ServerID != nil {
		if held := s.checkProject(ctx, r); held != nil {
			return held, nil
		}
		list, err := s.seeServers(ctx, q, &r)
		if err != nil {
			return cloudFailed(err), nil
		}
		if len(list) == 0 {
			s.logger.WarnContext(ctx, "the server of a rental was deleted outside Windkraft", slog.String("rental_id", r.ID.String()))
			return refused(s.hosts.DeleteRentalRunner(ctx, *r.HostID, false))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	since, known := s.lostSince[r.ID]
	if !known {
		since = s.now()
		s.lostSince[r.ID] = since
	}
	held := wait("The machine is not connected, so nobody can tell whether all work is pushed. The server stays and costs money.")
	if s.now().Sub(since) >= lostAfter {
		held.reason = engine.ReasonRentalUnreachable
	}
	return held, nil
}

func cloudFailed(err error) *heldUp {
	return &heldUp{reason: engine.ReasonRentalCleanupFailed, sentence: "The server could not be deleted: " + cloudSentence(err), cause: err, pause: true}
}

// seeServers lists the servers of a rental and stores what is new about them.
func (s *Service) seeServers(ctx context.Context, q *sqlcgen.Queries, r *sqlcgen.GetRentalRow) ([]server, error) {
	list, err := s.cloud.servers(ctx, r.ID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if r.ServerID == nil {
		first := list[0]
		if err := q.SetRentalServer(ctx, sqlcgen.SetRentalServerParams{ID: r.ID, ServerID: first.id, ServerCreatedAt: first.created}); err != nil {
			return nil, fmt.Errorf("store the server: %w", err)
		}
		r.ServerID, r.ServerCreatedAt = &first.id, &first.created
		s.changed(r.HostID)
	}
	return list, nil
}

// checkProject holds the end up when the token does not see the firewall of the rental. An empty
// list of servers would then only say that the token belongs to another project.
func (s *Service) checkProject(ctx context.Context, r sqlcgen.GetRentalRow) *heldUp {
	if r.FirewallID == nil || r.FirewallDeleteStartedAt != nil {
		return nil
	}
	labels, found, err := s.cloud.firewall(ctx, *r.FirewallID)
	if err != nil {
		return cloudFailed(err)
	}
	if !found || labels[Label] != r.ID.String() {
		return &heldUp{
			reason: engine.ReasonRentalCleanupFailed, pause: true,
			sentence: "The token of this server does not see the project of the rental any more, so the server may still run. Set WINDKRAFT_HCLOUD_TOKEN to a token of that project.",
		}
	}
	return nil
}

// clearCloud deletes the server, then what hung on it or has the label, and the firewall last: a
// purchase that lands in between needs the firewall.
func (s *Service) clearCloud(ctx context.Context, q *sqlcgen.Queries, r *sqlcgen.GetRentalRow) (*heldUp, error) {
	if held := s.checkProject(ctx, *r); held != nil {
		return held, nil
	}
	if held, err := s.deleteServers(ctx, q, r); held != nil || err != nil {
		return held, err
	}
	var left attached
	if err := json.Unmarshal(r.ResourceIds, &left); err != nil {
		return nil, fmt.Errorf("read the resources of a rental: %w", err)
	}
	labeled, keys, err := s.cloud.labeled(ctx, r.ID)
	if err != nil {
		return cloudFailed(err), nil
	}
	if err := s.cloud.deleteAttached(ctx, left.with(labeled)); err != nil {
		return cloudFailed(err), nil
	}
	for _, id := range keys {
		if err := s.cloud.deleteSSHKey(ctx, id); err != nil {
			return cloudFailed(err), nil
		}
	}
	firewalls, err := s.cloud.firewalls(ctx, r.ID)
	if err != nil {
		return cloudFailed(err), nil
	}
	if r.FirewallDeleteStartedAt == nil {
		now := s.now().UTC()
		if err := q.SetRentalFirewallDeleteStarted(ctx, sqlcgen.SetRentalFirewallDeleteStartedParams{ID: r.ID, At: now}); err != nil {
			return nil, fmt.Errorf("store the start of the last deletion: %w", err)
		}
		r.FirewallDeleteStartedAt = &now
	}
	for _, id := range firewalls {
		if err := s.cloud.deleteFirewall(ctx, id); err != nil {
			return cloudFailed(err), nil
		}
	}
	// A purchase that was under way may have landed since the first look.
	return s.deleteServers(ctx, q, r)
}

// deleteServers deletes every server of the rental and waits until none is left. It notes the
// volumes and addresses first, because nothing names them once the server is gone.
func (s *Service) deleteServers(ctx context.Context, q *sqlcgen.Queries, r *sqlcgen.GetRentalRow) (*heldUp, error) {
	list, err := s.seeServers(ctx, q, r)
	if err != nil {
		return cloudFailed(err), nil
	}
	if len(list) > 0 {
		var known attached
		if err := json.Unmarshal(r.ResourceIds, &known); err != nil {
			return nil, fmt.Errorf("read the resources of a rental: %w", err)
		}
		all := known.with(attached{})
		for _, one := range list {
			all = all.with(one.attached)
		}
		if !all.equal(known) {
			data, err := json.Marshal(all)
			if err != nil {
				return nil, fmt.Errorf("encode the resources of a rental: %w", err)
			}
			if err := q.SetRentalResources(ctx, sqlcgen.SetRentalResourcesParams{ID: r.ID, ResourceIds: data}); err != nil {
				return nil, fmt.Errorf("store the resources of a rental: %w", err)
			}
			r.ResourceIds = data
		}
		for _, one := range list {
			if err := s.cloud.deleteServer(ctx, one.id); err != nil {
				return cloudFailed(err), nil
			}
		}
		if list, err = s.cloud.servers(ctx, r.ID); err != nil {
			return cloudFailed(err), nil
		}
		if len(list) > 0 {
			return wait("Hetzner deletes the server."), nil
		}
	}
	if r.ServerID != nil && r.ServerDeletedAt == nil {
		now := s.now().UTC()
		if err := q.SetRentalServerDeleted(ctx, sqlcgen.SetRentalServerDeletedParams{ID: r.ID, At: now}); err != nil {
			return nil, fmt.Errorf("store the end of the server: %w", err)
		}
		r.ServerDeletedAt = &now
	}
	return nil, nil
}

// finish deletes the record of the host and ends the rental, together with the message.
func (s *Service) finish(ctx context.Context, r sqlcgen.GetRentalRow) (*heldUp, error) {
	var held *heldUp
	now := s.now().UTC()
	err := s.engine.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		state, err := q.LockRental(ctx, r.ID)
		if err != nil {
			return fmt.Errorf("lock the rental: %w", err)
		}
		if state == string(gen.RentalEnded) {
			return nil
		}
		if r.HostID != nil {
			runner, err := q.GetHostRunnerID(ctx, *r.HostID)
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("get host runner: %w", err)
			}
			if runner != nil {
				held = wait("The host got a runner again. Windkraft removes it.")
				return nil
			}
			if _, err := q.DeleteHost(ctx, *r.HostID); err != nil {
				return fmt.Errorf("delete the host: %w", err)
			}
			tx.Publish(events.Event{Kind: events.KindHost, ID: *r.HostID})
			tx.After(func(context.Context) { s.hosts.DropRentalHost(*r.HostID) })
		}
		if err := q.FinishRental(ctx, sqlcgen.FinishRentalParams{ID: r.ID, EndedAt: now}); err != nil {
			return fmt.Errorf("end the rental: %w", err)
		}
		if r.MessageReason != nil {
			tx.Alert(alert(engine.AlertResolved, engine.SeverityInfo, "The rental "+r.Name+" ended and its server is deleted.", *r.MessageReason, now))
		}
		// A rental that never got past its preparation bought nothing, so there is nothing to say.
		if r.FirewallID == nil {
			return nil
		}
		return message(ctx, tx, r, engine.ReasonRentalEnded, now)
	})
	return held, err
}

// hold stores what holds the end up and tells the person when that is no normal wait: once when it
// begins, and again after a day.
func (s *Service) hold(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetRentalRow, h heldUp) error {
	now := s.now().UTC()
	if h.cause != nil {
		s.logger.WarnContext(ctx, "the end of a rental is held up", slog.String("rental_id", r.ID.String()), slog.Any("error", h.cause))
	}
	s.mu.Lock()
	if h.pause {
		s.retryAt[r.ID] = now.Add(retryAfter)
		delete(s.again, r.ID)
	}
	s.mu.Unlock()
	n, err := q.SetRentalWaiting(ctx, sqlcgen.SetRentalWaitingParams{ID: r.ID, WaitingFor: &h.sentence})
	if err != nil {
		return fmt.Errorf("store what the end waits for: %w", err)
	}
	if n > 0 {
		s.changed(r.HostID)
	}
	if h.reason == "" ||
		(r.MessageReason != nil && *r.MessageReason == h.reason && r.MessageSentAt != nil && now.Before(r.MessageSentAt.Add(remindAfter))) {
		return nil
	}
	return s.engine.Do(ctx, func(tx *engine.Tx) error {
		tx.Alert(alert(engine.AlertFiring, engine.SeverityWarning,
			"The server of the rental "+r.Name+" cannot be deleted and still costs money. "+h.sentence, h.reason, now))
		return message(ctx, tx, r, h.reason, now)
	})
}

func alert(status, severity, text, reason string, at time.Time) engine.Alert {
	return engine.Alert{Event: engine.AlertRentalKept, Status: status, Severity: severity, Message: text, Reason: reason, OccurredAt: at}
}

// message sends a notification and remembers it.
func message(ctx context.Context, tx *engine.Tx, r sqlcgen.GetRentalRow, reason string, now time.Time) error {
	if err := tx.Notify(ctx, engine.Notification{
		Kind: engine.NotifyRental, Reason: reason, Audience: gen.AttentionAudiencePerson, Title: r.Name, OccurredAt: now,
	}); err != nil {
		return err
	}
	if err := tx.Queries().SetRentalMessage(ctx, sqlcgen.SetRentalMessageParams{ID: r.ID, Reason: &reason, SentAt: &now}); err != nil {
		return fmt.Errorf("store the message: %w", err)
	}
	return nil
}

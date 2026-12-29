// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// CodePreReview identifies automatic returns before a judge starts.
const (
	CodePreReview = "pre_review_return"
	// CmdPreReview sends a waiting task through its unique repair outcome.
	CmdPreReview CommandKind = "pre_review_return"
)

var errComparing = errors.New("pre-review check pending")

func repairRoute(steps []gen.Step, i int, creator string) (int, string) {
	if i < 0 || !judges(steps[i]) {
		return -1, ""
	}
	dest, key := -1, ""
	for _, o := range steps[i].Outcomes {
		if next, ok := EffectiveNext(steps, i, o.To, creator); ok && next >= 0 && next < i {
			if dest >= 0 {
				return -1, ""
			}
			dest, key = next, o.Key
		}
	}
	return dest, key
}

func (d *decision) preReview() error {
	i, ok := d.currentStep()
	if !ok || d.t.State != StateActive || deref(d.t.StepStatus) != StatusWaiting {
		return d.invalid("not waiting for review")
	}
	next, key := repairRoute(d.steps, i, d.t.CreatedBy)
	if next < 0 || key != d.c.Outcome {
		return d.invalid("no unique repair route")
	}
	d.stepNote(d.steps[i], CodePreReview, d.c.Comment)
	delete(d.t.Approvals, d.steps[i].Key)
	d.leaveStep()
	d.t.OpenReturn = ""
	// The visit already charged on entry pays for the eventual real judgment.
	if _, ok := d.countReturn(causeConflict, i, d.steps[next]); ok {
		d.enterStep(next, true, true)
	}
	return nil
}

// pollComparison runs under the same task lock as startRun. Only a nonblocking
// enqueue or poll happens here. A later tick reloads the full start snapshot.
func (tx *Tx) pollComparison(ctx context.Context, row sqlcgen.Task, snap Task, steps []gen.Step, i int, runner, revision uuid.UUID, project sqlcgen.Project) (bool, error) {
	hub, ok := tx.s.hub.(comparisonHub)
	next, key := repairRoute(steps, i, row.CreatedBy)
	if !ok || next < 0 || project.RepositoryUrl == "" || !row.BranchPushed || row.PushConfirmedCommit != nil {
		return false, nil
	}
	req := gen.RunnerPreReview{Type: wire.TypePreReview, CheckId: tx.s.newID(), TaskId: row.ID, Lease: row.Lease, RepositoryUrl: project.RepositoryUrl, Branch: row.Branch, Target: project.DefaultBranch, TimeoutSeconds: 60}
	snapshot := fmt.Sprintf("%s %s %s %q %v %d %q %q %q %q %v", row.ProjectID, revision, runner, steps[i].Key, row.StepEnteredAt, row.Lease, req.RepositoryUrl, req.Branch, req.Target, deref(row.PushedCommit), row.RunnerID)
	r, ready := hub.PreReview(runner, snapshot, req)
	if !ready {
		return false, errComparing
	}
	if r.Status == "clean" {
		return false, nil
	}
	if r.Status != "confirmed" || !wire.ValidCommit(r.TaskTip) || !wire.ValidCommit(r.TargetTip) || !validEvidence(r) || row.PushedCommit != nil && *row.PushedCommit != r.TaskTip {
		tx.s.logger.InfoContext(ctx, "pre-review comparison unavailable", "task_id", row.ID)
		return false, nil
	}
	tips := r.TaskTip + " " + r.TargetTip
	used, err := tx.q.HasPreReviewReturn(ctx, sqlcgen.HasPreReviewReturnParams{TaskID: row.ID, Tips: tips})
	if err != nil || used {
		return false, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nAutomatic return before %q. Task %s, target %q at %s.\n", tips, steps[i].Name, r.TaskTip, req.Target, r.TargetTip)
	if r.Truncated != nil && *r.Truncated {
		b.WriteString("Only a sample of findings is shown.\n")
	}
	add := func(line string) bool {
		if b.Len()+len(line) > 19000 {
			b.WriteString("…\n")
			return false
		}
		b.WriteString(line)
		return true
	}
	for _, p := range r.Conflicts {
		if !add(fmt.Sprintf("Conflict in %q\n", p)) {
			break
		}
	}
	for _, n := range r.Collisions {
		if !add(fmt.Sprintf("Number %q in %q already used by %q\n", n.Number, n.Path, n.CompetingPath)) {
			break
		}
	}
	_, err = tx.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdPreReview, Outcome: key, Comment: b.String()})
	return true, err
}

func validEvidence(r gen.RunnerPreReviewFinished) bool {
	validPath := func(p string) bool {
		return p != "" && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsRune(p, 0)
	}
	for _, p := range r.Conflicts {
		if !validPath(p) {
			return false
		}
	}
	for _, n := range r.Collisions {
		if !validPath(n.Path) || !validPath(n.CompetingPath) || n.Path == n.CompetingPath || n.Number == "" || strings.Trim(n.Number, "0123456789") != "" {
			return false
		}
	}
	return len(r.Conflicts)+len(r.Collisions) > 0
}

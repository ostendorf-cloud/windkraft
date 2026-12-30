// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

type publicationEvidence struct {
	Input                      wire.PublicationInput
	Reviewed, Secure, Fallback bool
}

func publicationStep(steps []gen.Step) bool {
	step, ok := stepByKey(steps, "open_pr")
	return ok && strings.HasPrefix(instructionOf(step), "Publication v1.")
}

func lastJSON(text, prefix string, target any) bool {
	text = strings.TrimSpace(text)
	line := text[strings.LastIndexByte(text, '\n')+1:]
	return strings.HasPrefix(line, prefix) && json.Unmarshal([]byte(strings.TrimPrefix(line, prefix)), target) == nil
}

func approvePublication(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, comment string) error {
	var settings struct {
		Labels []string
		Draft  bool
	}
	var p publicationEvidence
	p.Fallback = !lastJSON(row.Description, "PR settings: ", &settings) || settings.Labels == nil || len(settings.Labels) > 20 || strings.TrimSpace(comment) != ""
	p.Input.Draft = settings.Draft
	for _, label := range settings.Labels {
		if strings.TrimSpace(label) == "" || len(label) > 200 || strings.ContainsAny(label, "\r\n") {
			p.Fallback = true
			break
		}
		p.Input.Labels = append(p.Input.Labels, label)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return q.ApprovePublication(ctx, sqlcgen.ApprovePublicationParams{TaskID: row.ID, Evidence: data})
}

func evidence(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (publicationEvidence, error) {
	var p publicationEvidence
	data, err := q.PublicationEvidence(ctx, id)
	if db.IsNoRows(err) {
		p.Fallback = true
		return p, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	return p, err
}

func saveEvidence(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, p publicationEvidence) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return q.SavePublicationEvidence(ctx, sqlcgen.SavePublicationEvidenceParams{TaskID: id, Evidence: data})
}

func recordPublication(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, step gen.Step, result gen.AgentResult, fin RunFinished, seen reviewedState) error {
	if step.Key != "implement" && step.Key != "review" && step.Key != "security" {
		return nil
	}
	p, err := evidence(ctx, q, row.ID)
	if err != nil {
		return err
	}
	in := &p.Input
	match := wire.ValidCommit(fin.CheckedHead) && in.Head == fin.CheckedHead && in.Diff != "" && in.Diff == seen.identity && result.Outcome == "approved"
	switch step.Key {
	case "implement":
		var public struct{ Summary, Why, Tests, Reason string }
		p.Reviewed, p.Secure = false, false
		*in = wire.PublicationInput{Labels: in.Labels, Draft: in.Draft}
		if result.Outcome == "implemented" && lastJSON(result.Comment, "PR public: ", &public) && len(public.Summary)+len(public.Why)+len(public.Tests)+len(public.Reason) <= 4000 {
			in.Head, in.Diff = fin.CheckedHead, seen.identity
			in.Summary, in.Why, in.Tests, in.Reason = public.Summary, public.Why, public.Tests, public.Reason
		}
	case "review":
		want := "PR verified"
		if in.Reason != "" {
			want += " empty"
		}
		p.Reviewed = match && strings.HasSuffix("\n"+strings.TrimSpace(result.Comment), "\n"+want)
		p.Secure = false
	case "security":
		p.Secure = match && p.Reviewed
	}
	return saveEvidence(ctx, q, row.ID, p)
}

func (t *tick) placePublication(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step) (bool, error) {
	hub, ok := t.s.hub.(interface{ CanPublish(uuid.UUID) bool })
	id := *w.RunnerID
	if !ok || !hub.CanPublish(id) {
		return false, nil
	}
	r := t.runners[id]
	if r == nil || !r.connected || !r.takesWork || r.notReady || r.refusedProjects[w.ProjectID] || r.refusedUntil != nil && r.refusedUntil.After(t.now) {
		return false, nil
	}
	v, err := workflow.ByRevision(ctx, q, *w.RevisionID)
	if err != nil || v.Builtin == nil {
		return false, err
	}
	p, err := evidence(ctx, q, w.ID)
	if err != nil || p.Fallback || !p.Secure {
		return false, err
	}
	busy, err := q.Publishing(ctx, id)
	if err != nil || busy {
		return true, err
	}
	err = t.s.startRun(ctx, w.ID, departure{}, id, step, startChoice{agentType: wire.Publication}, t.settings)
	if errors.Is(err, errSkip) {
		return false, nil
	}
	return true, err
}

func publicationInput(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, snap Task, url string) (wire.PublicationInput, error) {
	p, err := evidence(ctx, q, row.ID)
	in := p.Input
	if err != nil {
		return in, err
	}
	if !p.Secure || p.Fallback || row.PushConfirmedCommit != nil || !wire.ValidCommit(in.Head) || in.Diff == "" {
		return in, errSkip
	}
	for _, key := range []string{"review", "security"} {
		a := snap.Approvals[key]
		if a.Identity != in.Diff || a.Outcome != "approved" {
			return in, errSkip
		}
	}
	in.URL, in.Linked = url, deref(row.PullRequestUrl)
	if in.Reason != "" {
		if row.BranchPushed || row.PushedCommit != nil || row.PullRequestUrl != nil {
			return in, errSkip
		}
	} else if deref(row.PushedCommit) != in.Head || !row.BranchPushed || url == "" || in.Summary == "" || in.Why == "" || in.Tests == "" {
		return in, errSkip
	}
	directions, err := q.PublicationDirections(ctx, row.ID)
	if err != nil {
		return in, err
	}
	for _, body := range directions {
		switch strings.ToLower(strings.TrimSpace(body)) {
		case "draft":
			in.Draft = true
		case "ready":
			in.Draft = false
		default:
			return in, errSkip
		}
	}
	return in, nil
}

func (r *ReportsHandler) finishPublication(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, id uuid.UUID, fin RunFinished, result gen.AgentResult, seen reviewedState) error {
	cmd := Command{Kind: CmdOutcome, RunID: &id, Outcome: result.Outcome, Comment: result.Comment, DiffIdentity: seen.identity, PullRequestURL: result.PullRequestUrl}
	if result.Outcome == "opened" {
		in, err := publicationInput(ctx, tx.q, row, snap, r.s.TaskURL(row.ID))
		if err != nil && !errors.Is(err, errSkip) {
			return err
		}
		empty := in.Reason != ""
		if err != nil || in.Head != fin.CheckedHead || seen.identity != in.Diff || empty != (result.PullRequestUrl == nil) || (!empty && seen.commit != in.Head) {
			cmd.Outcome, cmd.Comment, cmd.PullRequestURL = "blocked", "The reviewed publication evidence changed.", nil
		} else if empty {
			cmd.verifiedEmpty = true
			cmd.Comment = in.Reason
		}
	} else if result.Outcome == "blocked" && strings.HasPrefix(result.Comment, "Agent required: ") {
		p, err := evidence(ctx, tx.q, row.ID)
		if err != nil {
			return err
		}
		p.Fallback = true
		if err := saveEvidence(ctx, tx.q, row.ID, p); err != nil {
			return err
		}
		cmd.Kind = CmdRunNotStarted
	}
	return r.move(ctx, tx, row, snap, steps, cmd)
}

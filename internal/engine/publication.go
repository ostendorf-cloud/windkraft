// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type publicationEvidence struct {
	PictureLease               *int64
	PictureRunner              uuid.UUID
	PictureList                string
	stored                     bool
	PreparationChecks          string
	Assisted                   map[string]bool
	Rebases                    int
	Missing                    string
	Directions                 string
	ApprovalDirections         []string
	ApprovalComment            string `json:",omitempty"`
	Creator, Approval          *publicationSettings
	RunDirections              string
	AgentRun                   uuid.UUID
	AgentReason                string
	Input                      wire.PublicationInput
	Reviewed, Secure, Fallback bool
}

var publicationReasons = map[string]string{
	"publication_disabled":    "An agent opened the pull request because runner publication was off.",
	"publication_unavailable": "An agent opened the pull request because the runner could not publish it.",
	"publication_fallback":    "An agent opened the pull request because the runner handed over publication.",
}

func publicationStep(steps []gen.Step, builtin bool) bool {
	step, ok := stepByKey(steps, "open_pr")
	if !ok || step.Type != gen.StepTypeAgent || step.Agent == nil {
		return false
	}
	if step.Agent.RunnerPublication != nil {
		return *step.Agent.RunnerPublication
	}
	return builtin && strings.HasPrefix(instructionOf(step), "Publication v1.")
}

func lastJSON(text, prefix string, target any) bool {
	text = strings.TrimSpace(text)
	line := text[strings.LastIndexByte(text, '\n')+1:]
	return strings.HasPrefix(line, prefix) && json.Unmarshal([]byte(strings.TrimPrefix(line, prefix)), target) == nil
}

type publicationSettings struct {
	Labels []string
	Draft  bool
}

var exampleLine = regexp.MustCompile(`(?i)^(?:example|sample|for example|beispiel|issue|github issue|issue body|ticket|zitat|quote|source issue|example settings|from (?:the )?issue|aus (?:dem )?issue)\b`)

func personalLines(body string) []string {
	lines := strings.Split(strings.TrimRight(body, " \t\r\n"), "\n")
	fence := ""
	quoted, pendingExample := false, false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		lines[i] = ""
		if fence != "" {
			marker := strings.TrimRight(line, " \t\r")
			indent := len(marker) - len(strings.TrimLeft(marker, " "))
			if indent <= 3 && strings.HasPrefix(marker[indent:], fence) && strings.Trim(marker[indent:], fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if trimmed == "" {
			quoted = pendingExample
			continue
		}
		pendingExample = false
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
			continue
		}
		pendingExample = exampleLine.MatchString(strings.TrimLeft(trimmed, "#* "))
		quoted = quoted || pendingExample || strings.HasPrefix(trimmed, ">")
		if quoted {
			continue
		}
		if strings.TrimLeft(line, " \t") != line || strings.HasPrefix(line, "\"") || strings.HasPrefix(line, "„") || strings.HasPrefix(line, "“") || strings.HasPrefix(line, "«") || strings.HasPrefix(line, "'") || strings.Contains(line, "`") {
			continue
		}
		lines[i] = trimmed
	}
	return lines
}

func parseSettings(body string) *publicationSettings {
	lines := personalLines(body)
	raw, ok := strings.CutPrefix(lines[len(lines)-1], "PR settings: ")
	if !ok || !json.Valid([]byte(raw)) {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var settings publicationSettings
	var draft *bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil
		}
		switch key {
		case "labels":
			if settings.Labels != nil || d.Decode(&settings.Labels) != nil || settings.Labels == nil || len(settings.Labels) > 20 {
				return nil
			}
		case "draft":
			if draft != nil || d.Decode(&draft) != nil || draft == nil {
				return nil
			}
		default:
			return nil
		}
	}
	if settings.Labels == nil || draft == nil {
		return nil
	}
	settings.Draft = *draft
	for _, label := range settings.Labels {
		if strings.TrimSpace(label) == "" || len(label) > 200 || strings.ContainsAny(label, "\r\n") {
			return nil
		}
	}
	return &settings
}

// CapturePublication records only the original request at the personal API endpoint.
func CapturePublication(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, body string) error {
	if settings := parseSettings(body); settings != nil {
		return saveEvidence(ctx, q, id, publicationEvidence{Creator: settings})
	}
	return nil
}

func (p publicationEvidence) settings() publicationSettings {
	if p.Approval != nil {
		return *p.Approval
	}
	if p.Creator != nil {
		return *p.Creator
	}
	return publicationSettings{}
}

func approvePublication(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, comment string) error {
	old, err := evidence(ctx, q, row.ID)
	if err != nil {
		return err
	}
	p := publicationEvidence{Creator: old.Creator, Approval: parseSettings(comment), ApprovalDirections: personalDirections([]string{comment})}
	if deref(row.StepKey) != "plan_approval" {
		first, err := q.PreviousPublicationApproval(ctx, sqlcgen.PreviousPublicationApprovalParams{TaskID: row.ID})
		if err != nil && !db.IsNoRows(err) {
			return err
		}
		if err == nil && deref(first.StepKey) != deref(row.StepKey) {
			// A later approval adds its text through the query and keeps the cutoff.
			return nil
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return q.ApprovePublication(ctx, sqlcgen.ApprovePublicationParams{TaskID: row.ID, Evidence: data})
}

// Copies approved before runner opt-in have a response but no publication row.
func ensurePublication(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, steps []gen.Step) (publicationEvidence, error) {
	p, err := evidence(ctx, q, id)
	if err != nil || p.stored {
		return p, err
	}
	_, named := stepByKey(steps, "plan_approval")
	response, err := q.PreviousPublicationApproval(ctx, sqlcgen.PreviousPublicationApprovalParams{TaskID: id, Named: named})
	if db.IsNoRows(err) {
		return p, saveEvidence(ctx, q, id, p)
	}
	if err != nil {
		return p, err
	}
	p.ApprovalDirections = personalDirections([]string{response.Body})
	data, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	return p, q.ApprovePublication(ctx, sqlcgen.ApprovePublicationParams{TaskID: id, Evidence: data, Cutoff: &response.CreatedAt})
}

func evidence(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (publicationEvidence, error) {
	var p publicationEvidence
	data, err := q.PublicationEvidence(ctx, id)
	if db.IsNoRows(err) {
		return p, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &p)
		p.stored = true
		if err == nil && p.ApprovalComment != "" && p.ApprovalDirections == nil {
			// Legacy evidence kept the comment without its author. The response and
			// approval cutoff share the timestamp of the same transaction.
			personal, checkErr := q.PersonalPublicationApproval(ctx, id)
			if checkErr != nil {
				return p, checkErr
			}
			if personal {
				p.ApprovalDirections = personalDirections([]string{p.ApprovalComment})
			}
		}
		p.ApprovalComment = ""
		if p.RunDirections == "" {
			delete(p.Assisted, "draft")
			p.Directions = ""
			if p.Missing == "draft" {
				p.Missing, p.Fallback = "", false
			}
		}
		p.Input.Labels = p.settings().Labels
		if !p.Assisted["draft"] {
			p.Input.Draft = p.settings().Draft
		}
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

func recordPublication(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, steps []gen.Step, step gen.Step, result gen.AgentResult, fin RunFinished, seen reviewedState) error {
	if step.Key != "implement" && step.Key != "review" && step.Key != "security" {
		return nil
	}
	p, err := ensurePublication(ctx, q, row.ID, steps)
	if err != nil {
		return err
	}
	in := &p.Input
	match := wire.ValidCommit(fin.CheckedHead) && in.Head == fin.CheckedHead && in.Diff != "" && in.Diff == seen.identity && result.Outcome == "approved"
	switch step.Key {
	case "implement":
		var public struct {
			Summary, Why, Tests, Reason   string
			GitOnly, NeedsTitle, Pictures bool
			TitlePattern                  string
			TitleLimit                    int
		}
		p.PictureLease, p.PictureRunner, p.PictureList = nil, uuid.Nil, ""
		p.PreparationChecks = ""
		p.Rebases = 0
		p.Directions = ""
		if p.Missing != "" || len(p.Assisted) != 0 {
			p.Assisted, p.Fallback, p.Missing = nil, false, ""
		}
		p.Reviewed, p.Secure = false, false
		*in = wire.PublicationInput{Labels: p.settings().Labels, Draft: p.settings().Draft}
		if result.Outcome == "implemented" {
			in.Head, in.Diff = fin.CheckedHead, seen.identity
			if !lastJSON(result.Comment, "PR public: ", &public) || len(public.Summary)+len(public.Why)+len(public.Tests)+len(public.Reason) > 4000 || len(public.TitlePattern) > 512 {
				return saveEvidence(ctx, q, row.ID, p)
			}
			in.TitlePattern, in.TitleLimit, in.Pictures = public.TitlePattern, public.TitleLimit, public.Pictures
			if in.Pictures {
				p.PictureList = pictureList(result.Comment)
			}
			in.GitOnly, in.NeedsTitle = public.GitOnly, public.NeedsTitle
			in.Summary, in.Why, in.Tests, in.Reason = public.Summary, public.Why, public.Tests, public.Reason
		}
	case "review":
		p.Reviewed = match && verifyPublic(in, result.Comment)
		p.Secure = false
	case "security":
		p.Secure = match && p.Reviewed
	}
	return saveEvidence(ctx, q, row.ID, p)
}

func (t *tick) placePublication(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step, move *option) (bool, error) {
	hub, ok := t.s.hub.(interface{ CanPublish(uuid.UUID) bool })
	if !ok {
		return false, nil
	}
	var candidates []*runnerState
	var leave departure
	switch {
	case move != nil:
		candidates = []*runnerState{move.r}
		leave = departure{from: move.from, checked: move.removes}
	case w.RunnerID != nil:
		candidates = []*runnerState{t.runners[*w.RunnerID]}
	default:
		allowed, err := t.candidates(ctx, q, w.ProjectID, nil)
		if err != nil {
			return false, err
		}
		candidates = servingRepository(allowed, w.RepositoryUrl)
	}
	var r *runnerState
	waiting := false
	for _, c := range candidates {
		if c == nil || !c.connected || !c.takesWork || c.notReady || c.refusedProjects[w.ProjectID] || c.refusedUntil != nil && c.refusedUntil.After(t.now) || !hub.CanPublish(c.id) {
			continue
		}
		if c.publishing || c.spareSlots() <= 0 {
			waiting = true
			continue
		}
		if r == nil || cmp.Or(cmp.Compare(r.priority, c.priority), cmp.Compare(c.id.String(), r.id.String())) < 0 {
			r = c
		}
	}
	if r == nil && !waiting {
		return false, nil
	}
	p, err := evidence(ctx, q, w.ID)
	if err != nil || p.Fallback {
		return false, err
	}
	if r == nil {
		return true, nil
	}
	id := r.id
	busy, err := q.Publishing(ctx, id)
	if err != nil || busy {
		return true, err
	}
	err = t.s.startRun(ctx, w.ID, leave, id, step, startChoice{agentType: wire.Publication}, t.settings)
	if errors.Is(err, errSkip) {
		return false, nil
	}
	r.publishing = err == nil
	return true, err
}

// Keep the capture list out of public text and the abridged comment history.
func pictureList(comment string) string {
	comment = strings.TrimSpace(comment)
	private := comment[:strings.LastIndexByte(comment, '\n')+1]
	if i := strings.LastIndex(private, "PR pictures:"); i >= 0 {
		private = private[i:]
	}
	return strings.TrimSpace(private)
}

// Each start advances the lease. A release in between breaks the chain.
func (p *publicationEvidence) advancePictures(runner uuid.UUID, previous, current int64) {
	if p.PictureRunner != runner || p.PictureLease == nil || *p.PictureLease != previous {
		delete(p.Assisted, "pictures")
		p.Input.Attachments, p.Input.PictureNote = nil, ""
		p.PictureLease, p.PictureRunner = nil, uuid.Nil
		return
	}
	p.PictureLease = new(current)
}

func publicationInput(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, snap Task, url string) (wire.PublicationInput, error) {
	p, err := evidence(ctx, q, row.ID)
	if err != nil {
		return wire.PublicationInput{}, err
	}
	in := checkedPublication(p, row, snap, url)
	if in.Missing != "" || in.Reason != "" {
		return in, nil
	}
	directions, err := publicationDirections(ctx, q, row.ID, p)
	if err != nil {
		return in, err
	}
	if p.RunDirections != directionKey(directions) {
		return in, errSkip
	}
	switch {
	case !needsInterpretation(directions):
		in.Draft = p.settings().Draft
		if len(directions) > 0 {
			in.Draft = strings.EqualFold(directions[len(directions)-1], "draft")
		}
	case p.Directions != p.RunDirections || !p.Assisted["draft"]:
		in.Missing = "draft"
	}
	if in.Missing == "" && in.Pictures && !p.Assisted["pictures"] {
		in.Missing = "pictures"
	}
	return in, nil
}

// personalDirections keeps each personal text in full. Only a valid final
// settings line is left out, because the server handles it separately.
func personalDirections(bodies []string) []string {
	var out []string
	for _, body := range bodies {
		if parseSettings(body) != nil {
			body = strings.TrimRight(body, " \t\r\n")
			body = body[:strings.LastIndexByte(body, '\n')+1]
		}
		if body = strings.TrimSpace(body); body != "" {
			out = append(out, body)
		}
	}
	return out
}

// personalTextRules tell an agent how to read the unfiltered texts.
const personalTextRules = "A request to wait counts even when it does not name the pull request. A later text can lift or replace an earlier one. Quoted passages, examples, reports and PR settings lines are not requests."

func exactDirection(text string) bool {
	return strings.EqualFold(text, "draft") || strings.EqualFold(text, "ready")
}

// needsInterpretation is true as soon as one text is more than an exact request.
// A later exact request does not hide it, because the text can hold a wait.
func needsInterpretation(directions []string) bool {
	return slices.ContainsFunc(directions, func(text string) bool { return !exactDirection(text) })
}

func publicationDirections(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, p publicationEvidence) ([]string, error) {
	bodies, err := q.PublicationDirections(ctx, id)
	return append(p.ApprovalDirections, personalDirections(bodies)...), err
}

func currentPublication(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (publicationEvidence, bool, error) {
	p, err := evidence(ctx, q, id)
	if err != nil {
		return p, false, err
	}
	lines, err := publicationDirections(ctx, q, id, p)
	return p, p.RunDirections == directionKey(lines), err
}

func directionKey(directions []string) string {
	data, _ := json.Marshal(directions)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (r *ReportsHandler) finishPublication(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, id uuid.UUID, fin RunFinished, result gen.AgentResult, seen reviewedState) error {
	cmd := Command{Kind: CmdOutcome, RunID: &id, Outcome: result.Outcome, Comment: result.Comment, DiffIdentity: seen.identity, PullRequestURL: result.PullRequestUrl}
	switch result.Outcome {
	case "opened", "verified_empty":
		in, err := publicationInput(ctx, tx.q, row, snap, r.s.TaskURL(row.ID))
		if err != nil && !errors.Is(err, errSkip) {
			return err
		}
		empty := in.Reason != ""
		switch {
		case err != nil || in.Missing != "" || empty != (result.Outcome == "verified_empty") || empty && (fin.Pushed == nil || *fin.Pushed || fin.PushedCommit != nil || fin.VerifiedPush != "") || in.Head != fin.CheckedHead || seen.identity != in.Diff || empty != (result.PullRequestUrl == nil) || (!empty && seen.commit != in.Head):
			cmd.Outcome, cmd.Comment, cmd.PullRequestURL = "blocked", "The reviewed publication evidence changed.", nil
		case !empty:
			p, err := evidence(ctx, tx.q, row.ID)
			if err != nil {
				return err
			}
			if p.PreparationChecks != "" {
				cmd.Comment += "\n\n" + p.PreparationChecks
			}
		default:
			cmd.verifiedEmpty = true
			cmd.Comment = in.Reason
		}
	case "rebased":
		if !wire.ValidCommit(seen.commit) || seen.commit != fin.VerifiedPush || seen.commit != fin.CheckedHead {
			cmd.Outcome = "blocked"
			break
		}
		p, err := evidence(ctx, tx.q, row.ID)
		if err != nil {
			return err
		}
		if p.Input.Diff != seen.identity {
			// Route changed work through the existing approval invalidation.
			cmd.Outcome = "opened"
		} else {
			p.Input.Head = seen.commit
			p.Input.PreparedHead = ""
			p.Rebases++
			if err := saveEvidence(ctx, tx.q, row.ID, p); err != nil {
				return err
			}
			cmd.Kind = CmdRunNotStarted
		}
	case "agent_required":
		p, err := evidence(ctx, tx.q, row.ID)
		if err != nil {
			return err
		}
		p.Fallback = true
		switch result.Comment {
		case "draft", "pictures", "evidence":
			p.Missing = result.Comment
		case "public":
			p.Missing = "evidence"
		case "prepare again":
			if p.Rebases != 0 || p.Input.PreparedHead == "" {
				cmd.Outcome = "blocked"
				break
			}
			p.Rebases++
			delete(p.Assisted, "rebase")
			p.Missing = "rebase"
		case "supply a compliant title.":
			p.Missing = "title"
		case "the checked push was refused.":
			p.Missing = "push"
		default:
			p.Missing = "rebase"
		}
		if cmd.Outcome == "blocked" || p.Assisted[p.Missing] || p.Missing == "evidence" {
			cmd.Outcome = "blocked"
			if p.Missing == "evidence" {
				cmd.Outcome = "needs_work"
				cmd.Comment = "Verify the current branch and supply matching publication evidence."
			}
			break
		}
		if p.Missing == "draft" {
			directions, err := publicationDirections(ctx, tx.q, row.ID, p)
			if err != nil {
				return err
			}
			if p.RunDirections != directionKey(directions) || !needsInterpretation(directions) {
				cmd.Outcome = "blocked"
				break
			}
			p.Directions = directionKey(directions)
		}
		if err := saveEvidence(ctx, tx.q, row.ID, p); err != nil {
			return err
		}
		cmd.Kind = CmdRunNotStarted
	}
	return r.move(ctx, tx, row, snap, steps, cmd)
}

// resumePublication accepts only the missing part for this reviewed tip.
func (r *ReportsHandler) resumePublication(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, id uuid.UUID, fin RunFinished, result gen.AgentResult, seen reviewedState) error {
	p, err := evidence(ctx, tx.q, row.ID)
	if err != nil {
		return err
	}
	cmd := Command{Kind: CmdOutcome, RunID: &id, Outcome: "blocked", Comment: "The preparation did not preserve the reviewed branch.", DiffIdentity: seen.identity}
	if p.Input.Diff != seen.identity {
		cmd.Outcome = "needs_work"
		return r.move(ctx, tx, row, snap, steps, cmd)
	}
	if !wire.ValidCommit(seen.commit) || seen.commit != p.Input.Head || !wire.ValidCommit(fin.CheckedHead) || fin.Pushed == nil || *fin.Pushed || fin.VerifiedPush != "" || row.PushConfirmedCommit != nil {
		return r.move(ctx, tx, row, snap, steps, cmd)
	}
	comment := strings.TrimSpace(result.Comment)
	if comment == "" || len(comment) > 4000 {
		return r.move(ctx, tx, row, snap, steps, cmd)
	}
	switch {
	case p.Missing == "rebase" || p.Missing == "push":
		if !strings.HasPrefix(comment, "Checks: ") || len(comment) <= len("Checks: ") {
			return r.move(ctx, tx, row, snap, steps, cmd)
		}
		p.PreparationChecks = comment
		if fin.CheckedHead != p.Input.Head {
			p.Input.PreparedHead = fin.CheckedHead
		}
	case fin.CheckedHead != p.Input.Head || fin.BranchMoved == nil || *fin.BranchMoved:
		return r.move(ctx, tx, row, snap, steps, cmd)
	default:
		switch p.Missing {
		case "title":
			p.Input.Title = comment
		case "draft":
			if comment != "draft" && comment != "ready" {
				return r.move(ctx, tx, row, snap, steps, cmd)
			}
			directions, err := publicationDirections(ctx, tx.q, row.ID, p)
			if err != nil {
				return err
			}
			if p.Directions != directionKey(directions) {
				return r.move(ctx, tx, row, snap, steps, cmd)
			}
			p.Input.Draft = comment == "draft"
		case "pictures":
			var report struct {
				Attachments []wire.PublicationPicture
				Note        string
			}
			if row.RunnerID == nil || json.Unmarshal([]byte(comment), &report) != nil || len(report.Attachments) > 10 {
				return r.move(ctx, tx, row, snap, steps, cmd)
			}
			p.PictureLease, p.PictureRunner = new(row.Lease), *row.RunnerID
			p.Input.PictureNote, p.Input.Attachments = report.Note, report.Attachments
		default:
			return r.move(ctx, tx, row, snap, steps, cmd)
		}
	}
	if p.Assisted == nil {
		p.Assisted = map[string]bool{}
	}
	p.Assisted[p.Missing] = true
	p.Missing, p.Fallback = "", false
	if err := saveEvidence(ctx, tx.q, row.ID, p); err != nil {
		return err
	}
	return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdRunNotStarted, RunID: &id})
}

func rebaseInstruction(instruction string) string {
	_, checks, _ := strings.Cut(instruction, "Right before the push, fetch and rebase the branch onto the current default branch.")
	checks, _, _ = strings.Cut(checks, "2. Look for a pull request")
	return "Check the clean branch and rebase onto the runner-fetched origin/<default branch> without fetching." + checks + "\nRun the project checks. Return prepared with a comment beginning Checks: followed by the checks and results, or needs_work for handwritten conflicts or branch-only failures. Do not push or change GitHub. The runner checks and pushes the result."
}

func verifyPublic(in *wire.PublicationInput, comment string) bool {
	if in.Reason != "" {
		return strings.HasSuffix("\n"+strings.TrimSpace(comment), "\nPR verified empty")
	}
	var replacement struct{ Summary, Why, Tests string }
	if lastJSON(comment, "PR verified: ", &replacement) {
		if len(replacement.Summary)+len(replacement.Why)+len(replacement.Tests) > 4000 {
			return false
		}
		in.Summary, in.Why, in.Tests = replacement.Summary, replacement.Why, replacement.Tests
	} else if !strings.HasSuffix("\n"+strings.TrimSpace(comment), "\nPR verified") {
		return false
	}
	return strings.TrimSpace(in.Summary) != "" && strings.TrimSpace(in.Why) != "" && strings.TrimSpace(in.Tests) != ""
}

func checkedPublication(p publicationEvidence, row sqlcgen.Task, snap Task, url string) wire.PublicationInput {
	in := p.Input
	if row.PushConfirmedCommit != nil || !p.Reviewed || !p.Secure || !wire.ValidCommit(in.Head) || in.Diff == "" {
		in.Missing = "evidence"
		return in
	}
	for _, key := range []string{"review", "security"} {
		a := snap.Approvals[key]
		if a.Identity != in.Diff || a.Outcome != "approved" {
			in.Missing = "evidence"
			return in
		}
	}
	in.Retried = p.Rebases > 0
	in.URL, in.Linked = url, deref(row.PullRequestUrl)
	if in.Reason != "" {
		if row.BranchPushed || row.PushedCommit != nil || row.PullRequestUrl != nil {
			in.Missing = "evidence"
		}
		return in
	}
	if deref(row.PushedCommit) != in.Head || !row.BranchPushed || url == "" {
		in.Missing = "evidence"
		return in
	}
	if in.Summary == "" || in.Why == "" || in.Tests == "" {
		in.Missing = "evidence"
		return in
	}
	return in
}

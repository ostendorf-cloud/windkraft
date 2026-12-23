// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The states of the default branch of a project.
const (
	BranchRed      = "red"
	BranchPending  = "pending"
	BranchGreen    = "green"
	BranchUnknown  = "unknown"
	BranchNoAccess = "no_access"
)

const (
	// maxCheckName bounds the name of a check, which comes from outside.
	maxCheckName = 200
	maxCheckURL  = 2000
	// maxBranchError bounds the error of a look.
	maxBranchError = 300
	// maxListedChecks is how many red checks a repair task names.
	maxListedChecks = 30
)

// BranchCheckRun is one check run of the head commit.
type BranchCheckRun struct {
	Name, URL, Status, Conclusion string
}

// BranchLook is what one look at the default branch of a project found.
type BranchLook struct {
	// RepositoryURL and Branch say what was looked at. A project that names
	// something else by now ignores the look.
	RepositoryURL, Branch string
	HeadSHA               string
	Runs                  []BranchCheckRun
	// NoAccess says that the App is not installed on the repository.
	NoAccess bool
	// Error says why GitHub gave no answer. The rest is then empty.
	Error string
}

// RedCheck is a failed check of the default branch.
type RedCheck struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// BranchStatus is the stored last look and the hold of a project.
type BranchStatus struct {
	State          string
	HeadSHA        string
	Red            []RedCheck
	Error          string
	CheckedAt      time.Time
	HeldSince      *time.Time
	LiftedAt       *time.Time
	LiftedByUserID *uuid.UUID
	LiftedChecks   []string
	RepairTaskID   *uuid.UUID
	RepairHeadSHA  string
}

// BranchDecision is the result of a look.
type BranchDecision struct {
	Status BranchStatus
	// HoldStarted says that a new hold began.
	HoldStarted bool
	// MayFile says that a red branch with no open repair task gets a new one.
	MayFile bool
}

// DecideBranch applies a look to the stored state. repairOpen says whether a
// repair task of the repository and branch is open. It never touches the
// database.
func DecideBranch(s BranchStatus, look BranchLook, repairOpen bool, now time.Time) BranchDecision {
	s.CheckedAt = now
	if look.Error != "" {
		// The state and the hold stay: nothing is known.
		s.Error = cutText(look.Error, maxBranchError)
		return BranchDecision{Status: s}
	}
	s.Error = ""
	if look.NoAccess {
		s.State, s.HeadSHA = BranchNoAccess, ""
		s.endHold()
		return BranchDecision{Status: s}
	}
	s.HeadSHA = look.HeadSHA
	red, running := splitChecks(look.Runs)
	switch {
	case len(red) > 0:
		s.State = BranchRed
	case running:
		s.State = BranchPending
	case len(look.Runs) > 0:
		s.State = BranchGreen
		s.endHold()
		return BranchDecision{Status: s}
	default:
		s.State = BranchUnknown
	}
	if s.State != BranchRed {
		// A hold keeps the checks that started it.
		if s.HeldSince == nil {
			s.Red = nil
		}
		return BranchDecision{Status: s}
	}
	s.Red = red
	d := BranchDecision{}
	newName := func(c RedCheck) bool { return !slices.Contains(s.LiftedChecks, c.Name) }
	if s.HeldSince == nil || (s.LiftedAt != nil && slices.ContainsFunc(red, newName)) {
		d.HoldStarted = true
		s.HeldSince = &now
		s.LiftedAt, s.LiftedByUserID, s.LiftedChecks = nil, nil, nil
	}
	// A closed repair task does not come back for the same commit of one hold.
	// A lifted hold files none: the person who lifted it lets the merges go on.
	d.MayFile = !repairOpen && s.LiftedAt == nil && (d.HoldStarted || look.HeadSHA != s.RepairHeadSHA)
	if d.HoldStarted && repairOpen {
		s.RepairHeadSHA = look.HeadSHA
	}
	d.Status = s
	return d
}

func (s *BranchStatus) endHold() {
	s.Red, s.HeldSince, s.LiftedAt, s.LiftedByUserID, s.LiftedChecks = nil, nil, nil, nil, nil
}

// splitChecks returns the failed checks, sorted by name, and whether one still runs.
func splitChecks(runs []BranchCheckRun) (red []RedCheck, running bool) {
	for _, r := range runs {
		if r.Status != "completed" {
			running = true
			continue
		}
		switch r.Conclusion {
		case "success", "neutral", "skipped", "cancelled": //nolint:misspell // spelling-ok: the conclusion GitHub sends
			continue
		}
		c := RedCheck{Name: cutText(r.Name, maxCheckName)}
		if len(r.URL) <= maxCheckURL && (strings.HasPrefix(r.URL, "https://") || strings.HasPrefix(r.URL, "http://")) {
			c.URL = r.URL
		}
		red = append(red, c)
	}
	slices.SortStableFunc(red, func(a, b RedCheck) int { return cmp.Compare(a.Name, b.Name) })
	return slices.CompactFunc(red, func(a, b RedCheck) bool { return a.Name == b.Name }), running
}

// cutText drops control characters and cuts a text from outside to n runes.
func cutText(s string, n int) string {
	r := []rune(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || !unicode.IsPrint(c) && !unicode.IsSpace(c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, "")))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// branchKey names the repository and branch of a project, the same for the SSH
// and the HTTPS form of an address.
func branchKey(repositoryURL, branch string) string {
	repo, err := wire.ParseRepository(repositoryURL)
	if err != nil {
		return repositoryURL + "@" + branch
	}
	return strings.ToLower(repo.Owner+"/"+repo.Name) + "@" + branch
}

// DefaultBranchSeen applies a look at the default branch of a project: it
// starts or ends the hold, takes or files the repair task, tells the owner and
// cancels the running merge checks.
func (s *Service) DefaultBranchSeen(ctx context.Context, projectID uuid.UUID, look BranchLook) error {
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.q
		key := branchKey(look.RepositoryURL, look.Branch)
		if err := q.LockDefaultBranch(ctx, key); err != nil {
			return fmt.Errorf("lock the branch: %w", err)
		}
		// The share lock keeps the project from changing or being archived.
		if _, err := q.GetProjectForShareTask(ctx, projectID); db.IsNoRows(err) {
			return nil
		} else if err != nil {
			return fmt.Errorf("lock the project: %w", err)
		}
		project, err := q.GetProject(ctx, projectID)
		if err != nil {
			return fmt.Errorf("load the project: %w", err)
		}
		if project.Archived || project.RepositoryUrl != look.RepositoryURL || project.DefaultBranch != look.Branch {
			return nil
		}
		old, err := tx.branchStatus(ctx, projectID)
		if err != nil {
			return err
		}
		open, err := openRepairTask(ctx, q, key)
		if err != nil {
			return err
		}
		d := DecideBranch(old, look, open != nil, s.now())
		next, filed := d.Status, false
		if look.Error == "" && next.State == BranchRed {
			id := open
			if d.MayFile {
				row, err := tx.createRepairTask(ctx, project, key, next)
				if err != nil {
					return err
				}
				id, filed = &row.ID, true
			}
			if id != nil && (next.RepairTaskID == nil || *next.RepairTaskID != *id) {
				next.RepairTaskID, next.RepairHeadSHA = id, next.HeadSHA
			}
		}
		if err := tx.saveBranchStatus(ctx, projectID, next); err != nil {
			return err
		}
		if (d.HoldStarted || filed) && next.RepairTaskID != nil {
			if err := tx.notifyRed(ctx, *next.RepairTaskID); err != nil {
				return err
			}
		}
		if err := tx.cancelHeldMerges(ctx); err != nil {
			return err
		}
		// Only a change is published: every look sets the time.
		old.CheckedAt = next.CheckedAt
		if old.State == "" || !reflect.DeepEqual(old, next) {
			tx.Publish(events.Event{Kind: events.KindProject, ID: projectID, ProjectID: &projectID})
			tx.After(func(context.Context) { s.Wake() })
		}
		return nil
	})
}

// branchStatus reads and locks the state of a project, and creates it first.
// The state of a new row is empty.
func (t *Tx) branchStatus(ctx context.Context, projectID uuid.UUID) (BranchStatus, error) {
	_, err := t.q.GetDefaultBranchCheckForUpdate(ctx, projectID)
	isNew := db.IsNoRows(err)
	if err != nil && !isNew {
		return BranchStatus{}, fmt.Errorf("read the default branch: %w", err)
	}
	if err := t.q.InsertDefaultBranchCheck(ctx, projectID); err != nil {
		return BranchStatus{}, fmt.Errorf("store the default branch: %w", err)
	}
	row, err := t.q.GetDefaultBranchCheckForUpdate(ctx, projectID)
	if err != nil {
		return BranchStatus{}, fmt.Errorf("read the default branch: %w", err)
	}
	s := BranchStatus{
		State: row.State, HeadSHA: row.HeadSha, Error: row.Error, CheckedAt: row.CheckedAt,
		HeldSince: row.HeldSince, LiftedAt: row.LiftedAt, LiftedByUserID: row.LiftedByUserID,
		RepairTaskID: row.RepairTaskID, RepairHeadSHA: row.RepairHeadSha,
	}
	if isNew {
		s.State = ""
	}
	if len(row.LiftedChecks) > 0 {
		s.LiftedChecks = row.LiftedChecks
	}
	if err := json.Unmarshal(row.RedChecks, &s.Red); err != nil {
		return BranchStatus{}, fmt.Errorf("read the red checks: %w", err)
	}
	if len(s.Red) == 0 {
		s.Red = nil
	}
	return s, nil
}

func (t *Tx) saveBranchStatus(ctx context.Context, projectID uuid.UUID, s BranchStatus) error {
	red := []byte("[]")
	if len(s.Red) > 0 {
		raw, err := json.Marshal(s.Red)
		if err != nil {
			return fmt.Errorf("write the red checks: %w", err)
		}
		red = raw
	}
	lifted := s.LiftedChecks
	if lifted == nil {
		lifted = []string{}
	}
	if err := t.q.SaveDefaultBranchCheck(ctx, sqlcgen.SaveDefaultBranchCheckParams{
		ProjectID: projectID, State: cmp.Or(s.State, BranchUnknown), HeadSha: s.HeadSHA, RedChecks: red, Error: s.Error,
		CheckedAt: s.CheckedAt, HeldSince: s.HeldSince, LiftedAt: s.LiftedAt, LiftedByUserID: s.LiftedByUserID,
		LiftedChecks: lifted, RepairTaskID: s.RepairTaskID, RepairHeadSha: s.RepairHeadSHA,
	}); err != nil {
		return fmt.Errorf("store the default branch: %w", err)
	}
	return nil
}

// openRepairTask returns the open repair task of this repository and branch, or
// nil.
func openRepairTask(ctx context.Context, q *sqlcgen.Queries, key string) (*uuid.UUID, error) {
	rows, err := q.ListOpenRepairTasks(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("list the repair tasks: %w", err)
	}
	for _, r := range rows {
		if branchKey(r.RepositoryUrl, r.DefaultBranch) == key {
			return &r.TaskID, nil
		}
	}
	return nil, nil //nolint:nilnil // No task is an answer.
}

// createRepairTask files the urgent task that makes the default branch green.
func (t *Tx) createRepairTask(ctx context.Context, p sqlcgen.Project, key string, s BranchStatus) (sqlcgen.Task, error) {
	version, err := workflow.Newest(ctx, t.q, p.WorkflowID)
	if err != nil {
		return sqlcgen.Task{}, err
	}
	title, description := repairTask(p.RepositoryUrl, p.DefaultBranch, s)
	row, err := t.q.InsertTask(ctx, sqlcgen.InsertTaskParams{
		ProjectID: p.ID, Title: title, Description: description, Priority: string(gen.PriorityUrgent),
		State: InitialState(CreatorSystem, "", version.Steps), CreatedBy: CreatorSystem,
	})
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("insert the repair task: %w", err)
	}
	if err := t.q.InsertRepairTask(ctx, sqlcgen.InsertRepairTaskParams{TaskID: row.ID, BranchKey: key}); err != nil {
		return sqlcgen.Task{}, fmt.Errorf("store the repair task: %w", err)
	}
	if err := t.RecordStay(ctx, row.ID); err != nil {
		return sqlcgen.Task{}, err
	}
	t.TaskCreated(row)
	return row, nil
}

// code puts a text from outside into a code span.
func code(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }

// repairTask returns the title and the description of a repair task.
func repairTask(repositoryURL, branch string, s BranchStatus) (string, string) {
	title := cutText("Repair the default branch "+branch+": "+s.Red[0].Name+" is red", maxTitle)
	var b strings.Builder
	fmt.Fprintf(&b, "The default branch %s of %s is red. windkraft holds the merges of the project until it is green again.\n\n", code(branch), code(repositoryURL))
	fmt.Fprintf(&b, "Commit: %s\n\nRed checks:\n\n", code(s.HeadSHA))
	for i, c := range s.Red {
		if i == maxListedChecks {
			fmt.Fprintf(&b, "- and %d more\n", len(s.Red)-i)
			break
		}
		if c.URL == "" {
			fmt.Fprintf(&b, "- %s\n", code(c.Name))
			continue
		}
		fmt.Fprintf(&b, "- %s: <%s>\n", code(c.Name), strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20").Replace(c.URL))
	}
	b.WriteString("\nCheck first whether the branch is still red. Then make the smallest change that makes it green.\n")
	return title, b.String()
}

// notifyRed tells the owner that the merges are held, with the repair task.
func (t *Tx) notifyRed(ctx context.Context, repairTaskID uuid.UUID) error {
	if t.s.notify == nil {
		return nil
	}
	row, err := t.q.GetTask(ctx, repairTaskID)
	if err != nil {
		return fmt.Errorf("load the repair task: %w", err)
	}
	if err := t.s.notify.Notify(ctx, t.q, Notification{
		Kind: NotifyNeedsPerson, Reason: ReasonDefaultBranchRed, Audience: gen.AttentionAudiencePerson, Level: LevelImportant,
		TaskID: row.ID, ProjectID: row.ProjectID, TaskNumber: row.Number, Title: cutTitle(row.Title), OccurredAt: t.s.now(),
	}); err != nil {
		return fmt.Errorf("store the notification: %w", err)
	}
	notifier := t.s.notify
	t.After(func(context.Context) { notifier.Wake() })
	return nil
}

// cancelHeldMerges cancels the pending merge checks of the held tasks. A task
// stays on its merge step in checking and gets a new check after the hold, so
// the time it was held never counts.
func (t *Tx) cancelHeldMerges(ctx context.Context) error {
	checks, err := t.q.ListHeldMergeChecks(ctx)
	if err != nil {
		return fmt.Errorf("list the held merge checks: %w", err)
	}
	for _, c := range checks {
		// The lock of the task comes first, like for the report of a check.
		row, err := t.q.GetTaskForUpdate(ctx, c.TaskID)
		if err != nil {
			return fmt.Errorf("lock the task: %w", err)
		}
		if err := t.q.CancelCheck(ctx, c.ID); err != nil {
			return fmt.Errorf("cancel the check: %w", err)
		}
		t.TaskChanged(row)
		if hub := t.s.hub; hub != nil {
			t.After(func(ctx context.Context) {
				if err := hub.CancelCheck(ctx, c.RunnerID, c.ID); err != nil {
					t.s.logger.WarnContext(ctx, "cancel check", "check_id", c.ID, "error", err)
				}
			})
		}
	}
	return nil
}

// cancelHeldMerges covers a task that reaches its merge step during a hold.
func (t *tick) cancelHeldMerges(ctx context.Context, q *sqlcgen.Queries) error {
	checks, err := q.ListHeldMergeChecks(ctx)
	if err != nil {
		return fmt.Errorf("list the held merge checks: %w", err)
	}
	if len(checks) == 0 {
		return nil
	}
	return t.s.Do(ctx, func(tx *Tx) error { return tx.cancelHeldMerges(ctx) })
}

// atMergeStep reports whether the step of a waiting check is a merge.
func (t *tick) atMergeStep(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListCheckingTasksWithoutCheckRow) (bool, error) {
	if w.StepKey == nil {
		return false, nil
	}
	project, err := q.GetProject(ctx, w.ProjectID)
	if err != nil {
		return false, fmt.Errorf("load the project: %w", err)
	}
	version, err := workflow.OfTask(ctx, q, w.WorkflowRevisionID, w.WorkflowID, project.WorkflowID)
	if err != nil {
		return false, err
	}
	return mergeStep(version.Steps, *w.StepKey), nil
}

func mergeStep(steps []gen.Step, key string) bool {
	return slices.ContainsFunc(steps, func(s gen.Step) bool {
		return s.Key == key && s.Check != nil && s.Check.Action == gen.MergePullRequest
	})
}

// isMergeAction reports whether a check that ended ok saw a merge.
func isMergeAction(action string) bool {
	return action == string(gen.MergePullRequest) || action == string(gen.WaitForMerge)
}

// LiftMergeHold lets the merges of a project go on although the default branch
// is red, until it is green or a check with another name turns red.
func (s *Service) LiftMergeHold(ctx context.Context, projectID, userID uuid.UUID) error {
	return s.Do(ctx, func(tx *Tx) error {
		if _, err := tx.q.GetProjectForShareTask(ctx, projectID); db.IsNoRows(err) {
			return problem.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("lock the project: %w", err)
		}
		if _, err := tx.q.GetDefaultBranchCheckForUpdate(ctx, projectID); db.IsNoRows(err) {
			return problem.InvalidState("The merges of the project are not held")
		} else if err != nil {
			return fmt.Errorf("read the default branch: %w", err)
		}
		status, err := tx.branchStatus(ctx, projectID)
		if err != nil {
			return err
		}
		switch {
		case status.HeldSince == nil:
			return problem.InvalidState("The merges of the project are not held")
		case status.LiftedAt != nil:
			return problem.InvalidState("The hold is already lifted")
		}
		now := s.now()
		status.LiftedAt, status.LiftedByUserID = &now, &userID
		for _, c := range status.Red {
			status.LiftedChecks = append(status.LiftedChecks, c.Name)
		}
		if err := tx.saveBranchStatus(ctx, projectID, status); err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindProject, ID: projectID, ProjectID: &projectID})
		tx.After(func(context.Context) { s.Wake() })
		return nil
	})
}

// ForgetDefaultBranches deletes the state of every project. A server without a
// GitHub App calls it, so an old hold cannot stay.
func (s *Service) ForgetDefaultBranches(ctx context.Context) error {
	if err := sqlcgen.New(s.pool).DeleteDefaultBranchChecks(ctx); err != nil {
		return errors.Join(errors.New("forget the default branches"), err)
	}
	return nil
}

// MergeHeldSince returns since when the merge of a task is held, or nil. Only a
// task on a merge step is held.
func MergeHeldSince(ctx context.Context, q *sqlcgen.Queries, t sqlcgen.Task) (*time.Time, error) {
	if t.State != StateActive || t.StepStatus == nil || *t.StepStatus != StatusChecking || t.StepKey == nil {
		return nil, nil
	}
	since, err := q.GetMergeHeldSince(ctx, t.ID)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the merge hold: %w", err)
	}
	project, err := q.GetProject(ctx, t.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("load the project: %w", err)
	}
	version, err := workflow.OfTask(ctx, q, t.WorkflowRevisionID, t.WorkflowID, project.WorkflowID)
	if err != nil {
		return nil, err
	}
	if !mergeStep(version.Steps, *t.StepKey) {
		return nil, nil
	}
	return since, nil
}

// BranchChanged looks at a project again, for example after its repository or
// its default branch changed.
func (s *Service) BranchChanged(projectID uuid.UUID) {
	if s.merged != nil {
		s.merged(projectID)
	}
	s.Wake()
}

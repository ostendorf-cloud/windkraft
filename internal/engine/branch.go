// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

var (
	conventionalTitle = regexp.MustCompile(`^([a-z]+)(?:\([^)]+\))?!?:\s+`)
	branchSeparator   = regexp.MustCompile(`[^a-z0-9]+`)
)

func titleBranch(title string, number int64) string {
	kind := "chore"
	title = strings.TrimSpace(title)
	if m := conventionalTitle.FindStringSubmatch(title); m != nil && slices.Contains(wire.TaskBranchTypes, m[1]) {
		kind, title = m[1], title[len(m[0]):]
	}
	slug := strings.Trim(branchSeparator.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if slug == "" {
		slug = fmt.Sprintf("task-%d", number)
	}
	name := kind + "/" + slug
	return strings.TrimRight(name[:min(len(name), wire.MaxTaskBranch)], "-")
}

// A concurrent claim aborts the transaction. Recheck the task and all candidates.
func (s *Service) withBranchRetry(ctx context.Context, fn func(*Tx) error) error {
	var err error
	for range 3 {
		err = s.Do(ctx, fn)
		if !db.IsUniqueViolation(err, "tasks_project_id_branch_key") {
			break
		}
	}
	return err
}

func (tx *Tx) assignBranch(ctx context.Context, row *sqlcgen.Task) error {
	name, err := chooseBranch(ctx, tx.q, *row, titleBranch(row.Title, row.Number))
	if err != nil {
		return err
	}
	n, err := tx.q.SetTaskBranchIdle(ctx, sqlcgen.SetTaskBranchIdleParams{ID: row.ID, Branch: name})
	if err != nil {
		return fmt.Errorf("assign branch: %w", err)
	}
	if n == 0 {
		return errSkip
	}
	row.Branch = name
	tx.Publish(events.Event{Kind: events.KindTask, ID: row.ID, TaskID: &row.ID, ProjectID: &row.ProjectID})
	return nil
}

// NameIdleBranches upgrades tasks that can safely change branch before scheduling.
func (s *Service) NameIdleBranches(ctx context.Context) error {
	q := sqlcgen.New(s.pool)
	var after int64
	for {
		page, err := q.ListTemporaryBranches(ctx, after)
		if err != nil {
			return fmt.Errorf("list temporary branches: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		for _, task := range page {
			after = task.Number
			err = s.withBranchRetry(ctx, func(tx *Tx) error {
				row, err := tx.q.GetTaskForUpdate(ctx, task.ID)
				if db.IsNoRows(err) {
					return nil
				}
				if err != nil {
					return fmt.Errorf("lock task: %w", err)
				}
				if !strings.HasPrefix(row.Branch, "windkraft/") || row.State == StateDone || row.State == StateCanceled {
					return nil
				}
				return tx.assignBranch(ctx, &row)
			})
			if err != nil && !errors.Is(err, errSkip) {
				return err
			}
		}
	}
}

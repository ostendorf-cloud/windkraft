// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// ErrBehind asks for the repository-specific rebase and regeneration checks.
var ErrBehind = errors.New("the default branch moved")

// PublicationSubject checks the checkout and mirror independently. A read-only
// task can still point at an earlier ancestor after the default branch moves.
func (w *Workspace) PublicationSubject(ctx context.Context, f *wire.Start, in wire.PublicationInput) (string, error) {
	invalid := errors.New("the checkout or remote does not match the reviewed change")
	repo, err := wire.ParseRepository(f.RepositoryURL)
	key, ok := w.TaskRepository(f.TaskID)
	branch, base, known := w.TaskBranch(f.TaskID)
	if err != nil || !ok || !known || repo.Key() != key || branch != f.Branch || base != f.DefaultBranch || branch == base || f.PendingPushCommit != "" || !wire.ValidCommit(in.Head) {
		return "", invalid
	}
	mirror, clone, release, err := w.taskClone(ctx, f.TaskID)
	defer release()
	if err != nil {
		return "", err
	}
	if err = w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	target := "refs/remotes/origin/" + base
	remote := "refs/remotes/origin/" + branch
	current, err := w.gitOutput(ctx, gitQuickTimeout, clone, "symbolic-ref", "HEAD")
	if err != nil || strings.TrimSpace(current) != ref {
		return "", invalid
	}
	status, err := w.gitOutput(ctx, gitQuickTimeout, clone, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil || status != "" {
		return "", invalid
	}
	for _, dir := range []string{mirror, clone} {
		tip, err := w.revParse(ctx, dir, ref)
		if err != nil || tip != in.Head {
			return "", invalid
		}
	}
	if in.Reason != "" {
		if f.BranchPushed || in.Linked != "" || w.refExists(ctx, mirror, remote) || w.refExists(ctx, clone, remote) || !w.isAncestor(ctx, mirror, in.Head, target) {
			return "", invalid
		}
		return "", nil
	}
	tip, err := w.revParse(ctx, mirror, remote)
	if err != nil || !f.BranchPushed || tip != in.Head || w.isAncestor(ctx, mirror, in.Head, target) {
		return "", invalid
	}
	if !w.isAncestor(ctx, mirror, target, in.Head) {
		return "", ErrBehind
	}
	subject, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "log", "--max-count=1", "--format=%s", in.Head)
	return strings.TrimSpace(subject), err
}

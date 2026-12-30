// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"slices"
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
	expected := in.Head
	if in.PreparedHead != "" {
		if !wire.ValidCommit(in.PreparedHead) || in.Reason != "" {
			return "", invalid
		}
		expected = in.PreparedHead
	}
	for _, dir := range []string{mirror, clone} {
		tip, err := w.revParse(ctx, dir, ref)
		if err != nil || tip != expected {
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
	if in.PreparedHead != "" && !w.isAncestor(ctx, mirror, target, expected) {
		return "", ErrBehind
	}
	subject, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "log", "--max-count=1", "--format=%s", expected)
	if err == nil && !w.isAncestor(ctx, mirror, target, expected) {
		err = ErrBehind
	}
	return strings.TrimSpace(subject), err
}

// checkRewrite checks the candidate in the mirror before requesting a lease.
// The reviewed subjects must survive in order, including for multi-commit work.
func (w *Workspace) checkRewrite(ctx context.Context, mirror, base, head string, in RebaseInput) error {
	invalid := errors.New("the rewritten commits do not satisfy the publication rules")
	rule := in.Rule
	rule.RequireSignature, rule.RequireSignoff = true, true
	if err := rule.Validate(); err != nil {
		return err
	}
	if problems, err := w.checkRange(ctx, mirror, base, head, rule); err != nil || len(problems) != 0 {
		return invalid
	}
	if err := w.scanPush(ctx, mirror, head, in.Base, in.Secrets); err != nil {
		return err
	}
	git := func(args ...string) (string, error) {
		out, err := w.gitOutput(ctx, gitQuickTimeout, mirror, args...)
		return strings.TrimSpace(out), err
	}
	before, err := git("log", "--format=%s", base+".."+in.Head)
	if err != nil || before == "" {
		return invalid
	}
	after, err := git("log", "--format=%s", base+".."+head)
	if err != nil || after != before {
		return invalid
	}
	for _, subject := range strings.Split(after, "\n") {
		if !wire.PublicationTitle(subject, in.TitlePattern, in.TitleLimit) {
			return invalid
		}
	}
	name, err := git("config", "--get", "user.name")
	if err != nil || name == "" {
		return invalid
	}
	email, err := git("config", "--get", "user.email")
	if err != nil || email == "" {
		return invalid
	}
	user := name + " <" + email + ">"
	raw, err := git("log", "--format=%cn <%ce>%x1f%(trailers:key=Signed-off-by,valueonly,separator=%x1f)%x1e", base+".."+head)
	if err != nil || raw == "" {
		return invalid
	}
	for _, rec := range strings.Split(raw, "\x1e") {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		fields := strings.Split(strings.TrimSpace(rec), "\x1f")
		if fields[0] != user || !slices.Contains(fields[1:], user) {
			return invalid
		}
	}
	return nil
}

// PushPrepared checks the exact candidate left by the helper, under the same
// mirror lock as the push. The lease still names the previously reviewed tip.
func (w *Workspace) PushPrepared(ctx context.Context, in RebaseInput, candidate string) error {
	mirror, clone, release, err := w.taskClone(ctx, in.TaskID)
	defer release()
	if err != nil {
		return err
	}
	ref := "refs/heads/" + in.Branch
	base := "refs/remotes/origin/" + in.Base
	if in.Authorize == nil || !wire.ValidTaskBranch(in.Branch) || !wire.ValidBranch(in.Base) || in.Branch == in.Base || !wire.ValidCommit(candidate) || !wire.ValidCommit(in.Head) || candidate == in.Head {
		return errors.New("invalid prepared publication")
	}
	if err := w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return err
	}
	for _, dir := range []string{mirror, clone} {
		tip, err := w.revParse(ctx, dir, ref)
		if err != nil || tip != candidate {
			return errors.New("prepared branch changed")
		}
	}
	remote, err := w.revParse(ctx, mirror, "refs/remotes/origin/"+in.Branch)
	if err != nil || remote != in.Head {
		return errors.New("reviewed remote changed")
	}
	if !w.isAncestor(ctx, mirror, base, candidate) {
		return ErrBehind
	}
	if err := w.checkRewrite(ctx, mirror, base, candidate, in); err != nil {
		return err
	}
	if err := in.Authorize(ctx, candidate); err != nil {
		return err
	}
	if err := w.git(ctx, gitPushTimeout, mirror, "push", "--quiet", "--force-with-lease="+ref+":"+in.Head, "--", "origin", candidate+":"+ref); err != nil {
		if !w.remoteIs(ctx, mirror, ref, candidate) {
			return err
		}
		ctx = context.WithoutCancel(ctx)
	}
	return w.recordPush(ctx, clone, in.Branch, candidate)
}

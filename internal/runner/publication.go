// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

type publicationPR struct {
	URL                string `json:"html_url"`
	Number             int
	Draft              bool
	Title, Body, State string
	Head, Base         struct {
		Ref, SHA string
		Repo     struct {
			FullName string `json:"full_name"`
		}
	}
	Labels []struct{ Name string }
}

var privateText = regexp.MustCompile("(?i)#[0-9]+|co-authored-by:|generated (with|by) (an? )?(ai|claude|codex|chatgpt)")

type publisher struct {
	input    wire.PublicationInput
	start    *wire.Start
	repo     wire.Repository
	exec     checks.Exec
	confirm  func(context.Context) error
	expected int
}

func (p publisher) validTitle(title string) bool {
	return wire.PublicationTitle(title, p.input.TitlePattern, p.input.TitleLimit) && !privateText.MatchString(title)
}

func (p publisher) github(ctx context.Context, write bool, args ...string) (string, error) {
	if write {
		current, err := p.lookup(ctx)
		if err != nil || current.Number != p.expected {
			return "", errors.New("the open pull request changed before publication")
		}
		if err := p.confirm(ctx); err != nil {
			return "", err
		}
	}
	out, err := p.exec(ctx, "gh", args...)
	if err != nil || out.ExitCode != 0 {
		return "", errors.New("GitHub did not confirm the operation")
	}
	return out.Stdout, nil
}

func (p publisher) lookup(ctx context.Context) (publicationPR, error) {
	var zero publicationPR
	path := "repos/" + p.repo.Slug() + "/pulls?state=open&head=" + url.QueryEscape(p.repo.Owner+":"+p.start.Branch)
	raw, err := p.github(ctx, false, "api", path)
	var list []publicationPR
	if err != nil || json.Unmarshal([]byte(raw), &list) != nil || list == nil || len(list) > 1 {
		return zero, errors.New("cannot establish the open pull request")
	}
	if len(list) == 0 {
		if p.input.Linked != "" {
			return zero, errors.New("the linked pull request is missing")
		}
		return zero, nil
	}
	pr := list[0]
	parsed, err := checks.ParsePullRequest(pr.URL, p.start.RepositoryURL)
	if err != nil || pr.Number <= 0 || !strings.EqualFold(parsed.URL(), fmt.Sprintf("https://github.com/%s/pull/%d", p.repo.Slug(), pr.Number)) || pr.State != "open" || pr.Head.Ref != p.start.Branch || pr.Base.Ref != p.start.DefaultBranch || pr.Head.SHA != p.input.Head || !strings.EqualFold(pr.Head.Repo.FullName, p.repo.Slug()) || !strings.EqualFold(pr.Base.Repo.FullName, p.repo.Slug()) || p.input.Linked != "" && !strings.EqualFold(pr.URL, p.input.Linked) {
		return zero, errors.New("the pull request does not match the reviewed branch")
	}
	return pr, nil
}

func (p publisher) promote(ctx context.Context, pr publicationPR) error {
	p.expected = pr.Number
	if _, err := p.github(ctx, true, "pr", "ready", pr.URL); err != nil {
		if errors.Is(err, errNotConfirmed) || errors.Is(err, workspace.ErrBehind) {
			return err
		}
		current, lookupErr := p.lookup(ctx)
		if lookupErr != nil || current.Number != pr.Number || current.Draft {
			return err
		}
	}
	return nil
}

func (p publisher) open(ctx context.Context, pr publicationPR, title, body string) (string, string, error) {
	const failed = "GitHub did not confirm the reviewed pull request. Retry after checking its state."
	if pr.Number == 0 {
		args := []string{"pr", "create", "--repo", p.repo.Slug(), "--head", p.start.Branch, "--base", p.start.DefaultBranch, "--title", title, "--body", body}
		if p.input.Draft {
			args = append(args, "--draft")
		}
		_, createErr := p.github(ctx, true, args...)
		if errors.Is(createErr, workspace.ErrBehind) {
			return "", failed, createErr
		}
		actual, err := p.lookup(ctx)
		if err != nil || actual.Number == 0 || actual.Body != body || actual.Title != title || errors.Is(createErr, errNotConfirmed) {
			return "", failed, nil
		}
		pr = actual
	}
	p.expected = pr.Number
	if pr.Draft && !p.input.Draft {
		if err := p.promote(ctx, pr); err != nil {
			return "", "Could not mark the draft ready for review.", err
		}
	}
	if pr.Body != body || !p.validTitle(pr.Title) {
		args := []string{"api", "--method", "PATCH", fmt.Sprintf("repos/%s/pulls/%d", p.repo.Slug(), pr.Number), "-f", "body=" + body}
		if !p.validTitle(pr.Title) {
			args = append(args, "-f", "title="+title)
		}
		if _, err := p.github(ctx, true, args...); err != nil {
			if errors.Is(err, errNotConfirmed) || errors.Is(err, workspace.ErrBehind) {
				return "", failed, err
			}
			actual, lookupErr := p.lookup(ctx)
			if lookupErr != nil || actual.Number != pr.Number || actual.Body != body || !p.validTitle(actual.Title) {
				return "", failed, nil
			}
			pr = actual
		}
	}
	note := "Opened the reviewed pull request without a model."
	if p.input.PictureNote != "" {
		note += " " + p.input.PictureNote
	}
	for _, label := range p.input.Labels {
		if pr.hasLabel(label) {
			continue
		}
		raw, err := p.github(ctx, false, "api", "repos/"+p.repo.Slug()+"/labels/"+url.PathEscape(label))
		var existing struct{ Name string }
		if err != nil || json.Unmarshal([]byte(raw), &existing) != nil || existing.Name != label {
			note += " Unavailable label: " + label + "."
			continue
		}
		if _, err := p.github(ctx, true, "api", "--method", "POST", fmt.Sprintf("repos/%s/issues/%d/labels", p.repo.Slug(), pr.Number), "-f", "labels[]="+label); err != nil {
			if errors.Is(err, errNotConfirmed) || errors.Is(err, workspace.ErrBehind) {
				return "", failed, err
			}
			actual, lookupErr := p.lookup(ctx)
			if lookupErr != nil || actual.Number != pr.Number || !actual.hasLabel(label) {
				return "", failed, nil
			}
			pr = actual
		}
	}
	actual, err := p.lookup(ctx)
	if err != nil || actual.URL != pr.URL || actual.Body != body || actual.Draft && !p.input.Draft || !p.validTitle(actual.Title) {
		return "", failed, nil
	}
	return actual.URL, note, nil
}

func (pr publicationPR) hasLabel(label string) bool {
	for _, l := range pr.Labels {
		if l.Name == label {
			return true
		}
	}
	return false
}

func (r *Runner) publish(parent context.Context, u *run, f *wire.Start) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(f.TimeoutSecs)*time.Second)
	defer cancel()
	go func() {
		select {
		case <-u.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	if u.markStartedOnce(false) {
		r.emit(wire.Started{UsageEnabled: new(false), Type: wire.TypeStarted, RunID: f.RunID, Lease: f.Lease}, uuid.Nil)
	}
	fin := wire.Finished{Pushed: new(false)}
	finish := func(outcome, comment, address string) {
		if r.finishStopped(u) {
			return
		}
		if ctx.Err() != nil {
			r.finishWithoutResult(parent, u, wire.Finished{TimedOut: true})
			return
		}
		fields := map[string]string{"outcome": outcome, "comment": u.redact(wire.PlaceResult, comment)}
		if address != "" {
			fields["pull_request_url"] = address
		}
		data, _ := json.Marshal(fields)
		fin.Result = new(string(data))
		if address != "" {
			if problem := r.pullRequestProblem(ctx, f.RepositoryURL, fin.Result); problem != "" {
				r.finishWithoutResult(parent, u, wire.Finished{Error: &problem})
				return
			}
		}
		u.finish(fin)
	}
	block := func(why string) { finish("blocked", why, "") }
	var in wire.PublicationInput
	if json.Unmarshal([]byte(f.Brief), &in) != nil || r.o.Checker == nil || r.o.Checker.Exec == nil {
		block("Missing publication settings.")
		return
	}
	if in.Missing != "" {
		finish("agent_required", in.Missing, "")
		return
	}
	ws := r.o.Workspace
	title, err := ws.PublicationSubject(ctx, f, in)
	behind := errors.Is(err, workspace.ErrBehind)
	retryPreparation := func() {
		if in.Retried {
			block("The default branch moved again after preparation.")
			return
		}
		finish("agent_required", "prepare again", "")
	}
	if behind && in.PreparedHead != "" {
		retryPreparation()
		return
	}
	if err != nil && !behind {
		block("The checkout or remote differs from the reviewed work.")
		return
	}
	diff, change, err := ws.DiffIdentity(ctx, f.TaskID, f.Branch, f.DefaultBranch)
	if err != nil || diff == "" || diff != in.Diff {
		block("The reviewed diff changed.")
		return
	}
	fin.CheckedHead, fin.DiffIdentity, fin.ChangeIdentity = in.Head, &diff, &change
	repo, _ := wire.ParseRepository(f.RepositoryURL)
	p := publisher{input: in, start: f, repo: repo, exec: r.o.Checker.Exec, confirm: func(ctx context.Context) error {
		if _, err := ws.PublicationSubject(ctx, f, in); err != nil && (!behind || !errors.Is(err, workspace.ErrBehind)) {
			return err
		}
		return r.confirm(ctx, f.TaskID, f.Lease, wire.EffectPublish, wire.Confirm{RunID: &f.RunID, Branch: f.Branch, Commit: in.Head})
	}}
	pr, err := p.lookup(ctx)
	if err != nil {
		block("Cannot verify the pull request for this branch.")
		return
	}
	if in.Reason != "" {
		if _, err := ws.PublicationSubject(ctx, f, in); err != nil || pr.Number != 0 {
			block("Cannot verify a clean branch without a pull request.")
			return
		}
		finish("verified_empty", in.Reason, "")
		return
	}
	if in.Title != "" {
		title = in.Title
	}
	body := fmt.Sprintf("## Summary\n\n%s\n\n%s\n\n## Tests\n\n%s\n\n%s", in.Summary, in.Why, in.Tests, in.URL)
	text := title + "\n" + body + "\n" + strings.Join(in.Labels, "\n")
	for _, pic := range in.Attachments {
		text += "\n" + pic.Name + " " + pic.Caption
	}
	if _, matches := u.secretSet().Redact(pr.Title); len(matches) > 0 {
		block("The existing title failed the privacy check.")
		return
	}
	if _, matches := u.secretSet().Redact(text); len(matches) > 0 || privateText.MatchString(text) {
		block("The publication text failed the privacy check.")
		return
	}
	if in.Title != "" && !p.validTitle(title) {
		block("The suggested title does not satisfy the project rules.")
		return
	}
	if (in.NeedsTitle && in.Title == "") || !p.validTitle(title) {
		finish("agent_required", "supply a compliant title.", "")
		return
	}
	if violations, err := ws.CheckPushRule(ctx, f.TaskID, f.Branch, f.DefaultBranch, f.PushRule); err != nil || len(violations) > 0 {
		block("The reviewed branch failed the project push checks.")
		return
	}
	if !behind && in.PreparedHead == "" {
		fin.PushedCommit = &in.Head
		address, note, err := p.open(ctx, pr, title, body)
		if !errors.Is(err, workspace.ErrBehind) {
			if address == "" {
				block(note)
				return
			}
			if len(in.Attachments) > 0 {
				current, err := p.lookup(ctx)
				if err != nil || current.URL != address {
					block("The pull request changed before attaching pictures.")
					return
				}
				note += p.attachPictures(ctx, ws, current)
			}
			finish("opened", note, address)
			return
		}
		behind = true
		pr, err = p.lookup(ctx)
		if err != nil {
			block("Cannot verify the pull request after the default branch moved.")
			return
		}
	}
	if in.Retried && in.PreparedHead == "" {
		block("The default branch moved again after the checked retry.")
		return
	}
	if pr.Draft && !in.Draft {
		if err := p.promote(ctx, pr); err != nil {
			block("Could not mark the draft ready for review.")
			return
		}
	}
	if !in.GitOnly && in.PreparedHead == "" {
		finish("agent_required", "rebase and run the project checks.", "")
		return
	}
	u.keepMeta(func(m *runMeta) { m.PushState = &pushState{Expected: in.Head} })
	confirmed := false
	rewrite := workspace.RebaseInput{TitlePattern: in.TitlePattern, TitleLimit: in.TitleLimit, TaskID: f.TaskID, RepositoryURL: f.RepositoryURL, Branch: f.Branch, Base: f.DefaultBranch, Head: in.Head, Secrets: u.secretSet(), Rule: f.PushRule, Authorize: func(ctx context.Context, tip string) error {
		e := r.authorizePush(ctx, u, f.Branch, tip, in.Head)
		confirmed = e == nil
		return e
	}}
	head := in.PreparedHead
	if head == "" {
		head, err = ws.RebaseBranch(ctx, rewrite)
	} else {
		err = ws.PushPrepared(ctx, rewrite, head)
	}
	r.settlePush(ctx, u, f.Branch, &fin)
	if in.PreparedHead != "" && errors.Is(err, workspace.ErrBehind) && !confirmed {
		retryPreparation()
		return
	}
	if errors.Is(err, workspace.ErrConflict) {
		finish("agent_required", "classify the rebase conflict and repair only generated files.", "")
		return
	}
	// settlePush reports failed attempts only when origin still has
	// the expected tip. A missing confirmation must never trigger help.
	if confirmed && err != nil && len(fin.FailedPushes) == 1 && in.PreparedHead == "" {
		finish("agent_required", "the checked push was refused.", "")
		return
	}
	if err != nil || head != fin.VerifiedPush {
		block("The checked rebase or push was not confirmed.")
		return
	}
	diff, change, err = ws.DiffIdentity(ctx, f.TaskID, f.Branch, f.DefaultBranch)
	if err != nil {
		block("Could not verify the rebased change.")
		return
	}
	fin.CheckedHead = head
	fin.PushedCommit = &head
	fin.BranchMoved, fin.MovedTipPushed = new(true), new(true)
	finish("rebased", "Rebased the reviewed branch.", "")
}

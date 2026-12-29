// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// PreReview compares two fetched tips without preparing a task checkout.
func (w *Workspace) PreReview(ctx context.Context, req gen.RunnerPreReview) (gen.RunnerPreReviewFinished, error) {
	r := gen.RunnerPreReviewFinished{Type: "pre_review_finished", CheckId: req.CheckId, Lease: req.Lease, Status: "indeterminate", Conflicts: []string{}, Collisions: []gen.NumberCollision{}}
	repo, err := wire.ParseRepository(req.RepositoryUrl)
	if err != nil || !wire.ValidTaskBranch(req.Branch) || !wire.ValidBranch(req.Target) {
		return r, errors.New("invalid comparison request")
	}
	dir, err := w.repoDir(repo)
	if err != nil {
		return r, err
	}
	defer w.lock(repo.Key())()
	if err = w.ensureClone(ctx, dir, req.RepositoryUrl); err != nil {
		return r, err
	}
	if r.TaskTip, err = w.fetchedTip(ctx, dir, req.Branch); err != nil || r.TaskTip == "" {
		return r, errors.New("missing task tip")
	}
	if r.TargetTip, err = w.fetchedTip(ctx, dir, req.Target); err != nil || r.TargetTip == "" {
		return r, errors.New("missing target tip")
	}
	run := func(in io.Reader, args ...string) (string, error) {
		return w.run(ctx, gitQuickTimeout, dir, args[0], in, diffEnv, append([]string{"--literal-pathspecs", "-c", "core.attributesFile=" + os.DevNull}, args...))
	}
	line := func(args ...string) (string, error) { out, e := run(nil, args...); return strings.TrimSpace(out), e }
	if err = refuseLocalAttributes(dir, line); err != nil {
		return r, err
	}
	base, err := line("merge-base", r.TargetTip, r.TaskTip)
	if err != nil || !wire.ValidCommit(base) {
		return r, errors.New("missing merge base")
	}
	out, err := run(nil, "merge-tree", "--write-tree", "--name-only", "-z", r.TargetTip, r.TaskTip)
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return r, err
		}
		paths, e := conflictPaths(out)
		if e != nil {
			return r, e
		}
		attrs, e := attributes(run, r.TargetTip, paths)
		if e != nil {
			return r, e
		}
		budget := sampleBytes
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return r, err
			}
			if !attrs[p.path][attrGenerated] {
				if !takeEvidence(&r, &budget, len(p.path)) {
					break
				}
				r.Conflicts = append(r.Conflicts, p.path)
			}
		}
	}
	if err = compareNumbers(ctx, run, base, &r); err != nil {
		return r, err
	}
	r.Status = "clean"
	if len(r.Collisions)+len(r.Conflicts) > 0 {
		r.Status = "confirmed"
	}
	return r, nil
}

// conflictPaths skips the tree ID and stops at the empty field before
// merge-tree's diagnostic records. A path can include spaces and newlines.
func conflictPaths(out string) ([]change, error) {
	tree, rest, _ := strings.Cut(out, "\x00")
	names, _, ok := strings.Cut(rest, "\x00\x00")
	if !wire.ValidCommit(tree) || !ok || names == "" || strings.HasPrefix(names, "\x00") {
		return nil, errors.New("invalid merge conflict list")
	}
	var paths []change
	for p := range strings.SplitSeq(names, "\x00") {
		paths = append(paths, change{path: p})
	}
	return paths, nil
}

type series struct{ dir, separator, extension, number string }

func numbered(p string) (series, string, bool) {
	dir, name := path.Split(p)
	tail := strings.TrimLeft(name, "0123456789")
	if tail == name || tail == "" {
		return series{}, "", false
	}
	n := strings.TrimLeft(name[:len(name)-len(tail)], "0")
	if n == "" {
		n = "0"
	}
	ext := path.Ext(tail)
	stem := strings.TrimSuffix(tail, ext)
	stem = strings.TrimSuffix(strings.TrimSuffix(stem, ".up"), ".down")
	return series{dir, tail[:1], ext, n}, stem, true
}

// Reserve separate space for each kind of finding. Even with six-byte JSON
// escapes and record overhead, both samples fit in one text frame.
const sampleBytes = wire.MaxTextFrame / 16

func takeEvidence(r *gen.RunnerPreReviewFinished, budget *int, size int) bool {
	*budget -= size + 96
	if *budget < 0 {
		r.Truncated = new(true)
		return false
	}
	return true
}

func compareNumbers(ctx context.Context, run func(io.Reader, ...string) (string, error), base string, r *gen.RunnerPreReviewFinished) error {
	raw, err := run(nil, "diff", "--raw", "-z", "-M", "--diff-filter=AR", base, r.TaskTip, "--")
	if err != nil || raw == "" {
		return err
	}
	var candidates, live []change
	wanted := map[series]bool{}
	sources := map[string]string{}
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for len(fields) > 0 {
		meta := strings.Fields(fields[0])
		if len(meta) != 5 || len(fields) < 2 {
			return errors.New("invalid diff")
		}
		if strings.HasPrefix(meta[4], "R") {
			if len(fields) < 3 {
				return errors.New("invalid rename")
			}
			sources[fields[2]] = fields[1]
			fields = fields[1:]
		}
		if strings.HasPrefix(meta[1], "100") {
			if k, _, ok := numbered(fields[1]); ok {
				wanted[k] = true
				candidates = append(candidates, change{path: fields[1]})
			}
		}
		fields = fields[2:]
	}
	if len(candidates) == 0 {
		return nil
	}
	tree, err := run(nil, "ls-tree", "-rz", r.TargetTip)
	if err != nil {
		return err
	}
	for row := range strings.SplitSeq(tree, "\x00") {
		_, p, ok := strings.Cut(row, "\t")
		if ok && strings.HasPrefix(row, "100") {
			if k, _, valid := numbered(p); valid && wanted[k] {
				live = append(live, change{path: p})
			}
		}
	}
	attrs, err := attributes(run, r.TargetTip, append(candidates, live...))
	if err != nil {
		return err
	}
	bySeries := map[series][]string{}
	for _, f := range live {
		if attrs[f.path][attrNumbered] {
			k, _, _ := numbered(f.path)
			bySeries[k] = append(bySeries[k], f.path)
		}
	}
	type pair struct {
		k    series
		a, b string
	}
	budget := sampleBytes
	seen := map[pair]bool{}
	for _, f := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !attrs[f.path][attrNumbered] {
			continue
		}
		k, a, _ := numbered(f.path)
		source, old, _ := numbered(sources[f.path])
		for _, p := range bySeries[k] {
			if err := ctx.Err(); err != nil {
				return err
			}
			_, b, _ := numbered(p)
			key := pair{k, a, b}
			if a == b || source == k && old == b || seen[key] {
				continue
			}
			if !takeEvidence(r, &budget, len(f.path)+len(p)+len(k.number)) {
				return nil
			}
			seen[key] = true
			r.Collisions = append(r.Collisions, gen.NumberCollision{Number: k.number, Path: f.path, CompetingPath: p})
		}
	}
	return nil
}

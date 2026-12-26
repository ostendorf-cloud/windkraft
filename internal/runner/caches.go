// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// DefaultCacheInterval is how often the caches of the projects are trimmed.
const DefaultCacheInterval = time.Hour

// diskSpace returns what the runner user may still write on the volume of dir and its size.
func diskSpace(dir string) (free, total uint64, err error) {
	usage, err := disk.Usage(dir)
	if err != nil {
		return 0, 0, err
	}
	return usage.Free, usage.Total, nil
}

// diskProblem returns why the runner takes no work for lack of space, or "". Figures that cannot
// be read are no problem: a full disk then shows when something is written.
func (r *Runner) diskProblem() string {
	free, total, err := r.o.DiskSpace(r.o.Workspace.Root())
	if err != nil {
		r.log.Warn("read the free space of the work directory", "error", err)
		return ""
	}
	limit := workspace.NearlyFull(total)
	if free >= limit {
		return ""
	}
	return fmt.Sprintf("the disk of the work directory is nearly full: %s of %s are free, and the runner takes work from %s on",
		gib(free), gib(total), gib(limit))
}

func gib(bytes uint64) string { return fmt.Sprintf("%.1f GiB", float64(bytes)/(1<<30)) }

// cacheLoop trims the caches of the projects at once, every interval and when asked.
func (r *Runner) cacheLoop(ctx context.Context) {
	ticker := time.NewTicker(r.o.CacheInterval)
	defer ticker.Stop()
	for {
		r.trimCaches(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.trimWake:
		}
	}
}

// wakeTrim asks for a trim of the caches now.
func (r *Runner) wakeTrim() {
	select {
	case r.trimWake <- struct{}{}:
	default:
	}
}

func (r *Runner) trimCaches(ctx context.Context) {
	free, total, err := r.o.DiskSpace(r.o.Workspace.Root())
	if err != nil {
		r.log.Warn("the caches are not trimmed: read the free space of the work directory", "error", err)
		return
	}
	done, err := r.o.Workspace.TrimCaches(ctx, workspace.CacheTrim{
		Now: r.o.Now(), Free: free, Total: total,
		Live: r.liveRepositories,
		Lock: func() func() {
			r.cacheMu.Lock()
			return r.cacheMu.Unlock
		},
	})
	if done.Removed > 0 {
		r.log.Info("trimmed the caches of the projects", "before", gib(done.Before), "removed", gib(done.Removed))
	}
	if err != nil && ctx.Err() == nil {
		r.log.Warn("trim the caches of the projects", "error", err)
	}
}

// liveRepositories are the keys of the repositories that have a live run.
func (r *Runner) liveRepositories() map[string]bool {
	live := r.liveRuns()
	r.mu.Lock()
	tasks := make([]*run, 0, len(live))
	for _, id := range live {
		if run := r.runs[id]; run != nil {
			tasks = append(tasks, run)
		}
	}
	r.mu.Unlock()
	keys := map[string]bool{}
	for _, run := range tasks {
		if key, ok := r.o.Workspace.TaskRepository(run.taskID); ok {
			keys[key] = true
		}
	}
	return keys
}

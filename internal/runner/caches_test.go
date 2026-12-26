// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
)

// fakeDisk is a disk of 100 GiB of which free bytes are free.
type fakeDisk struct{ free atomic.Uint64 }

func (d *fakeDisk) space(string) (uint64, uint64, error) { return d.free.Load(), 100 << 30, nil }

func TestARunnerWithANearlyFullDiskTakesNoWork(t *testing.T) {
	t.Parallel()
	disk := &fakeDisk{}
	disk.free.Store(4 << 30)
	results := make(chan bool, 100)
	g := newRig(t, checked(results), func(o *runner.Options) { o.DiskSpace = disk.space })
	start := newStart("mode=ok\n")
	g.start()
	g.srv.send(start)

	got := g.refusal(start)
	if got.Host == nil || got.Host.Cause != gen.Disk {
		t.Fatalf("refused frame = %+v, host %+v, want the cause disk", got, got.Host)
	}
	want := "the disk of the work directory is nearly full: 4.0 GiB of 100.0 GiB are free, and the runner takes work from 5.0 GiB on"
	if got.Reason != want {
		t.Errorf("reason = %q, want %q", got.Reason, want)
	}
	if _, err := os.Stat(mustRunDir(t, g, start)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused run left its directory: %v", err)
	}
	awaitResult(t, results, false)

	disk.free.Store(5 << 30)
	awaitResult(t, results, true)
	g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })
	next := newStart("mode=ok\n")
	g.srv.send(next)
	if fin := g.srv.waitFinished(next.RunID, 1); fin.Error != nil {
		t.Errorf("a run with space failed: %s", *fin.Error)
	}
}

func TestADiskWithoutFiguresRefusesNothing(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.DiskSpace = func(string) (uint64, uint64, error) { return 0, 0, errors.New("no figures") }
	})
	if start, fin := runOne(t, g, "mode=ok\n"); fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
	}
}

// oldEntry makes an entry of the Go cache of a repository that was last used two days ago.
func (g *rig) oldEntry(name string) string {
	g.t.Helper()
	repo := filepath.Join(g.ws.Root(), "caches", "example__shop")
	path := filepath.Join(repo, "cache", "go-build", "00", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		g.t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{path, repo} {
		if err := os.Chtimes(p, old, old); err != nil {
			g.t.Fatal(err)
		}
	}
	return path
}

func awaitRemoved(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return
		}
	}
	t.Fatalf("%s was not removed", path)
}

func TestTheRunnerTrimsItsCachesAtStartAndWhileItIsNotReady(t *testing.T) {
	t.Parallel()
	disk := &fakeDisk{}
	disk.free.Store(1 << 30)
	results := make(chan bool, 100)
	g := newRig(t, checked(results), func(o *runner.Options) {
		o.DiskSpace = disk.space
		o.CacheInterval = 20 * time.Millisecond
	})
	atStart := g.oldEntry("first-a")
	g.start()
	awaitRemoved(t, atStart)

	start := newStart("mode=ok\n")
	g.srv.send(start)
	g.refusal(start)
	awaitResult(t, results, false)
	awaitRemoved(t, g.oldEntry("second-a"))
}

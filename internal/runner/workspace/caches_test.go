// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

const (
	blocks = 4096
	shop   = "example__shop"
	docs   = "example__docs"
)

var trimNow = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

// cacheRig is a work directory whose caches are filled file by file. Sizes are blocks of 4 KiB.
type cacheRig struct {
	t    *testing.T
	ws   *workspace.Workspace
	live map[string]bool
}

func newCacheRig(t *testing.T) *cacheRig {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &cacheRig{t: t, ws: ws, live: map[string]bool{}}
}

func (r *cacheRig) path(elems ...string) string {
	return filepath.Join(append([]string{r.ws.Root(), "caches"}, elems...)...)
}

func (r *cacheRig) age(path string, hours int) {
	r.t.Helper()
	at := trimNow.Add(-time.Duration(hours) * time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		r.t.Fatal(err)
	}
}

// file makes a file of one block that was last used hours ago.
func (r *cacheRig) file(path string, hours int) string {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.age(path, hours)
	return path
}

func (r *cacheRig) entry(repo, name string, hours int) string {
	r.t.Helper()
	return r.file(r.path(repo, "cache", "go-build", "0a", name), hours)
}

// trim runs a trim on a volume of this many blocks. free is what is free of it.
func (r *cacheRig) trim(total, free uint64) workspace.CacheTrimmed {
	r.t.Helper()
	return r.trimWith(total, free, func() map[string]bool { return r.live })
}

func (r *cacheRig) trimWith(total, free uint64, live func() map[string]bool) workspace.CacheTrimmed {
	r.t.Helper()
	out, err := r.ws.TrimCaches(r.t.Context(), workspace.CacheTrim{
		Now: trimNow, Total: total * blocks, Free: free * blocks,
		Live: live, Lock: func() func() { return func() {} },
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *cacheRig) kept(paths ...string) {
	r.t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			r.t.Errorf("%s is gone: %v", p, err)
		}
	}
}

func (r *cacheRig) gone(paths ...string) {
	r.t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			r.t.Errorf("%s is still there: %v", p, err)
		}
	}
}

func TestNearlyFull(t *testing.T) {
	for total, want := range map[uint64]uint64{600 << 30: 10 << 30, 50 << 30: 50 << 30 / 20} {
		if got := workspace.NearlyFull(total); got != want {
			t.Errorf("NearlyFull(%d) = %d, want %d", total, got, want)
		}
	}
}

func TestTrimCachesLeavesCachesBelowTheLimit(t *testing.T) {
	r := newCacheRig(t)
	old := r.entry(shop, "old-a", 100)
	r.age(r.path(shop), 100)
	if got := r.trim(100, 100); got.Removed != 0 || got.Before != blocks {
		t.Errorf("trimmed = %+v", got)
	}
	r.kept(old)
}

func TestTrimCachesRemovesTheOldestEntriesOfAllRepositoriesFirst(t *testing.T) {
	r := newCacheRig(t)
	// 8 blocks on a volume of 20: above the limit of 5, trimmed to 4.
	oldest := []string{r.entry(shop, "1-a", 90), r.entry(docs, "2-d", 80), r.entry(shop, "3-a", 70), r.entry(docs, "4-d", 60)}
	newer := []string{r.entry(shop, "5-a", 50), r.entry(docs, "6-d", 40), r.entry(shop, "7-a", 30), r.entry(docs, "8-d", 20)}
	r.live[shop], r.live[docs] = true, true
	if got := r.trim(20, 20); got.Before != 8*blocks || got.Removed != 4*blocks {
		t.Errorf("trimmed = %+v", got)
	}
	r.gone(oldest...)
	r.kept(newer...)
}

func TestTrimCachesKeepsWhatWasUsedWithinFourHours(t *testing.T) {
	r := newCacheRig(t)
	old := r.entry(shop, "old-a", 5)
	recent := []string{r.entry(shop, "1-a", 3), r.entry(shop, "2-d", 1), r.entry(shop, "3-a", 0)}
	// The folder is old, its newest entry shows that it is in use.
	r.age(r.path(shop), 100)
	r.trim(4, 4)
	r.gone(old)
	r.kept(recent...)
}

func TestTrimCachesGivesWayOnAFullDisk(t *testing.T) {
	r := newCacheRig(t)
	old, newer := r.entry(shop, "old-a", 90), r.entry(shop, "new-a", 50)
	r.live[shop] = true
	// Nearly full is 50 blocks of 1000: with 99 free, one block has to go.
	r.trim(1000, 99)
	r.gone(old)
	r.kept(newer)
}

func TestTrimCachesTouchesOnlyEntriesOfAGoCache(t *testing.T) {
	r := newCacheRig(t)
	r.live[shop] = true
	stays := []string{
		r.file(r.path(shop, "cache", "go-build", "README"), 90),
		r.file(r.path(shop, "cache", "go-build", "trim.txt"), 90),
		r.file(r.path(shop, "cache", "go-build", "fuzz", "a-a"), 90),
		r.file(r.path(shop, "cache", "golangci-lint", "0a", "other"), 90),
		r.file(r.path(shop, "go", "pkg", "mod", "x-a"), 90),
	}
	program := r.path(shop, "cache", "golangci-lint", "ff", "tool-d")
	r.file(filepath.Join(program, "tool"), 90)
	r.age(program, 90)
	r.trim(4, 4)
	r.gone(program)
	r.kept(stays...)
}

// readOnlyModule makes the cache of a repository with a Go entry and a read-only module folder.
func (r *cacheRig) readOnlyModule(repo string) (entry, module string) {
	r.t.Helper()
	entry = r.entry(repo, "old-a", 90)
	module = r.file(r.path(repo, "go", "pkg", "mod", "m@v1", "go.mod"), 90)
	if err := os.Chmod(filepath.Dir(module), 0o500); err != nil { //nolint:gosec // a read-only folder, as of the Go module cache
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Chmod(filepath.Dir(module), 0o700) }) //nolint:gosec // gives the folder back for the removal
	r.age(r.path(repo), 90)
	return entry, module
}

func TestTrimCachesRemovesTheCacheOfAnIdleRepository(t *testing.T) {
	r := newCacheRig(t)
	r.readOnlyModule(shop)
	_, module := r.readOnlyModule(docs)
	entry := r.path(docs, "cache", "go-build", "0a", "old-a")
	r.live[docs] = true
	if got := r.trim(4, 4); got.Before != 4*blocks || got.Removed != 3*blocks {
		t.Errorf("trimmed = %+v", got)
	}
	r.gone(r.path(shop), entry)
	r.kept(module)
	if left, err := os.ReadDir(r.path()); err != nil || len(left) != 1 {
		t.Errorf("caches = %v %v", left, err)
	}
}

func TestTrimCachesKeepsARepositoryThatBecameLive(t *testing.T) {
	r := newCacheRig(t)
	entry, module := r.readOnlyModule(shop)
	asked := 0
	r.trimWith(4, 4, func() map[string]bool {
		if asked++; asked == 1 {
			return nil
		}
		return map[string]bool{shop: true}
	})
	r.gone(entry)
	r.kept(module)
}

func TestTrimCachesFollowsNoLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a link needs a privilege on Windows")
	}
	for name, link := range map[string][]string{
		"the cache":   {"cache"},
		"go-build":    {"cache", "go-build"},
		"a folder":    {"cache", "go-build", "00"},
		"an entry":    {"cache", "go-build", "00", "x-d"},
		"a file":      {"cache", "go-build", "00", "x-a"},
		"other cache": {"npm"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCacheRig(t)
			r.live[shop] = true
			outside := t.TempDir()
			// Whatever the link stands for, there is an old entry behind it.
			targets := []string{
				r.file(filepath.Join(outside, "y-a"), 90),
				r.file(filepath.Join(outside, "00", "y-a"), 90),
				r.file(filepath.Join(outside, "go-build", "00", "y-a"), 90),
			}
			path := r.path(append([]string{shop}, link...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
			r.trim(4, 0)
			r.kept(targets...)
		})
	}
}

func TestTrimCachesRemovesWhatAnEarlierTrimLeft(t *testing.T) {
	r := newCacheRig(t)
	left := r.file(r.path(".old-123", "go", "x"), 0)
	r.trim(100, 100)
	r.gone(left, r.path(".old-123"))
}

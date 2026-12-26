// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// cachesName is the folder below the work directory that holds the caches of the runs, one folder
// per repository.
const cachesName = "caches"

// oldCachePrefix starts the name of a cache folder of a repository that is being removed. An owner
// on GitHub cannot start with a dot, so no repository key looks like this.
const oldCachePrefix = ".old-"

// boxCacheName is the folder of the caches of a repository that a box shows as ~/.cache.
const boxCacheName = "cache"

// goCaches are the folders in boxCacheName that have the layout of the build cache of Go.
var goCaches = []string{"go-build", "golangci-lint"}

const (
	// cacheKeep is how long after its last use nothing is removed. Go records a use at most once
	// an hour, so a long build keeps what it works with.
	cacheKeep = 4 * time.Hour
	// nearlyFull is the most free space a disk has to keep before the runner takes no work.
	nearlyFull = 10 << 30
	// blockSize is what a file takes at least.
	blockSize = 4096
)

// NearlyFull returns below how many free bytes a volume of this size is nearly full: the smaller
// of 10 GiB and 5 % of the volume.
func NearlyFull(total uint64) uint64 { return min(nearlyFull, total/20) }

// CacheTrim is what TrimCaches needs to know.
type CacheTrim struct {
	Now time.Time
	// Free is what the runner user may still write on the volume of the work directory, Total its size.
	Free, Total uint64
	// Live returns the keys of the repositories that have a live run.
	Live func() map[string]bool
	// Lock keeps a new run from taking a cache folder until the returned function is called.
	Lock func() (unlock func())
}

// CacheTrimmed says how many bytes the caches held before a trim and how many it removed.
type CacheTrimmed struct{ Before, Removed uint64 }

// need is how many bytes a trim has to remove from caches of this size.
func (in CacheTrim) need(total uint64) uint64 {
	var need uint64
	if total > in.Total/4 {
		need = total - in.Total/5
	}
	// The caches give way before the runner has to stop.
	if limit := 2 * NearlyFull(in.Total); in.Free < limit {
		need = max(need, limit-in.Free)
	}
	return need
}

// repoCache is what the count found of the caches of one repository.
type repoCache struct {
	key  string
	size uint64
	// entries are the bytes of the entries of Go caches per hour of last use, rest all others.
	entries map[int64]uint64
	rest    uint64
	// used is the last use of the folder as a whole, whole whether it may go as a whole.
	used  time.Time
	whole bool
}

// TrimCaches keeps the caches of the repositories below a quarter of the volume: it removes what
// was used longest ago until they take a fifth. It removes entries of Go caches, and the whole
// folder of a repository without a live run, but nothing used within the last 4 hours. A failure
// for one repository does not stop the others.
//
// Agents write these folders: nothing follows a link out of them.
func (w *Workspace) TrimCaches(ctx context.Context, in CacheTrim) (CacheTrimmed, error) {
	var out CacheTrimmed
	parent := filepath.Join(w.root, cachesName)
	if st, err := os.Lstat(parent); errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return out, nil
	}
	list, err := os.ReadDir(parent)
	if err != nil {
		return out, fmt.Errorf("read the caches: %w", err)
	}
	var errs []error
	var repos []*repoCache
	for _, e := range list {
		switch {
		case strings.HasPrefix(e.Name(), oldCachePrefix):
			errs = append(errs, removeTree(filepath.Join(parent, e.Name())))
		case strings.HasPrefix(e.Name(), ".") || !e.IsDir():
		default:
			repo, err := countCache(ctx, filepath.Join(parent, e.Name()))
			if err != nil {
				errs = append(errs, fmt.Errorf("count the caches of %s: %w", e.Name(), err))
			}
			if repo != nil {
				repo.key = e.Name()
				repos = append(repos, repo)
				out.Before += repo.size
			}
		}
	}
	need := in.need(out.Before)
	if need == 0 || ctx.Err() != nil {
		return out, errors.Join(append(errs, ctx.Err())...)
	}

	live := in.Live()
	hours := map[int64]uint64{}
	for _, repo := range repos {
		for hour, size := range repo.entries {
			hours[hour] += size
		}
		if repo.whole = !live[repo.key]; repo.whole {
			hours[repo.used.Unix()/3600] += repo.rest
		}
	}
	cutoff := in.Now.Add(-cacheKeep)
	var found uint64
	for _, hour := range slices.Sorted(maps.Keys(hours)) {
		if found += hours[hour]; found >= need {
			if end := time.Unix((hour+1)*3600, 0); end.Before(cutoff) {
				cutoff = end
			}
			break
		}
	}

	for _, repo := range repos {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		dir := filepath.Join(parent, repo.key)
		if repo.whole && repo.used.Before(cutoff) {
			gone, err := w.removeCache(in, dir, repo.key, cutoff)
			if gone {
				out.Removed += repo.size
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("remove the caches of %s: %w", repo.key, err))
			}
			if gone {
				continue
			}
		}
		removed, err := removeEntries(ctx, dir, cutoff)
		out.Removed += removed
		if err != nil {
			errs = append(errs, fmt.Errorf("trim the caches of %s: %w", repo.key, err))
		}
	}
	return out, errors.Join(errs...)
}

// removeCache removes the whole cache folder of a repository, unless a run took it meanwhile. It
// moves the folder away under the lock, so a new run never sees a half removed one.
func (w *Workspace) removeCache(in CacheTrim, dir, key string, cutoff time.Time) (bool, error) {
	old := filepath.Join(filepath.Dir(dir), oldCachePrefix+uuid.NewString())
	moved, err := func() (bool, error) {
		defer in.Lock()()
		if in.Live()[key] {
			return false, nil
		}
		st, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil || !st.IsDir() || !st.ModTime().Before(cutoff) {
			return false, err
		}
		if err := os.Rename(dir, old); err != nil {
			return false, err
		}
		return true, nil
	}()
	if !moved {
		return false, err
	}
	// What stays after a failure is removed by the next trim.
	if err := removeTree(old); err != nil {
		return false, err
	}
	return true, nil
}

// cacheWalk goes through the caches of one repository. It stays below the folders it opened.
type cacheWalk struct {
	ctx  context.Context
	errs []error
	// entry is called for every entry of a Go cache.
	entry func(dir *os.Root, name string, info fs.FileInfo, size uint64)
	// entriesOnly skips the sizes of everything else.
	entriesOnly bool
}

func (c *cacheWalk) fail(err error) {
	// A run of another repository or a build can remove a file during the walk.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.errs = append(c.errs, err)
	}
}

func (c *cacheWalk) names(dir *os.Root) []string {
	if c.ctx.Err() != nil {
		return nil
	}
	f, err := dir.Open(".")
	if err != nil {
		c.fail(err)
		return nil
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	c.fail(err)
	return names
}

// open opens a real folder in dir. It returns nil for everything else, a link too.
func (c *cacheWalk) open(dir *os.Root, name string) *os.Root {
	st, err := dir.Lstat(name)
	if err != nil || !st.IsDir() {
		c.fail(err)
		return nil
	}
	sub, err := dir.OpenRoot(name)
	if err != nil {
		c.fail(err)
		return nil
	}
	return sub
}

// size is what name in dir takes, with everything below it.
func (c *cacheWalk) size(dir *os.Root, name string) uint64 {
	st, err := dir.Lstat(name)
	if err != nil {
		c.fail(err)
		return 0
	}
	if !st.IsDir() {
		return (uint64(max(st.Size(), 0)) + blockSize - 1) / blockSize * blockSize
	}
	sub := c.open(dir, name)
	if sub == nil {
		return 0
	}
	defer func() { _ = sub.Close() }()
	var sum uint64
	for _, n := range c.names(sub) {
		sum += c.size(sub, n)
	}
	return sum
}

// repository walks the folder of a repository and returns the bytes outside the entries.
func (c *cacheWalk) repository(repo *os.Root) (rest uint64) {
	for _, name := range c.names(repo) {
		var box *os.Root
		if name == boxCacheName {
			box = c.open(repo, name)
		}
		if box == nil {
			rest += c.other(repo, name)
			continue
		}
		for _, n := range c.names(box) {
			var goCache *os.Root
			if slices.Contains(goCaches, n) {
				goCache = c.open(box, n)
			}
			if goCache == nil {
				rest += c.other(box, n)
				continue
			}
			rest += c.goCache(goCache)
			_ = goCache.Close()
		}
		_ = box.Close()
	}
	return rest
}

func (c *cacheWalk) other(dir *os.Root, name string) uint64 {
	if c.entriesOnly {
		return 0
	}
	return c.size(dir, name)
}

// goCache walks a build cache of Go: folders 00 to ff with entries that end in -a or -d.
func (c *cacheWalk) goCache(cache *os.Root) (rest uint64) {
	for _, name := range c.names(cache) {
		var folder *os.Root
		if isHexByte(name) {
			folder = c.open(cache, name)
		}
		if folder == nil {
			rest += c.other(cache, name)
			continue
		}
		for _, n := range c.names(folder) {
			st, err := folder.Lstat(n)
			if err != nil {
				c.fail(err)
				continue
			}
			// An entry is a file, or for a cached program a folder.
			if st.Mode().IsRegular() && (strings.HasSuffix(n, "-a") || strings.HasSuffix(n, "-d")) ||
				st.IsDir() && strings.HasSuffix(n, "-d") {
				c.entry(folder, n, st, c.size(folder, n))
				continue
			}
			rest += c.other(folder, n)
		}
		_ = folder.Close()
	}
	return rest
}

func isHexByte(s string) bool {
	return len(s) == 2 && strings.Trim(s, "0123456789abcdef") == ""
}

// countCache counts the caches of one repository. It returns nil for a folder that is gone or is
// no folder.
func countCache(ctx context.Context, dir string) (*repoCache, error) {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	repo := &repoCache{entries: map[int64]uint64{}, used: st.ModTime()}
	c := &cacheWalk{ctx: ctx}
	c.entry = func(_ *os.Root, _ string, info fs.FileInfo, size uint64) {
		repo.entries[info.ModTime().Unix()/3600] += size
		repo.size += size
		// A folder that was used before the runner set its time: its newest entry shows the use.
		if info.ModTime().After(repo.used) {
			repo.used = info.ModTime()
		}
	}
	repo.rest = c.repository(root)
	repo.size += repo.rest
	return repo, errors.Join(c.errs...)
}

// removeEntries removes the entries of the Go caches of a repository that were last used before
// cutoff, and returns their bytes. It opens the cache folder and does everything below it: a box
// mounts that folder, so an agent cannot replace it.
func removeEntries(ctx context.Context, dir string, cutoff time.Time) (uint64, error) {
	cache := filepath.Join(dir, boxCacheName)
	for _, path := range []string{dir, cache} {
		st, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	var removed uint64
	c := &cacheWalk{ctx: ctx, entriesOnly: true}
	// The time is read right before the removal: a build may have used the entry meanwhile.
	c.entry = func(folder *os.Root, name string, info fs.FileInfo, size uint64) {
		if !info.ModTime().Before(cutoff) {
			return
		}
		if now, err := folder.Lstat(name); err != nil || !now.ModTime().Before(cutoff) {
			c.fail(err)
			return
		}
		if err := folder.RemoveAll(name); err != nil {
			c.fail(err)
			return
		}
		removed += size
	}
	for _, name := range goCaches {
		if goCache := c.open(root, name); goCache != nil {
			c.goCache(goCache)
			_ = goCache.Close()
		}
	}
	return removed, errors.Join(append(c.errs, ctx.Err())...)
}

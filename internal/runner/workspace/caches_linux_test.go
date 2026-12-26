// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func (r *cacheRig) deepCache() (*os.Root, string) {
	t := r.t
	t.Helper()
	base := r.path(docs, "cache")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	path := strings.Repeat(strings.Repeat("x", 250)+"/", 128)
	if err := root.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func TestTrimCachesLimitsDirectoryDepth(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	root, path := r.deepCache()
	if err := root.WriteFile(path+"file", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := r.trim(100, 100); out.Before != blocks {
		t.Fatalf("at the depth limit, trimmed = %+v", out)
	}
	if err := root.Mkdir(path+"extra", 0o700); err != nil {
		t.Fatal(err)
	}
	r.age(r.path(docs), 90)
	old := r.entry(shop, "old-a", 90)
	out, err := r.ws.TrimCaches(t.Context(), workspace.CacheTrim{
		Now: trimNow, Total: 10 * blocks, Free: 0,
		Live: func() map[string]bool { return nil },
		Lock: func() func() { return func() {} },
	})
	if err == nil || !strings.Contains(err.Error(), docs) || !strings.Contains(err.Error(), "128") {
		t.Errorf("want the repository and depth limit in the error, got %v", err)
	}
	if out.Before != blocks || out.Removed != blocks {
		t.Errorf("trimmed = %+v", out)
	}
	r.kept(r.path(docs, "cache"))
	r.gone(old)
}

func TestTrimCachesLimitsErrorsOfOneRepository(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	root, path := r.deepCache()
	for i := range 101 {
		if err := root.WriteFile(path+strconv.Itoa(i), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Chmod(path, 0o700) })
	if _, err := root.Lstat(path + "0"); err == nil {
		t.Skip("this user can search a folder without execute permission")
	}
	old := r.entry(shop, "old-a", 90)
	_, err := r.ws.TrimCaches(t.Context(), workspace.CacheTrim{
		Now: trimNow, Total: 10 * blocks, Free: 0,
		Live: func() map[string]bool { return nil },
		Lock: func() func() { return func() {} },
	})
	if !errors.Is(err, os.ErrPermission) {
		t.Fatal("expected a permission error")
	}
	msg := err.Error()
	if len(msg) > 256 {
		t.Fatalf("cache warning has %d bytes, want at most 256", len(msg))
	}
	if !strings.Contains(msg, docs) || !strings.Contains(msg, "100 more") {
		t.Errorf("want the repository and number of omitted errors, got %q", msg)
	}
	r.gone(old)
}

func TestTrimCachesFinishesWhenDirectoryChangesType(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	dir := r.path(shop, "cache", "go-build", "0a")
	pipe := r.path(shop, "cache", "pipe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		in := workspace.CacheTrim{
			Now: trimNow, Total: 10 * blocks, Free: 0,
			Live: func() map[string]bool { return map[string]bool{shop: true} },
			Lock: func() func() { return func() {} },
		}
		for range 100 {
			if _, err := r.ws.TrimCaches(ctx, in); err != nil && !errors.Is(err, unix.ENOTDIR) {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		case <-ctx.Done():
			t.Fatal("cache trim did not finish")
		default:
			if err := unix.Renameat2(unix.AT_FDCWD, dir, unix.AT_FDCWD, pipe, unix.RENAME_EXCHANGE); err != nil {
				t.Fatal(err)
			}
		}
	}
}

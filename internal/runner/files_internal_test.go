// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestFetchFiles(t *testing.T) {
	t.Parallel()
	run, id := uuid.New(), uuid.New()
	ok := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("boom")) }
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	t.Cleanup(other.Close)
	failing := func(times int32) http.HandlerFunc {
		var calls atomic.Int32
		return func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) <= times {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			ok(w, r)
		}
	}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		file    bool
		fails   bool
	}{
		{name: "the file", handler: ok, file: true},
		{name: "a server that fails twice", handler: failing(2), file: true},
		{name: "a server that keeps failing", handler: failing(3), fails: true},
		{name: "a file that is gone", handler: http.NotFound},
		{name: "another size", handler: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("boom!")) }, fails: true},
		{name: "a redirect", handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusFound)
		}, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if want := "/v1/runner/runs/" + run.String() + "/files/" + id.String(); r.URL.Path != want {
					t.Errorf("path = %s, want %s", r.URL.Path, want)
				}
				if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
					t.Error("no token")
				}
				tc.handler(w, r)
			}))
			t.Cleanup(srv.Close)
			r := &Runner{o: Options{ServerURL: srv.URL, Token: "secret", FileRetry: time.Millisecond}}
			dir := t.TempDir()
			start := &wire.Start{RunID: run, Files: []wire.File{{ID: id, MediaType: wire.MediaText, Size: 4}}}
			err := r.fetchFiles(t.Context(), slog.New(slog.DiscardHandler), start, dir)
			if (err != nil) != tc.fails {
				t.Fatalf("fetchFiles = %v", err)
			}
			path := filepath.Join(dir, "files", id.String()+".txt")
			content, err := os.ReadFile(path) //nolint:gosec // A path of the test.
			if (err == nil) != tc.file || tc.file && string(content) != "boom" {
				t.Fatalf("file = %q, %v", content, err)
			}
			if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
				t.Errorf("mode = %v", info.Mode())
			}
		})
	}
	t.Cleanup(func() {
		if elsewhere.Load() != 0 {
			t.Error("the token followed a redirect")
		}
	})
}

func TestFetchFilesWithTheSchemeOfTheConnection(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("boom")) })
	plain := httptest.NewServer(ok)
	t.Cleanup(plain.Close)
	for name, address := range map[string]string{
		"ws":               "ws" + strings.TrimPrefix(plain.URL, "http"),
		"a trailing slash": plain.URL + "/",
	} {
		r := &Runner{o: Options{ServerURL: address, Token: "secret", FileRetry: time.Millisecond}}
		start := &wire.Start{RunID: uuid.New(), Files: []wire.File{{ID: id, MediaType: wire.MediaText, Size: 4}}}
		if err := r.fetchFiles(t.Context(), slog.New(slog.DiscardHandler), start, t.TempDir()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// No certificate of a test server is trusted, so wss is checked on the address.
	if got, err := downloadBase("wss://api.example.com/"); err != nil || got != "https://api.example.com" {
		t.Errorf("wss: %s, %v", got, err)
	}
}

func TestAStartRefusesFilesItCannotPlace(t *testing.T) {
	t.Parallel()
	good := wire.File{ID: uuid.New(), MediaType: wire.MediaPNG, Size: 1}
	for name, files := range map[string][]wire.File{
		"an unknown type": {{ID: uuid.New(), MediaType: "../../etc/passwd", Size: 1}},
		"no id":           {{MediaType: wire.MediaPNG, Size: 1}},
		"too large":       {{ID: uuid.New(), MediaType: wire.MediaPNG, Size: wire.MaxFileBytes + 1}},
		"too many":        make([]wire.File, wire.MaxFiles+1),
	} {
		start := wire.Start{InitiativeID: uuid.New(), Files: files}
		err := start.Validate(wire.Policy{})
		if err == nil || !strings.Contains(err.Error(), "files") {
			t.Errorf("%s: %v", name, err)
		}
	}
	start := wire.Start{InitiativeID: uuid.New(), Files: []wire.File{good}}
	if err := start.Validate(wire.Policy{}); err != nil && strings.Contains(err.Error(), "files") {
		t.Errorf("a good file: %v", err)
	}
	if name := wire.FileName(uuid.New(), "text/html"); name != "" {
		t.Errorf("name of an unknown type = %q", name)
	}
}

func TestFetchFilesStaysInItsFolder(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("boom")) }))
	t.Cleanup(srv.Close)
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(filepath.Join(dir, wire.FileDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, wire.FileDir, wire.FileName(id, wire.MediaText))); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	r := &Runner{o: Options{ServerURL: srv.URL, Token: "secret", FileRetry: time.Millisecond}}
	start := &wire.Start{RunID: uuid.New(), Files: []wire.File{{ID: id, MediaType: wire.MediaText, Size: 4}}}
	if err := r.fetchFiles(t.Context(), slog.New(slog.DiscardHandler), start, dir); err == nil {
		t.Error("fetchFiles wrote through a link out of its folder")
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Errorf("a file outside the folder: %v", err)
	}
}

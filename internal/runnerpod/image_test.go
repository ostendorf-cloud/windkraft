// SPDX-License-Identifier: Elastic-2.0

package runnerpod_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/runnerpod"
)

func TestImage(t *testing.T) {
	t.Parallel()
	archive := tarGz(t, map[string]string{"uv-linux/uv": "the uv program"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/uv.tar.gz" {
			_, _ = w.Write(archive)
			return
		}
		_, _ = w.Write([]byte("the key"))
	}))
	t.Cleanup(srv.Close)
	uvSum := sha256.Sum256(archive)
	sum := sha256.Sum256([]byte("the key"))
	v, err := setup.LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	pin := setup.Archive{URL: srv.URL + "/uv.tar.gz", Sum: hex.EncodeToString(uvSum[:]), Dir: "uv-linux"}
	v.UV.Archives = map[string]setup.Archive{"amd64": pin}
	for i := range v.Repositories {
		v.Repositories[i].KeyURL, v.Repositories[i].KeySHA256 = srv.URL, hex.EncodeToString(sum[:])
	}

	var installed, calls []string
	root := t.TempDir()
	o := runnerpod.ImageOptions{Versions: v, Arch: "amd64", Root: root, Client: srv.Client(), Run: func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		call := strings.Join(args, " ")
		if _, err := os.Stat(filepath.Join(root, "etc/apt/sources.list.d/windkraft-mise.sources")); err == nil {
			call = "with sources: " + call
		}
		calls = append(calls, call)
		if slices.Contains(args, "install") {
			installed = args
		}
		return nil, nil
	}}
	if err := runnerpod.Image(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	// apt cannot check an https repository before ca-certificates is installed,
	// and without the error mode a repository it cannot read is only a warning.
	want := []string{
		"-o APT::Update::Error-Mode=any update",
		"install -y --no-install-recommends ca-certificates",
		"with sources: -o APT::Update::Error-Mode=any update",
	}
	if len(calls) < len(want) || !slices.Equal(calls[:len(want)], want) {
		t.Errorf("apt-get calls = %q, want them to start with %q", calls, want)
	}
	gh, _ := v.Package("gh")
	mise, _ := v.Package("mise")
	for _, want := range []string{"gh=" + gh.Version, "mise=" + mise.Version, "git", "fonts-dejavu-core", "libnss3", "libasound2t64", "tini", "openssh-client"} {
		if !slices.Contains(installed, want) {
			t.Errorf("not installed: %s", want)
		}
	}
	if slices.ContainsFunc(installed, func(p string) bool { return strings.HasPrefix(p, "claude-code") }) {
		t.Error("the image must not hold Claude Code")
	}
	source, err := os.ReadFile(filepath.Join(root, "etc/apt/sources.list.d/windkraft-claude-code.sources")) //nolint:gosec // a file of the test
	if err != nil || !strings.Contains(string(source), "Signed-By: /etc/apt/keyrings/claude-code.asc") {
		t.Errorf("source = %q, %v", source, err)
	}

	uv := filepath.Join(root, "usr/local/bin/uv")
	if got := read(t, uv); got != "the uv program" {
		t.Errorf("uv = %q", got)
	}
	if got := mode(t, uv); got != 0o755 {
		t.Errorf("mode of uv = %o", got)
	}

	o.Arch, o.Root, installed = "arm64", t.TempDir(), nil
	err = runnerpod.Image(t.Context(), o)
	if err == nil || !strings.Contains(err.Error(), "no pinned download of uv for the architecture") || installed != nil {
		t.Errorf("no pin: error = %v, installed %v", err, installed)
	}

	pin.Sum = strings.Repeat("0", 64)
	v.UV.Archives = map[string]setup.Archive{"amd64": pin}
	o.Versions, o.Arch, o.Root = v, "amd64", t.TempDir()
	err = runnerpod.Image(t.Context(), o)
	if err == nil || !strings.Contains(err.Error(), "pinned checksum") {
		t.Errorf("a wrong checksum of uv: %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.Root, "usr/local/bin/uv")); err == nil {
		t.Error("uv with a wrong checksum was written")
	}

	v.Repositories[0].KeySHA256 = strings.Repeat("0", 64)
	o.Versions, o.Root, installed = v, t.TempDir(), nil
	err = runnerpod.Image(t.Context(), o)
	if err == nil || !strings.Contains(err.Error(), "pinned SHA-256") || slices.Contains(installed, "git") {
		t.Errorf("a wrong key: error = %v, installed %v", err, installed)
	}
	if _, err := os.Stat(filepath.Join(o.Root, v.Repositories[0].KeyPath)); err == nil {
		t.Error("a wrong key was written")
	}
}

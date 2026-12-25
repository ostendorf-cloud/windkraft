// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
)

type fakeRemote struct{ host *setuptest.Host }

func (f fakeRemote) Run(_ context.Context, command string, stdin []byte) (ops.Result, error) {
	a := f.host.Answer(command, stdin)
	return ops.Result{Stdout: a.Out, ExitCode: a.Code}, nil
}

func (f fakeRemote) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return f.Run(ctx, command, stdin)
}
func (fakeRemote) Close() error { return nil }

func TestHigher(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1.2.4", "1.2.3", true},
		{"1.10.0", "1.9.9", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.2", "1.2.3", false},
		{"1.2.3", "1.2.3-rc.1", true},
		{"1.2.3-rc.1", "1.2.3", false},
		{"1.2.3-rc.10", "1.2.3-rc.9", true},
		{"1.2.4-rc.1", "1.2.3", true},
	} {
		if got, err := higher(tc.a, tc.b); err != nil || got != tc.want {
			t.Errorf("higher(%s, %s) = %v, %v", tc.a, tc.b, got, err)
		}
	}
	for _, bad := range []string{"", "dev", "1.2", "1.2.3/../..", "v1.2.3"} {
		if _, err := higher(bad, "1.2.3"); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

// archive is a release whose program says that it has a version.
func archive(t *testing.T, says string) []byte {
	t.Helper()
	program := "#!/bin/sh\necho 'windkraft-runner " + says + " (abc)'\n"
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: binaryName, Mode: 0o755, Size: int64(len(program)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(program)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// updater has a cosign in place that runs the line.
func updater(t *testing.T, cosignLine string, content []byte) *Updater {
	t.Helper()
	dir := t.TempDir()
	cosign := []byte("#!/bin/sh\n" + cosignLine + "\n")
	if err := os.WriteFile(filepath.Join(dir, cosignName), cosign, 0o755); err != nil { //nolint:gosec // A program of the test.
		t.Fatal(err)
	}
	sum := sha256.Sum256(cosign)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sigstore.json") {
			_, _ = w.Write([]byte("{}"))
			return
		}
		_, _ = w.Write(content)
	}))
	t.Cleanup(srv.Close)
	return &Updater{Dir: dir, Base: srv.URL + "/", Cosign: ops.Cosign{
		URL:    map[string]string{runtime.GOARCH: srv.URL + "/cosign"},
		SHA256: map[string]string{runtime.GOARCH: hex.EncodeToString(sum[:])},
	}}
}

func TestUpdateOnlyToAHigherSignedRelease(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the fake programs are shell scripts")
	}
	ok := updater(t, "exit 0", archive(t, "1.2.4"))
	if err := ok.Update(t.Context(), "1.2.3", "1.2.4"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(ok.Dir, currentName)); err != nil || target != filepath.Join(ok.Dir, "1.2.4") {
		t.Errorf("current = %q, %v", target, err)
	}
	for name, tc := range map[string]struct {
		u    *Updater
		want string
		says string
	}{
		"a lower version":        {updater(t, "exit 0", archive(t, "1.2.2")), "1.2.2", "not higher"},
		"the same version":       {updater(t, "exit 0", archive(t, "1.2.3")), "1.2.3", "not higher"},
		"a wrong signature":      {updater(t, "echo refused; exit 1", archive(t, "1.2.4")), "1.2.4", "is not the one of the release workflow: refused"},
		"cosign that is killed":  {updater(t, "kill -9 $$", archive(t, "1.2.4")), "1.2.4", "could not be checked: signal: killed"},
		"another version inside": {updater(t, "exit 0", archive(t, "1.2.5")), "1.2.4", "does not hold"},
		"cosign that is replaced": {func() *Updater {
			u := updater(t, "exit 0", archive(t, "1.2.4"))
			u.Cosign.SHA256[runtime.GOARCH] = "0"
			return u
		}(), "1.2.4", "cosign"},
	} {
		err := tc.u.Update(t.Context(), "1.2.3", tc.want)
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(tc.u.Dir, currentName)); err == nil {
			t.Errorf("%s: the link was switched", name)
		}
	}
}

// The version comes from the server and goes into paths and addresses, so only a release version is
// taken, before anything is downloaded.
func TestUpdateTakesOnlyAReleaseVersion(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"1.2.4-..", "1.2.4-a..b", "1.2.4-.", "1.2.4/../..", "../1.2.4", ""} {
		u := updater(t, "exit 0", archive(t, "1.2.4"))
		if err := u.Update(t.Context(), "1.2.3", want); err == nil || !strings.Contains(err.Error(), "release version") {
			t.Errorf("%q: %v", want, err)
		}
		// The folder holds cosign from the start and nothing else afterwards.
		if left, err := os.ReadDir(u.Dir); err != nil || len(left) != 1 || left[0].Name() != cosignName {
			t.Errorf("%q: the folder changed: %v, %v", want, left, err)
		}
	}
}

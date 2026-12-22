// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// offerRunner builds the runner of this tree and offers it to the host the way a release does: the
// archive and the checksum file over HTTPS. The setup then downloads and checks it as always. So the
// server and the runner of the test are of one tree.
func offerRunner(t *testing.T, host *container, login *ssh.Client) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "v"+version)
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	// The container runs on the architecture of the host of the test.
	name := fmt.Sprintf("windkraft-runner_%s_linux_%s.tar.gz", version, runtime.GOARCH)
	archive := tarGz(t, "windkraft-runner", buildRunner(t))
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(archive), name)
	for file, content := range map[string][]byte{name: archive, "windkraft-runner_" + version + "_checksums.txt": []byte(sums)} {
		if err := os.WriteFile(filepath.Join(dir, file), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server := httptest.NewTLSServer(http.FileServer(http.Dir(filepath.Dir(dir))))
	t.Cleanup(server.Close)
	// The host has no ca-certificates yet. The package takes this certificate in when the setup
	// installs it, so curl verifies the server of the test like any other.
	certFile := filepath.Join(t.TempDir(), "release.crt")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil { //nolint:gosec // A public certificate.
		t.Fatal(err)
	}
	const trusted = "/usr/local/share/ca-certificates"
	host.shell(t, "install -d -m 0755 "+trusted)
	if out, err := host.command(t.Context(), "cp", certFile, host.name+":"+trusted+"/windkraft-host-setup.crt"); err != nil {
		t.Fatalf("copy the certificate to the host: %v\n%s", err, out)
	}

	tunnel, err := login.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen in the container: %v", err)
	}
	t.Cleanup(func() { _ = tunnel.Close() })
	go forward(context.WithoutCancel(t.Context()), tunnel, server.Listener.Addr().String())
	_, port, err := net.SplitHostPort(tunnel.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setup.SetReleaseBase("https://127.0.0.1:" + port + "/"))
}

// buildRunner builds the runner of this tree for Linux, static and with the version of the test.
func buildRunner(t *testing.T) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "windkraft-runner")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version, "-o", binary, "../../../cmd/runner") //nolint:gosec // The test made the path.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the runner: %v\n%s", err, out)
	}
	content, err := os.ReadFile(binary) //nolint:gosec // The test made the path.
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// tarGz is a tar.gz with one program.
func tarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

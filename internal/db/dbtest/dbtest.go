// SPDX-License-Identifier: Elastic-2.0

// Package dbtest starts a real PostgreSQL for a test through Compose.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const startTimeout = 90 * time.Second

// New starts the postgres service of compose.yaml in its own Compose project
// on a free port and returns its URL. It stops the project and removes the
// volume when the test ends. The Compose command comes from COMPOSE, like in
// the Taskfile, and defaults to "docker compose".
func New(t *testing.T) string {
	t.Helper()

	compose := strings.Fields(os.Getenv("COMPOSE"))
	if len(compose) == 0 {
		compose = []string{"docker", "compose"}
	}
	root := repoRoot(t)
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("make project name: %v", err)
	}
	project := "windkraft-test-" + hex.EncodeToString(suffix)
	port := freePort(t)

	run := func(ctx context.Context, args ...string) ([]byte, error) {
		full := append(append([]string{}, compose[1:]...), "--project-name", project, "--file", filepath.Join(root, "compose.yaml"))
		full = append(full, args...)
		cmd := exec.CommandContext(ctx, compose[0], full...) //nolint:gosec // The command is the developer's own COMPOSE setting.
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "POSTGRES_PORT="+strconv.Itoa(port))
		return cmd.CombinedOutput()
	}

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	t.Cleanup(func() {
		downCtx, downCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer downCancel()
		if out, err := run(downCtx, "down", "--volumes"); err != nil {
			t.Logf("stop postgres: %v\n%s", err, out)
		}
	})
	if out, err := run(ctx, "up", "--detach", "postgres"); err != nil {
		t.Fatalf("start postgres with %q: %v\n%s", strings.Join(compose, " "), err, out)
	}

	url := "postgres://windkraft:windkraft@127.0.0.1:" + strconv.Itoa(port) + "/windkraft?sslmode=disable"
	waitReady(ctx, t, url)
	return url
}

func waitReady(ctx context.Context, t *testing.T, url string) {
	t.Helper()
	var last error
	for ctx.Err() == nil {
		conn, err := pgx.Connect(ctx, url)
		if err == nil {
			err = conn.Ping(ctx)
			_ = conn.Close(ctx)
			if err == nil {
				return
			}
		}
		last = err
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	t.Fatalf("postgres did not become ready: %v", last)
}

func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

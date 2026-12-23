// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
)

func TestCheckSocketPath(t *testing.T) {
	t.Parallel()
	fits := maxSocketPath - len("/.s.PGSQL."+privatePort)
	tests := []struct {
		name    string
		length  int
		wantErr bool
	}{
		{"short", 20, false},
		{"longest", fits, false},
		{"one byte too long", fits + 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkSocketPath("/" + strings.Repeat("a", tt.length-1))
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want one: %t", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "TMPDIR") {
				t.Errorf("the error does not name TMPDIR: %v", err)
			}
		})
	}
}

func TestStaleDirs(t *testing.T) {
	t.Parallel()
	tmp, now := t.TempDir(), time.Now()
	dirs := []struct {
		name string
		age  time.Duration
		mode os.FileMode
	}{
		{privatePrefix + "old", staleAfter + time.Minute, 0o700},
		{privatePrefix + "young", staleAfter - time.Minute, 0o700},
		{privatePrefix + "open", staleAfter + time.Minute, 0o755},
		{"other-old", staleAfter + time.Minute, 0o700},
	}
	for _, d := range dirs {
		path := filepath.Join(tmp, d.name)
		if err := os.Mkdir(path, d.mode); err != nil {
			t.Fatal(err)
		}
		// The umask must not change what the test is about.
		if err := os.Chmod(path, d.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-d.age), now.Add(-d.age)); err != nil {
			t.Fatal(err)
		}
	}
	// A link to a directory that would count is not one.
	if err := os.Symlink(filepath.Join(tmp, "other-old"), filepath.Join(tmp, privatePrefix+"link")); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		uid  int
		want []string
	}{
		{"of this user", os.Getuid(), []string{filepath.Join(tmp, privatePrefix+"old")}},
		{"of another user", os.Getuid() + 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, staleDirs(tmp, now, tt.uid)); diff != "" {
				t.Errorf("stale directories (-want +got):\n%s", diff)
			}
		})
	}
}

// startTestServer starts a private server and skips the test on a host without
// the tools. CI is such a host: its workflows leave the PostgreSQL of mise.toml
// out, so that no job downloads it.
func startTestServer(t *testing.T) *instance {
	t.Helper()
	for _, tool := range []string{"initdb", "pg_ctl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on the PATH: %v", tool, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), startTimeout)
	defer cancel()
	inst, err := startPrivate(ctx, "podman")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(inst.admin.Query().Get("host")); err == nil {
			inst.stop(context.Background())
		}
	})
	return inst
}

func databases(t *testing.T, dbURL, pattern string) []string {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	rows, err := conn.Query(t.Context(), "SELECT datname FROM pg_database WHERE datname LIKE $1 ORDER BY datname", pattern)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestPrivateServer(t *testing.T) {
	t.Parallel()
	inst := startTestServer(t)
	dir := inst.admin.Query().Get("host")

	databases(t, inst.admin.String(), "%")
	inst.stop(t.Context())

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the directory %s is still there: %v", dir, err)
	}
}

func TestPrivateServerWithASpaceInTMPDIR(t *testing.T) {
	// Neither t.TempDir nor below the TMPDIR of the host: a long path leaves no
	// room for the socket.
	tmp, err := os.MkdirTemp("/tmp", "wk test ")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)

	inst := startTestServer(t)
	databases(t, inst.url("postgres"), "%")
}

func TestOutsideServer(t *testing.T) {
	server := startTestServer(t)
	admin := server.admin.String()
	t.Setenv(urlVariable, admin)

	t.Run("two instances", func(t *testing.T) {
		var instances []*instance
		for range 2 {
			inst, err := start(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := inst.createTemplate(t.Context()); err != nil {
				t.Fatal(err)
			}
			instances = append(instances, inst)
		}
		if got := databases(t, admin, templatePrefix+"%"); len(got) != 2 {
			t.Fatalf("templates = %v, want two", got)
		}
		for _, inst := range instances {
			// A copy of the template has the tables of the migrations.
			conn, err := pgx.Connect(t.Context(), inst.newDatabase(t, inst.template))
			if err != nil {
				t.Fatal(err)
			}
			var migrated bool
			err = conn.QueryRow(t.Context(), "SELECT to_regclass('goose_db_version') IS NOT NULL").Scan(&migrated)
			_ = conn.Close(t.Context())
			if err != nil || !migrated {
				t.Errorf("the copy of %s is not migrated: %v", inst.template, err)
			}
			inst.stop(t.Context())
		}
	})

	t.Run("New without Run", func(t *testing.T) {
		first, second := New(t), New(t)
		if first == second || first == admin {
			t.Errorf("New returned a shared database: %s and %s", first, second)
		}
	})

	// The cleanups of the subtests have run: only the server is left.
	for _, pattern := range []string{templatePrefix + "%", `t\_%`} {
		if got := databases(t, admin, pattern); len(got) != 0 {
			t.Errorf("left over databases: %v", got)
		}
	}
}

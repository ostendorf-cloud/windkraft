// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	privatePrefix = "windkraft-test-pg-"
	// The port only names the socket file, the server listens on no address.
	privatePort = "5432"
	// maxSocketPath is the longest path of a Unix socket on macOS. Linux
	// allows a few bytes more.
	maxSocketPath = 103
)

// startPrivate starts a PostgreSQL of this test binary alone in a temporary
// directory. It listens only on a Unix socket there, so test binaries cannot
// race for a port. engine is the container engine that was not found.
func startPrivate(ctx context.Context, engine string) (*instance, error) {
	initdb, errInitdb := exec.LookPath("initdb")
	pgCtl, errPgCtl := exec.LookPath("pg_ctl")
	if err := errors.Join(errInitdb, errPgCtl); err != nil {
		return nil, fmt.Errorf("no PostgreSQL for the tests: set %s, install the container engine %q, "+
			"or put initdb and pg_ctl on the PATH (mise install): %w", urlVariable, engine, err)
	}
	removeStalePrivate(ctx, pgCtl, os.TempDir(), time.Now())

	// The directory has mode 0700, which makes "trust" safe.
	dir, err := os.MkdirTemp("", privatePrefix)
	if err != nil {
		return nil, fmt.Errorf("make the directory of postgres: %w", err)
	}
	if err := checkSocketPath(dir); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	data, log := filepath.Join(dir, "data"), filepath.Join(dir, "log")

	out, err := exec.CommandContext(ctx, initdb, "-D", data, "-U", "windkraft", "--auth=trust", "--no-sync", //nolint:gosec // The program of the developer's PATH.
		"--encoding=UTF8", "--locale-provider=builtin", "--locale=C.UTF-8").CombinedOutput()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("initdb: %w\n%s", err, out)
	}
	// pg_ctl hands the options to a shell. Without -l the server inherits the
	// output pipe and CombinedOutput does not return.
	options := "-c listen_addresses='' -k " + shellQuote(dir) + " -p " + privatePort + " -c fsync=off"
	out, err = exec.CommandContext(ctx, pgCtl, "-D", data, "-w", "-l", log, "-o", options, "start").CombinedOutput() //nolint:gosec // See above.
	if err != nil {
		serverLog, _ := os.ReadFile(log) //nolint:gosec // The file is in the directory made above.
		// The server may not run: only the removal of the directory matters.
		_, _ = stopPrivate(ctx, pgCtl, dir)
		return nil, fmt.Errorf("start postgres: %w\n%s\n%s", err, out, serverLog)
	}

	return &instance{
		admin: &url.URL{
			Scheme: "postgres",
			User:   url.User("windkraft"),
			Path:   "/postgres",
			// The port is named, or PGPORT would change it.
			RawQuery: url.Values{"host": {dir}, "port": {privatePort}, "sslmode": {"disable"}}.Encode(),
		},
		stopper: func(ctx context.Context) {
			if out, err := stopPrivate(ctx, pgCtl, dir); err != nil {
				fmt.Fprintf(os.Stderr, "dbtest: stop postgres: %v\n%s", err, out)
			}
		},
	}, nil
}

// stopPrivate stops the server in dir and removes the directory. The error
// comes with the output of pg_ctl, also when no server runs.
func stopPrivate(ctx context.Context, pgCtl, dir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	out, errStop := exec.CommandContext(ctx, pgCtl, "-D", filepath.Join(dir, "data"), "-m", "immediate", "-w", "stop").CombinedOutput() //nolint:gosec // The program of the developer's PATH.
	return out, errors.Join(errStop, os.RemoveAll(dir))
}

// removeStalePrivate stops and removes the private servers an interrupted run
// left behind. It is best effort: a failure is not a failure of the test.
func removeStalePrivate(ctx context.Context, pgCtl, tmp string, now time.Time) {
	for _, dir := range staleDirs(tmp, now) {
		_, _ = stopPrivate(ctx, pgCtl, dir)
	}
}

// staleDirs lists the directories of private servers in tmp that are older
// than staleAfter. Only directories of mode 0700 count: another user cannot
// make one that this user can read, so pg_ctl never follows a foreign pid file.
func staleDirs(tmp string, now time.Time) []string {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return nil
	}
	var stale []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), privatePrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode().Perm() != 0o700 || now.Sub(info.ModTime()) <= staleAfter {
			continue
		}
		stale = append(stale, filepath.Join(tmp, entry.Name()))
	}
	return stale
}

// checkSocketPath fails when the socket of the server in dir cannot be opened.
func checkSocketPath(dir string) error {
	socket := filepath.Join(dir, ".s.PGSQL."+privatePort)
	if len(socket) > maxSocketPath {
		return fmt.Errorf("the socket path %s is longer than %d bytes: set a shorter TMPDIR", socket, maxSocketPath)
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

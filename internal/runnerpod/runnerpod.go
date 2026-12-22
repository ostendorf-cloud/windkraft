// SPDX-License-Identifier: Elastic-2.0

// Package runnerpod prepares the image and the pod of a runner in Kubernetes.
// Image installs the packages when the image is built. Prepare runs in the init
// container: it makes the folders on the volume, downloads the agent programs
// and writes the logins.
//
// The versions come from the pins of the host setup, so a pod and a host run the
// same programs.
package runnerpod

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Exec runs a program in a directory and returns what it printed. An empty
// directory is the current one.
type Exec func(ctx context.Context, dir, name string, args ...string) ([]byte, error)

// OSExec runs the program on this system.
func OSExec(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed programs with arguments from the pins
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

// run runs a program and puts the end of its output into the error.
func run(ctx context.Context, ex Exec, dir, name string, args ...string) error {
	out, err := ex(ctx, dir, name, args...)
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return fmt.Errorf("%s failed: %w: %s", name, err, strings.Join(lines[max(0, len(lines)-5):], " / "))
}

// writeFile replaces a file in one step, with exactly the mode given.
func writeFile(path string, mode fs.FileMode, content []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("write %s: %w", path, err), os.Remove(f.Name()))
		}
	}()
	_, werr := f.Write(content)
	if err := errors.Join(werr, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func logger(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

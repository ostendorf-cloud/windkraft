// SPDX-License-Identifier: Elastic-2.0

package runnerpod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// The keys of the login Secret.
const (
	keyGitName    = "git-name"
	keyGitEmail   = "git-email"
	keyGhToken    = "gh-token"
	keySigningKey = "signing-key"
)

// PrepareOptions are the inputs of Prepare.
type PrepareOptions struct {
	Versions setup.Versions
	// Volume is where the whole volume is mounted. Prepare makes home and agents below it.
	Volume string
	// Home is the path of the home in the runner container. The work directory is below it.
	Home string
	// LoginDir holds one file per key of the login Secret.
	LoginDir string
	// RunDir is in memory. The login files of git and gh go there.
	RunDir string
	// Codex and Antigravity choose the programs beside Claude Code.
	Codex, Antigravity bool
	// Arch is amd64 or arm64.
	Arch string
	// Root is the root of the file system that holds the apt sources. Empty is "/".
	Root string
	// RetryFor is how long a failed download is repeated, with RetryPause between two tries.
	RetryFor, RetryPause time.Duration
	Client               *http.Client
	Run                  Exec
	Log                  *slog.Logger
}

// WorkDir is the work directory of the runner below a home.
func WorkDir(home string) string { return home + "/work" }

type login struct {
	name, email, token, signingKey string
}

// readLogin reads the keys of the Secret. An error names keys, never a value.
func readLogin(dir string) (login, error) {
	var errs []error
	read := func(key string, required bool) string {
		data, err := os.ReadFile(filepath.Join(dir, key)) //nolint:gosec // a fixed key below the mount of the Secret
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("read the key %s of the login Secret: %w", key, err))
			return ""
		}
		value := strings.TrimSpace(string(data))
		if value == "" && required {
			errs = append(errs, fmt.Errorf("the login Secret has no key %s, or it is empty", key))
		}
		return value
	}
	l := login{name: read(keyGitName, true), email: read(keyGitEmail, true), token: read(keyGhToken, true), signingKey: read(keySigningKey, false)}
	// A line break or a space would change the YAML of gh.
	if strings.ContainsAny(l.token, " \t\r\n") {
		errs = append(errs, fmt.Errorf("the key %s of the login Secret holds white space", keyGhToken))
	}
	return l, errors.Join(errs...)
}

// writeLogins writes the files of git and gh, with the content a host setup writes.
func writeLogins(dir string, l login) error {
	gitconfig := "# Written by runner-pod when the pod starts.\n" + setup.GitUserName(l.name) + setup.GitUserEmail(l.email) + setup.GitCredential()
	files := map[string][]byte{filepath.Join("gh", "hosts.yml"): setup.GhHosts(l.token)}
	if l.signingKey != "" {
		line, err := setup.PublicLine(l.email, l.signingKey)
		if err != nil {
			return fmt.Errorf("the key %s of the login Secret: %w", keySigningKey, err)
		}
		key, signers := filepath.Join(dir, "signing_key"), filepath.Join(dir, "allowed_signers")
		gitconfig += setup.GitSigning(key, signers)
		files["signing_key"] = []byte(l.signingKey + "\n")
		files["allowed_signers"] = []byte(line)
	}
	files["gitconfig"] = []byte(gitconfig)
	if err := os.MkdirAll(filepath.Join(dir, "gh"), 0o700); err != nil {
		return fmt.Errorf("make the folder of the logins: %w", err)
	}
	for name, content := range files {
		if err := writeFile(filepath.Join(dir, name), 0o600, content); err != nil {
			return err
		}
	}
	return nil
}

// writeClaudeFiles writes the two files of Claude Code that are missing: no
// dialog at the start, no update of itself and no command that buys extra usage.
// A file that is there stays, it holds the sign-in and what a person changed.
func writeClaudeFiles(home, runtimeHome string) error {
	files := map[string]map[string]any{
		filepath.Join(home, ".claude.json"): {
			"hasCompletedOnboarding": true,
			"projects":               map[string]any{WorkDir(runtimeHome): map[string]any{"hasTrustDialogAccepted": true}},
		},
		filepath.Join(home, ".claude", "settings.json"): {
			"skipDangerousModePermissionPrompt": true,
			"env":                               map[string]any{"DISABLE_AUTOUPDATER": "1", "DISABLE_EXTRA_USAGE_COMMAND": "1"},
		},
	}
	for path, content := range files {
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("look for %s: %w", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("make the folder of %s: %w", path, err)
		}
		data, err := json.MarshalIndent(content, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFile(path, 0o600, append(data, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// makeFolders makes home and agents on the volume and proves that it can be written.
func makeFolders(volume string) (home, agents string, err error) {
	home, agents = filepath.Join(volume, "home"), filepath.Join(volume, "agents")
	for dir, mode := range map[string]fs.FileMode{home: 0o700, agents: 0o755} {
		err := os.MkdirAll(dir, mode)
		if err == nil {
			var probe *os.File
			if probe, err = os.CreateTemp(dir, ".probe-*"); err == nil {
				err = errors.Join(probe.Close(), os.Remove(probe.Name()))
			}
		}
		if err != nil {
			return "", "", fmt.Errorf("the volume at %s cannot be written by this user. Its storage class must honor fsGroup: %w", volume, err)
		}
	}
	return home, agents, nil
}

// Prepare makes the pod ready for the runner. It runs again at every start and
// downloads only what is missing at its pinned version.
func Prepare(ctx context.Context, o PrepareOptions) error {
	home, agents, err := makeFolders(o.Volume)
	if err != nil {
		return err
	}
	// The logins first: a missing key ends the start before a long download.
	l, err := readLogin(o.LoginDir)
	if err != nil {
		return err
	}
	if err := writeLogins(o.RunDir, l); err != nil {
		return err
	}
	logger(o.Log).Info("logins written", "signing", l.signingKey != "")
	// Before the downloads: it makes room for them.
	if err := o.removeDisabled(agents); err != nil {
		return err
	}
	programs, err := o.programs()
	if err != nil {
		return err
	}
	for _, p := range programs {
		if err := o.install(ctx, agents, p); err != nil {
			return err
		}
	}
	return writeClaudeFiles(home, o.Home)
}

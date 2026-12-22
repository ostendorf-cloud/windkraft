// SPDX-License-Identifier: Elastic-2.0

package host

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// codeModeHost is the program Codex starts to run a shell command. It looks for
// it beside its own program.
const codeModeHost = "codex-code-mode-host"

var (
	// codexVersion finds the version in the output of codex --version.
	codexVersion = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.]+)?`)
	// codexName is the name of the native program of a Codex release.
	codexName = regexp.MustCompile(`^codex(-(x86_64|aarch64)-(unknown-linux|apple|pc-windows)-[a-z]+)?$`)
)

// codeModeHostProblem reports a Codex that cannot run shell commands because
// codeModeHost is missing. It judges only a native Codex program from 0.179.0
// on. A wrapper, a shim, an older version and anything that cannot be read
// give no problem, so that a working installation is never refused.
func codeModeHostProblem(program, version string) string {
	v := codexVersion.FindStringSubmatch(version)
	if v == nil || !needsCodeModeHost(v[1], v[2]) {
		return ""
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || !codexName.MatchString(filepath.Base(path)) || !isNative(path) {
		return ""
	}
	dir := filepath.Dir(path)
	missing := filepath.Join(dir, codeModeHost)
	info, err := os.Stat(missing)
	switch {
	case err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0:
		return ""
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return ""
	}
	return fmt.Sprintf("the agent program %s cannot run shell commands: %s is missing. Run Update for a host that windkraft set up. %s",
		program, missing, handInstall(dir, v[0]))
}

// needsCodeModeHost reports whether a version is 0.179.0 or newer.
func needsCodeModeHost(major, minor string) bool {
	x, errX := strconv.Atoi(major)
	y, errY := strconv.Atoi(minor)
	return errX == nil && errY == nil && (x > 0 || y >= 179)
}

// handInstall says how to add the missing program to a Codex that a person
// installed: one command that takes it from the release of that version.
func handInstall(dir, version string) string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	system := map[string]string{"linux": "unknown-linux-musl", "darwin": "apple-darwin"}[runtime.GOOS]
	if arch == "" || system == "" {
		return "For a Codex installed by hand, add the file from the same Codex release."
	}
	return fmt.Sprintf("For a Codex installed by hand, run this as a user who can write to that folder: curl -fsSL https://github.com/openai/codex/releases/download/rust-v%s/codex-package-%s-%s.tar.gz | tar -xzf - -C %s --strip-components=1 --no-same-owner bin/%s",
		version, arch, system, quote(dir), codeModeHost)
}

// quote makes a text one word of a shell command.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// isNative reports whether a file is an ELF or Mach-O program.
func isNative(path string) bool {
	f, err := os.Open(path) //nolint:gosec // the agent program of the configuration
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil {
		return false
	}
	return slices.Contains([]string{
		"\x7fELF",
		"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe",
	}, string(magic))
}

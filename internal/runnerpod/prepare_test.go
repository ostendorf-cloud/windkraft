// SPDX-License-Identifier: Elastic-2.0

package runnerpod_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/runnerpod"
)

const (
	token   = "ghp_secretTokenOfTheTest" //nolint:gosec // a made up value
	gitName = "Ada Secretname"
	email   = "ada@secret.example"
)

// fakeApt stands in for apt-get and dpkg-deb.
type fakeApt struct {
	downloads int
	fail      int // how many updates fail first
}

func (a *fakeApt) run(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	switch {
	case name == "apt-get" && slices.Contains(args, "update"):
		if a.fail > 0 {
			a.fail--
			return []byte("E: could not resolve the host"), errors.New("exit status 100")
		}
		return nil, nil
	case name == "apt-get" && slices.Contains(args, "download"):
		a.downloads++
		return nil, os.WriteFile(filepath.Join(dir, "claude.deb"), []byte(args[len(args)-1]), 0o600)
	case name == "dpkg-deb":
		version, err := os.ReadFile(args[1])
		if err != nil {
			return nil, err
		}
		bin := filepath.Join(args[2], "usr", "bin")
		if err := os.MkdirAll(bin, 0o700); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(bin, "claude"), version, 0o755) //nolint:gosec // a fake program
	}
	return nil, errors.New("unexpected program " + name)
}

// tarGz builds an archive of files, a map from the path in it to the content.
func tarGz(t *testing.T, members map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	for _, member := range slices.Sorted(maps.Keys(members)) {
		content := members[member]
		if err := w.WriteHeader(&tar.Header{Name: member, Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fixture struct {
	options runnerpod.PrepareOptions
	apt     *fakeApt
	log     *bytes.Buffer
	// hits counts the requests for an archive, broken cuts that many answers short.
	hits, broken int
}

func signingKey(t *testing.T) string {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{apt: &fakeApt{}, log: &bytes.Buffer{}}
	archive := tarGz(t, map[string]string{"bin/codex": "codex program", "bin/codex-code-mode-host": "host program", "bin/unused": "not wanted"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.hits++
		if f.broken > 0 {
			f.broken--
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write(archive[:10])
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(archive)
	dir := t.TempDir()
	login := filepath.Join(dir, "login")
	if err := os.Mkdir(login, 0o700); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"git-name": gitName, "git-email": email + "\n", "gh-token": token + "\n", "signing-key": signingKey(t)} {
		if err := os.WriteFile(filepath.Join(login, key), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.options = runnerpod.PrepareOptions{
		Versions: setup.Versions{
			Packages: []setup.Package{{Name: "claude-code", Version: "1.0.0-1"}},
			Agents: map[string]setup.Agent{"codex": {
				Version: "rust-v1", Binary: "codex", Hash: "sha256",
				Files:    map[string]string{"codex": "bin/codex", "codex-code-mode-host": "bin/codex-code-mode-host"},
				Archives: map[string]setup.Archive{"amd64": {URL: srv.URL + "/codex.tar.gz", Sum: hex.EncodeToString(sum[:])}},
			}},
		},
		Volume: filepath.Join(dir, "volume"), Home: "/var/lib/windkraft-runner", LoginDir: login, RunDir: filepath.Join(dir, "run"),
		Claude: true, Codex: true, Arch: "amd64", Client: srv.Client(), Run: f.apt.run,
		Log: slog.New(slog.NewJSONHandler(f.log, nil)),
	}
	return f
}

func (f *fixture) prepare(t *testing.T) {
	t.Helper()
	if err := runnerpod.Prepare(t.Context(), f.options); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...)) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mode(t *testing.T, path ...string) os.FileMode {
	t.Helper()
	info, err := os.Stat(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestPrepareFirstStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	o := f.options

	for link, want := range map[string]string{"claude": "claude-code=1.0.0-1", "codex": "codex program"} {
		path := filepath.Join(o.Volume, "agents", "bin", link)
		if got := read(t, path); got != want {
			t.Errorf("%s holds %q, want %q", link, got, want)
		}
		target, err := os.Readlink(path)
		if err != nil || filepath.IsAbs(target) {
			t.Errorf("%s must be a relative link: %q %v", link, target, err)
		}
	}
	codex := filepath.Join(o.Volume, "agents", "codex", "rust-v1")
	if got := read(t, codex, "codex-code-mode-host"); got != "host program" || mode(t, codex, "codex-code-mode-host") != 0o755 {
		t.Errorf("codex-code-mode-host = %q", got)
	}
	if _, err := os.Stat(filepath.Join(codex, "unused")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that is not listed was installed: %v", err)
	}
	for _, path := range []string{"gitconfig", "gh/hosts.yml", "signing_key", "allowed_signers"} {
		if got := mode(t, o.RunDir, path); got != 0o600 {
			t.Errorf("%s has mode %o", path, got)
		}
	}
	gitconfig := read(t, o.RunDir, "gitconfig")
	for _, want := range []string{`name = "` + gitName + `"`, `email = "` + email + `"`, "gpgsign = true", "signingkey = " + filepath.Join(o.RunDir, "signing_key"), "gh auth git-credential", "insteadOf = git@github.com:", "insteadOf = ssh://git@github.com/"} {
		if !strings.Contains(gitconfig, want) {
			t.Errorf("gitconfig lacks %q", want)
		}
	}
	if got := read(t, o.RunDir, "gh/hosts.yml"); !strings.Contains(got, "oauth_token: "+token+"\n") {
		t.Errorf("hosts.yml = %q", got)
	}
	if got := read(t, o.RunDir, "allowed_signers"); !strings.HasPrefix(got, email+" ssh-ed25519 ") {
		t.Errorf("allowed_signers = %q", got)
	}

	var claude struct {
		Onboarded bool                       `json:"hasCompletedOnboarding"`
		Projects  map[string]map[string]bool `json:"projects"`
	}
	var settings struct {
		SkipPrompt bool              `json:"skipDangerousModePermissionPrompt"`
		Env        map[string]string `json:"env"`
	}
	if err := errors.Join(
		json.Unmarshal([]byte(read(t, o.Volume, "home/.claude.json")), &claude),
		json.Unmarshal([]byte(read(t, o.Volume, "home/.claude/settings.json")), &settings),
	); err != nil {
		t.Fatal(err)
	}
	if !claude.Onboarded || !claude.Projects["/var/lib/windkraft-runner/work"]["hasTrustDialogAccepted"] {
		t.Errorf(".claude.json = %+v", claude)
	}
	if !settings.SkipPrompt || settings.Env["DISABLE_AUTOUPDATER"] != "1" || settings.Env["DISABLE_EXTRA_USAGE_COMMAND"] != "1" {
		t.Errorf("settings.json = %+v", settings)
	}
	for _, secret := range []string{token, gitName, email, "PRIVATE KEY"} {
		if strings.Contains(f.log.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

func TestPrepareSecondStartDownloadsNothingAndKeepsClaudeFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	own := filepath.Join(f.options.Volume, "home", ".claude.json")
	if err := os.WriteFile(own, []byte("signed in"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.prepare(t)
	if f.hits != 1 || f.apt.downloads != 1 {
		t.Errorf("downloads: %d archives, %d packages, want 1 each", f.hits, f.apt.downloads)
	}
	if got := read(t, own); got != "signed in" {
		t.Errorf(".claude.json was overwritten: %q", got)
	}
}

func TestPrepareRepairsAVersionWithoutOneOfItsFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	second := filepath.Join(f.options.Volume, "agents", "codex", "rust-v1", "codex-code-mode-host")
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	f.prepare(t)
	if got := read(t, second); got != "host program" || f.hits != 2 {
		t.Errorf("codex-code-mode-host = %q after %d downloads", got, f.hits)
	}
}

func TestPrepareRemovesAProgramThatIsSwitchedOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	f.options.Codex = false
	f.prepare(t)
	agents := filepath.Join(f.options.Volume, "agents")
	for _, gone := range []string{"codex", "bin/codex"} {
		if _, err := os.Lstat(filepath.Join(agents, gone)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	if got := read(t, agents, "bin/claude"); got != "claude-code=1.0.0-1" {
		t.Errorf("claude = %q", got)
	}
}

func absent(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is there: %v", name, err)
		}
	}
}

func TestPrepareFirstStartWithClaudeOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.options.Claude = false
	// Off needs no pinned package either.
	f.options.Versions.Packages = nil
	f.prepare(t)
	if f.apt.downloads != 0 {
		t.Errorf("packages downloaded: %d", f.apt.downloads)
	}
	absent(t, f.options.Volume, "agents/claude", "agents/bin/claude", "home/.claude.json", "home/.claude/settings.json")
	if got := read(t, f.options.Volume, "agents/bin/codex"); got != "codex program" {
		t.Errorf("codex = %q", got)
	}
}

func TestPrepareRemovesClaudeThatIsSwitchedOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	own := filepath.Join(f.options.Volume, "home", ".claude.json")
	if err := os.WriteFile(own, []byte("signed in"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.options.Claude = false
	f.prepare(t)
	absent(t, f.options.Volume, "agents/claude", "agents/bin/claude")
	if got := read(t, own); got != "signed in" {
		t.Errorf(".claude.json = %q", got)
	}
	if got := read(t, f.options.Volume, "agents/bin/codex"); got != "codex program" {
		t.Errorf("codex = %q", got)
	}
}

func TestPrepareWithEveryProgramOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.options.Claude, f.options.Codex = false, false
	f.prepare(t)
	if f.hits+f.apt.downloads != 0 {
		t.Errorf("downloads: %d archives, %d packages", f.hits, f.apt.downloads)
	}
}

func TestPrepareNewPinReplacesTheOldVersion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.prepare(t)
	f.options.Versions.Packages[0].Version = "2.0.0-1"
	f.prepare(t)
	agents := filepath.Join(f.options.Volume, "agents")
	if got := read(t, agents, "bin/claude"); got != "claude-code=2.0.0-1" {
		t.Errorf("claude = %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(agents, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "2.0.0-1" {
		t.Errorf("versions = %v", entries)
	}
}

func TestPrepareDownloads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		change  func(*fixture)
		wantErr string
		hits    int
	}{
		{name: "a wrong checksum is not repeated", wantErr: "does not match the pinned checksum", hits: 1, change: func(f *fixture) {
			a := f.options.Versions.Agents["codex"].Archives["amd64"]
			a.Sum = "00"
			f.options.Versions.Agents["codex"].Archives["amd64"] = a
			f.options.RetryFor = time.Minute
		}},
		{name: "an archive without one of the files leaves nothing", wantErr: "the archive has no file bin/absent", hits: 1, change: func(f *fixture) {
			f.options.Versions.Agents["codex"].Files["absent"] = "bin/absent"
		}},
		{name: "a broken download leaves nothing", wantErr: "unexpected EOF", hits: 1, change: func(f *fixture) { f.broken = 1 }},
		{name: "a broken download is repeated", hits: 2, change: func(f *fixture) { f.broken, f.options.RetryFor = 1, time.Minute }},
		{name: "apt is repeated", hits: 1, change: func(f *fixture) { f.apt.fail, f.options.RetryFor = 2, time.Minute }},
		{name: "no download for this architecture", wantErr: "no pinned download", change: func(f *fixture) { f.options.Arch = "riscv64" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c.change(f)
			err := runnerpod.Prepare(t.Context(), f.options)
			if f.hits != c.hits {
				t.Errorf("requests = %d, want %d", f.hits, c.hits)
			}
			codex := filepath.Join(f.options.Volume, "agents", "codex")
			if c.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error = %v, want %q", err, c.wantErr)
			}
			if entries, _ := os.ReadDir(codex); len(entries) != 0 {
				t.Errorf("left behind: %v", entries)
			}
		})
	}
}

func TestPrepareLoginKeys(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"git-name", "git-email", "gh-token", "signing-key"} {
		t.Run("missing "+key, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			if err := os.Remove(filepath.Join(f.options.LoginDir, key)); err != nil {
				t.Fatal(err)
			}
			err := runnerpod.Prepare(t.Context(), f.options)
			if err == nil || !strings.Contains(err.Error(), "no key "+key) {
				t.Fatalf("error = %v", err)
			}
			if f.hits+f.apt.downloads != 0 {
				t.Error("downloaded before the login was complete")
			}
		})
	}
	t.Run("a key that cannot be read as a key is not printed", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		if err := os.WriteFile(filepath.Join(f.options.LoginDir, "signing-key"), []byte("not-a-key-SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := runnerpod.Prepare(t.Context(), f.options)
		if err == nil || !strings.Contains(err.Error(), "signing-key") || strings.Contains(err.Error()+f.log.String(), "SECRET") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestPrepareVolumeThatCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A file where the volume should be: no user can make folders in it.
	f.options.Volume = filepath.Join(f.options.LoginDir, "git-name")
	err := runnerpod.Prepare(t.Context(), f.options)
	if err == nil || !strings.Contains(err.Error(), "cannot be written") {
		t.Fatalf("error = %v", err)
	}
}

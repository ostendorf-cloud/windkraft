// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// A host gets the pinned program and warns when its adapter was verified with
// another version, so a pin moves only together with VerifiedVersion.
func TestPinsMatchTheVerifiedVersions(t *testing.T) {
	v, err := LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := v.Package(claudePackage)
	// The Debian revision follows the hyphen.
	claudeVersion, _, _ := strings.Cut(claude.Version, "-")
	for _, tt := range []struct {
		name, pin string
		adapter   interface{ VerifiedVersion() string }
	}{
		{"claude", claudeVersion, agent.Claude{}},
		{"codex", strings.TrimPrefix(v.Agents["codex"].Version, "rust-v"), agent.Codex{}},
		{"antigravity", v.Agents["antigravity"].Version, agent.Antigravity{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if want := tt.adapter.VerifiedVersion(); tt.pin != want {
				t.Errorf("versions.yaml pins %s, the adapter is verified with %s: run \"Checks for a new version\" in docs/04.reference/9.agent-programs.md and move both together", tt.pin, want)
			}
		})
	}
}

func TestVersionsFile(t *testing.T) {
	v, err := LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	hex := func(n int) *regexp.Regexp { return regexp.MustCompile(`^[0-9a-f]{` + itoa(n) + `}$`) }
	t.Run("keys", func(t *testing.T) {
		if len(v.Repositories) != 1 || v.Repositories[0].Name != claudeRepository {
			t.Fatalf("repositories = %d, want the one of Claude Code", len(v.Repositories))
		}
		for _, r := range v.Repositories {
			if !strings.HasPrefix(r.URI, "https://") || !strings.HasPrefix(r.KeyURL, "https://") || r.Suite == "" || r.Component == "" {
				t.Errorf("%s: incomplete: %+v", r.Name, r)
			}
			if !hex(64).MatchString(r.KeySHA256) {
				t.Errorf("%s: key_sha256 %q is no SHA-256", r.Name, r.KeySHA256)
			}
			if !regexp.MustCompile(`^[0-9A-F]{40}$`).MatchString(r.KeyFingerprint) {
				t.Errorf("%s: key_fingerprint %q is no fingerprint", r.Name, r.KeyFingerprint)
			}
			if !strings.HasPrefix(r.KeyPath, "/etc/apt/keyrings/") {
				t.Errorf("%s: key_path %q", r.Name, r.KeyPath)
			}
		}
	})
	t.Run("third party packages are exact", func(t *testing.T) {
		if len(v.Packages) != 1 {
			t.Fatalf("packages = %v, want claude-code only", v.Packages)
		}
		p, ok := v.Package("claude-code")
		if !ok || !regexp.MustCompile(`^\d[\w.+~-]*$`).MatchString(p.Version) {
			t.Errorf("claude-code: version %q is not exact", p.Version)
		}
		if p.Version < "2.1.354" {
			t.Errorf("claude-code %s is older than 2.1.354", p.Version)
		}
	})
	t.Run("archives have a checksum for both architectures", func(t *testing.T) {
		for _, name := range []string{"codex", "antigravity"} {
			a, ok := v.Agents[name]
			if !ok || a.Version == "" || a.Binary == "" {
				t.Fatalf("%s: missing or incomplete", name)
			}
			size := map[string]int{"sha256": 64, "sha512": 128}[a.Hash]
			if size == 0 {
				t.Fatalf("%s: hash %q", name, a.Hash)
			}
			for _, arch := range []string{"amd64", "arm64"} {
				ar, ok := a.Archives[arch]
				if !ok || !strings.HasPrefix(ar.URL, "https://") || !hex(size).MatchString(ar.Sum) {
					t.Errorf("%s %s: %+v", name, arch, ar)
				}
			}
		}
	})
	t.Run("uv, mise and gh are pinned for both architectures", func(t *testing.T) {
		for name, a := range map[string]Agent{"uv": v.UV, "mise": v.Mise, "gh": v.Gh} {
			if !regexp.MustCompile(`^v?\d+\.\d+\.\d+$`).MatchString(a.Version) || a.Binary != name || a.Files[name] == "" || a.Hash != "sha256" {
				t.Fatalf("%s: %+v", name, a)
			}
			for _, arch := range []string{"amd64", "arm64"} {
				ar, ok := a.Archives[arch]
				if !ok || !strings.HasPrefix(ar.URL, "https://") || !strings.Contains(ar.URL, "/"+a.Version+"/") || ar.Dir == "" || !hex(64).MatchString(ar.Sum) {
					t.Errorf("%s %s: %+v", name, arch, ar)
				}
				// The folder of gh names its version, so it moves with the pin.
				if name == "gh" && ar.Dir != "gh_"+strings.TrimPrefix(a.Version, "v")+"_linux_"+arch {
					t.Errorf("gh %s: dir %q", arch, ar.Dir)
				}
			}
		}
	})
	t.Run("agents name the files they install", func(t *testing.T) {
		for name, a := range v.Agents {
			if _, ok := a.Files[a.Binary]; !ok {
				t.Errorf("%s: the binary %q is not among the files %v", name, a.Binary, a.Files)
			}
			for file, member := range a.Files {
				if strings.Contains(file, "/") || member == "" {
					t.Errorf("%s: file %q from %q", name, file, member)
				}
			}
		}
		if got := v.Agents["codex"].Files["codex-code-mode-host"]; got != "bin/codex-code-mode-host" {
			t.Errorf("codex-code-mode-host comes from %q", got)
		}
	})
	t.Run("chromium names follow the release", func(t *testing.T) {
		if !contains(v.ChromiumPackages("debian", "13"), "libasound2t64") || contains(v.ChromiumPackages("debian", "12"), "libasound2t64") {
			t.Error("t64 names are wrong for Debian")
		}
		if !contains(v.ChromiumPackages("ubuntu", "24.04"), "libglib2.0-0t64") || !contains(v.ChromiumPackages("ubuntu", "22.04"), "libglib2.0-0") {
			t.Error("t64 names are wrong for Ubuntu")
		}
		if l := v.ChromiumPackages("ubuntu", "26.04"); !contains(l, "libasound2t64") || contains(l, "libasound2") {
			t.Errorf("t64 names are wrong for Ubuntu 26.04: %v", l)
		}
	})
	t.Run("chromium has the fonts of CI", func(t *testing.T) {
		for _, r := range []struct{ id, version string }{
			{"debian", "12"}, {"debian", "13"}, {"ubuntu", "22.04"}, {"ubuntu", "24.04"}, {"ubuntu", "26.04"},
		} {
			if !contains(v.ChromiumPackages(r.id, r.version), "fonts-dejavu-core") {
				t.Errorf("%s %s: fonts-dejavu-core is missing", r.id, r.version)
			}
		}
	})
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func itoa(n int) string {
	return map[int]string{64: "64", 128: "128"}[n]
}

// The runner of a host and the one of the image build the box of an agent with bwrap.
func TestBubblewrapIsAPackageOfTheDistribution(t *testing.T) {
	t.Parallel()
	v, err := LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v.Distribution, "bubblewrap") {
		t.Errorf("distribution = %v", v.Distribution)
	}
}

// A runner on a host and the one of the image unpack downloads with the same tools.
func TestArchiveToolsArePackagesOfTheDistribution(t *testing.T) {
	t.Parallel()
	v, err := LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bzip2", "xz-utils", "zstd"} {
		if !slices.Contains(v.Distribution, name) {
			t.Errorf("%s is missing in distribution = %v", name, v.Distribution)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type releaseOnly struct{ SetupSteps }

func (releaseOnly) Release() (Cosign, string, string, string) {
	arch := map[string]string{"amd64": "0", "arm64": "0"}
	return Cosign{URL: arch, SHA256: arch}, "https://example.com/releases/", "identity", "issuer"
}

// machine is a file system and the commands the script asks about the system.
type machine struct {
	root, bin string
	script    string
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the script runs on Linux")
	}
	h := NewHandlers(nil, nil, nil, nil)
	h.SetSetup(releaseOnly{})
	h.SetCommand("1.2.3", "https://windkraft.example.com")
	script, err := h.InstallScript()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := &machine{root: filepath.Join(dir, "root"), bin: filepath.Join(dir, "bin")}
	m.script = filepath.Join(dir, "install.sh")
	if !strings.Contains(script, "\nROOT=''\n") {
		t.Fatal("the script has no ROOT")
	}
	m.write(t, m.script, strings.Replace(script, "\nROOT=''\n", "\nROOT='"+m.root+"'\n", 1), 0o600)
	m.write(t, m.root+"/etc/os-release", "ID=debian\nVERSION_ID=\"13\"\n", 0o600)
	m.write(t, m.root+"/proc/1/comm", "systemd\n", 0o600)
	m.write(t, m.root+"/proc/sys/kernel/osrelease", "6.12.0-amd64\n", 0o600)
	m.stub(t, "id", "echo 0")
	m.stub(t, "uname", "echo x86_64")
	m.stub(t, "df", "echo header; echo '/dev/sda1 1 1 20971520 5% /'")
	m.stub(t, "curl", "exit 0")
	return m
}

func (m *machine) write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) stub(t *testing.T, name, body string) {
	t.Helper()
	m.write(t, filepath.Join(m.bin, name), "#!/bin/sh\n"+body+"\n", 0o700)
}

func (m *machine) run(args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "sh", append([]string{m.script}, args...)...) //nolint:gosec // The script of the test.
	cmd.Env = []string{"PATH=" + m.bin + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

const commandToken = "wke_0123456789012345678901234567890123456789012"

func TestTheScriptNamesAllThatIsMissingAndChangesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.stub(t, "id", "echo 1000")
	m.stub(t, "uname", "echo riscv64")
	m.stub(t, "df", "echo header; echo '/dev/sda1 1 1 1000 99% /'")
	m.stub(t, "curl", "exit 7")
	m.write(t, m.root+"/etc/os-release", "ID=fedora\nVERSION_ID=\"42\"\n", 0o600)
	m.write(t, m.root+"/proc/1/comm", "bash\n", 0o600)
	out, err := m.run("--token", commandToken, "--yes")
	if err == nil {
		t.Fatal("the script passed")
	}
	for _, want := range []string{"root:", "fedora 42", "x86_64 or aarch64", "systemd", "10 GiB", "a connection to https://windkraft.example.com", "the token was not used"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(m.root + "/opt"); err == nil {
		t.Error("something was installed")
	}
}

func TestTheScriptClosesWSLAndKeepsOtherLines(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(t, m.root+"/proc/sys/kernel/osrelease", "5.15.167.4-microsoft-standard-WSL2\n", 0o600)
	conf := m.root + "/etc/wsl.conf"
	m.write(t, conf, "# mine\n[network]\nhostname=build\n[interop]\nenabled=true\n[user]\ndefault=me\n", 0o600)
	out, err := m.run("--token", commandToken, "--yes")
	if err != nil || !strings.Contains(out, "wsl --terminate") || !strings.Contains(out, "The token was not used.") {
		t.Fatalf("%v:\n%s", err, out)
	}
	got, err := os.ReadFile(conf) //nolint:gosec // A file of the test.
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# mine\n", "hostname=build\n", "default=me\n", "[boot]\nsystemd=true", "[automount]\nenabled=false\nmountFsTab=false", "[interop]\nenabled=false", "appendWindowsPath=false"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("wsl.conf lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(string(got), "enabled=true") || strings.Count(string(got), "[interop]") != 1 {
		t.Errorf("wsl.conf:\n%s", got)
	}
	// A second run finds nothing to change and goes on to the download, which this machine
	// cannot do.
	out, _ = m.run("--token", commandToken, "--yes")
	again, err := os.ReadFile(conf) //nolint:gosec // A file of the test.
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(got) || strings.Contains(out, "/etc/wsl.conf is changed") {
		t.Errorf("the second run changed the file:\n%s\n%s", again, out)
	}
}

func TestTheScriptInstallsNothingItCannotVerify(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	// The download answers, but cosign does not match its checksum.
	m.stub(t, "curl", `while [ $# -gt 1 ]; do [ "$1" = -o ] && echo not-cosign >"$2"; shift; done`)
	out, err := m.run("--token", commandToken, "--yes")
	if err == nil || !strings.Contains(out, "does not match its pinned checksum") {
		t.Errorf("%v:\n%s", err, out)
	}
}

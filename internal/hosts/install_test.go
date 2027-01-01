// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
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
	if mode&0o111 != 0 {
		waitExecutable(t, path)
	}
}

// waitExecutable runs a script until the system stops answering "text file busy": a test beside this
// one can fork while the script is open for writing. The shell of the script would otherwise pass
// over a busy stub and run the program of the host.
func waitExecutable(t *testing.T, path string) {
	t.Helper()
	for range 50 {
		err := exec.CommandContext(t.Context(), path).Run() //nolint:gosec // A script of the test.
		if !errors.Is(err, syscall.ETXTBSY) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the script stayed busy")
}

func (m *machine) stub(t *testing.T, name, body string) {
	t.Helper()
	m.write(t, filepath.Join(m.bin, name), "#!/bin/sh\n"+body+"\n", 0o700)
}

func (m *machine) run(args ...string) (string, error) { return m.runWith("", args...) }

// runWith runs the script with a standard input.
func (m *machine) runWith(stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "sh", append([]string{m.script}, args...)...) //nolint:gosec // The script of the test.
	cmd.Env = []string{"PATH=" + m.bin + ":" + os.Getenv("PATH"), "WSL_DISTRO_NAME=Ubuntu-24.04"}
	cmd.Stdin = strings.NewReader(stdin)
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

// A process that a parallel test forks can hold a stub open for writing for a moment.
func TestAStubThatIsStillOpenForWritingIsNotPassedOver(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	held, err := os.OpenFile(filepath.Join(m.bin, "id"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { _ = held.Close() })
	m.stub(t, "id", "echo 0")
	out, _ := m.run("--token", commandToken, "--yes")
	if strings.Contains(out, "root:") {
		t.Errorf("the script did not run the stub:\n%s", out)
	}
}

// wslMachine is a distribution on which the script reaches its end.
func wslMachine(t *testing.T) *machine {
	t.Helper()
	m := newMachine(t)
	m.write(t, m.root+"/proc/sys/kernel/osrelease", "5.15.167.4-microsoft-standard-WSL2\n", 0o600)
	m.write(t, m.root+"/etc/wsl.conf", "[boot]\nsystemd=true\n[automount]\nenabled=false\nmountFsTab=false\n[interop]\nenabled=false\nappendWindowsPath=false\n", 0o600)
	opt := m.root + "/opt/windkraft-host"
	m.stub(t, "sha256sum", "exit 0")
	// The link "current" points to /opt of the real machine, so the test writes the program itself.
	m.stub(t, "ln", "exit 0")
	m.write(t, opt+"/cosign", "", 0o600)
	m.write(t, opt+"/1.2.3/windkraft-runner", "#!/bin/sh\n", 0o700)
	m.write(t, opt+"/current/windkraft-runner", "#!/bin/sh\ncat >/dev/null\n", 0o700)
	return m
}

func TestTheScriptPrintsATaskForPowerShell(t *testing.T) {
	t.Parallel()
	m := wslMachine(t)
	// Another sleep does not count as a process that keeps the distribution running.
	m.write(t, m.root+"/proc/7/cmdline", "sleep\x00100\x00", 0o600)
	out, err := m.run("--token", commandToken, "--yes")
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	for _, want := range []string{
		"Open PowerShell as administrator",
		"not tried on Windows",
		"  $action = New-ScheduledTaskAction -Execute conhost.exe -Argument '--headless wsl.exe -d Ubuntu-24.04 -u root -e sleep infinity'\n",
		"  $trigger = New-ScheduledTaskTrigger -AtLogOn -User \"$env:USERDOMAIN\\$env:USERNAME\"\n",
		"  $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries\n",
		"  $settings.ExecutionTimeLimit = 'PT0S'\n",
		"  Register-ScheduledTask -TaskName windkraft -Action $action -Trigger $trigger -Settings $settings -Force\n",
		"  Start-ScheduledTask -TaskName windkraft\n",
		"somebody\nmust sign in",
		"needs the password of the account",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"schtasks", "%USERNAME%"} {
		if strings.Contains(out, bad) {
			t.Errorf("the output has %q:\n%s", bad, out)
		}
	}
}

func TestTheScriptSuggestsNoSecondTask(t *testing.T) {
	t.Parallel()
	m := wslMachine(t)
	m.write(t, m.root+"/proc/8/cmdline", "sleep\x00infinity\x00", 0o600)
	out, err := m.run("--token", commandToken, "--yes")
	if err != nil || !strings.Contains(out, "you need no second task") || strings.Contains(out, "ScheduledTask") {
		t.Fatalf("%v:\n%s", err, out)
	}
}

// The script downloads the runner of the release of the server, under the names a release builds.
func TestInstallScriptDownloadsTheRunnerOfTheRelease(t *testing.T) {
	t.Parallel()
	steps, err := setup.New(setup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandlers(nil, nil, nil, nil)
	h.SetSetup(steps)
	h.SetCommand("1.2.3", "https://windkraft.example.com")
	script, err := h.InstallScript()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"https://github.com/ostendorf-cloud/windkraft/releases/download/",
		`archive="windkraft-runner_${VERSION}_linux_${arch}.tar.gz"`,
		`"${RELEASE_BASE}v$VERSION/$archive"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the script lacks %s", want)
		}
	}
}

// installed is a machine on which the program of the service only keeps what it is given.
func installed(t *testing.T) *machine {
	t.Helper()
	m := newMachine(t)
	opt := m.root + "/opt/windkraft-host"
	m.stub(t, "sha256sum", "exit 0")
	m.stub(t, "ln", "exit 0")
	m.write(t, opt+"/cosign", "", 0o600)
	m.write(t, opt+"/1.2.3/windkraft-runner", "#!/bin/sh\n", 0o700)
	m.write(t, opt+"/current/windkraft-runner", "#!/bin/sh\n[ $# = 0 ] || cat >'"+m.root+"/given'\n", 0o700)
	return m
}

func TestTheScriptReadsTheTokenFromTheStandardInput(t *testing.T) {
	t.Parallel()
	for name, input := range map[string]string{"with a line break": commandToken + "\n", "without one": commandToken} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := installed(t)
			out, err := m.runWith(input, "--yes", "--token-stdin")
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			got, err := os.ReadFile(m.root + "/given")
			if err != nil || string(got) != commandToken+"\n" {
				t.Errorf("the service got %q, %v", got, err)
			}
			if strings.Contains(out, commandToken) {
				t.Error("the script printed the token")
			}
		})
	}
}

func TestTheScriptRefusesTwoTokensAndAnEmptyInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, input, want string
		args              []string
	}{
		{"both options", commandToken + "\n", "do not go together", []string{"--token", commandToken, "--token-stdin", "--yes"}},
		{"both options the other way round", commandToken + "\n", "do not go together", []string{"--token-stdin", "--token", commandToken, "--yes"}},
		{"no input", "", "no token on the standard input", []string{"--token-stdin", "--yes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := installed(t)
			out, err := m.runWith(tt.input, tt.args...)
			if err == nil || !strings.Contains(out, tt.want) {
				t.Errorf("%v:\n%s", err, out)
			}
			if _, err := os.Stat(m.root + "/given"); err == nil {
				t.Error("the service was enrolled")
			}
		})
	}
}

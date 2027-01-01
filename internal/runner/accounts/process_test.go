// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package accounts_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
)

func TestCodexPreparationAcrossProcesses(t *testing.T) {
	t.Parallel()
	if home := os.Getenv("ACCOUNT_TEST_HOME"); home != "" {
		input := bufio.NewScanner(os.Stdin)
		for input.Scan() {
			if _, _, err := accounts.Prepare(home, gen.Codex, input.Text(), ""); err != nil {
				t.Fatal(err)
			}
			fmt.Println("ready")
		}
		if err := input.Err(); err != nil {
			t.Fatal(err)
		}
		return
	}

	home := t.TempDir()
	shared := filepath.Join(home, ".codex", "plugins")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexPreparationAcrossProcesses$") //nolint:gosec // Run this test in a second runner process.
	cmd.Env = []string{"ACCOUNT_TEST_HOME=" + home}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := input.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	replies := bufio.NewScanner(output)
	for i := range 100 {
		login := fmt.Sprintf("work-%d", i)
		dir, err := accounts.Path(home, gen.Codex, login)
		if err != nil {
			t.Fatal(err)
		}
		local := filepath.Join(dir, "plugins")
		if err := os.MkdirAll(local, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(input, login); err != nil {
			t.Fatal(err)
		}
		if err := accounts.PrepareCodexPlugins(home, login); err != nil {
			t.Fatal(err)
		}
		if !replies.Scan() || replies.Text() != "ready" {
			t.Fatalf("runner preparation: %s, %v", replies.Text(), replies.Err())
		}
		if got, err := os.Readlink(local); err != nil || got != shared {
			t.Fatalf("plugins link = %q, %v", got, err)
		}
	}
}

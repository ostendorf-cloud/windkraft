// SPDX-License-Identifier: Elastic-2.0

// Command fakegh stands in for the gh CLI in tests. FAKE_GH_DIR names a
// directory with the script, a testutil.GHScript. Every call logs its arguments
// to calls.log. A call the script does not answer ends with exit code 98 and is
// logged to unscripted.log too, which fails the test.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func main() {
	dir := os.Getenv("FAKE_GH_DIR")
	if dir == "" {
		fail(99, "FAKE_GH_DIR is not set")
	}
	args := os.Args[1:]
	record(filepath.Join(dir, "calls.log"), args)

	file, err := testutil.OpenGHScript(dir)
	if err != nil {
		fail(99, err)
	}
	before, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		fail(99, err)
	}
	var script testutil.GHScript
	if err := json.Unmarshal(before, &script); err != nil {
		fail(99, err)
	}
	read, _ := json.Marshal(script)
	answer, err := script.Answer(args)
	if err != nil {
		record(filepath.Join(dir, testutil.UnscriptedLog), args)
		fail(98, err)
	}
	if after, _ := json.Marshal(script); string(after) != string(read) {
		// A step was consumed: write the script through a rename, so no reader sees
		// half a file. A script that a test replaced since the read is lost.
		if err := testutil.ReplaceGHScript(dir, fmt.Sprintf("state.%d.tmp", os.Getpid()), after); err != nil {
			fail(99, err)
		}
	}
	if script.HeadRepo != "" && strings.Contains(answer.Stdout, headPlaceholder) {
		out, err := exec.Command("git", "--git-dir="+script.HeadRepo, "rev-parse", "--verify", script.HeadRef).Output() //nolint:gosec,noctx // a test program with a repository of the test
		if err != nil {
			fail(99, err)
		}
		answer.Stdout = strings.ReplaceAll(answer.Stdout, headPlaceholder, strings.TrimSpace(string(out)))
	}
	fmt.Fprint(os.Stdout, answer.Stdout)
	fmt.Fprint(os.Stderr, answer.Stderr)
	os.Exit(answer.Exit)
}

// headPlaceholder stands for the head commit of HeadRef in an answer.
const headPlaceholder = "@HEAD@"

// record adds the arguments of a call to a log, one JSON array in each line.
func record(path string, args []string) {
	log, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // a path of the test
	if err != nil {
		fail(99, err)
	}
	line, _ := json.Marshal(args)
	fmt.Fprintf(log, "%s\n", line)
	_ = log.Close()
}

func fail(code int, reason any) {
	fmt.Fprintln(os.Stderr, reason)
	os.Exit(code)
}

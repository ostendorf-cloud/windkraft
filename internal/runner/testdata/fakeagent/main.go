// SPDX-License-Identifier: Elastic-2.0

// Command fakeagent stands in for the agent program in tests. It reads the
// brief named by WINDKRAFT_BRIEF_FILE. The line "mode=<name>" of the brief
// picks what it does. The line "gate=<path>" names a file it waits for in the
// mode "big". Its arguments are printed, so a test sees how it was started.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	briefPath := os.Getenv("WINDKRAFT_BRIEF_FILE")
	resultPath := os.Getenv("WINDKRAFT_RESULT_FILE")
	brief, err := os.ReadFile(briefPath)
	if err != nil {
		fmt.Println("cannot read the brief:", err)
		os.Exit(3)
	}
	mode, gate := "ok", ""
	for _, line := range strings.Split(string(brief), "\n") {
		if v, ok := strings.CutPrefix(line, "mode="); ok {
			mode = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "gate="); ok {
			gate = strings.TrimSpace(v)
		}
	}
	cwd, _ := os.Getwd()
	leak := false
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "WINDKRAFT_RUNNER_") {
			leak = true
		}
	}
	fmt.Printf("agent start mode=%s\n", mode)
	fmt.Printf("args=%s\n", strings.Join(os.Args[1:], " "))
	fmt.Printf("cwd=%s\n", cwd)
	fmt.Printf("runner-env-leak=%v\n", leak)

	switch mode {
	case "ok":
		commit(cwd)
		writeResult(resultPath, `{"outcome":"done","comment":"all good"}`)
	case "exit1":
		fmt.Println("something broke")
		os.Exit(1)
	case "noresult":
	case "invalid":
		writeResult(resultPath, "this is not json")
	case "symlink_result":
		if err := os.Symlink(briefPath, resultPath); err != nil {
			fmt.Println("cannot link:", err)
			os.Exit(5)
		}
	case "fifo_result":
		if err := syscall.Mkfifo(resultPath, 0o600); err != nil {
			fmt.Println("cannot make a fifo:", err)
			os.Exit(5)
		}
	case "bad_utf8":
		writeResult(resultPath, "{\"outcome\":\"done\",\"comment\":\"\xff\xfe\"}")
	case "resume_fail":
		for _, a := range os.Args[1:] {
			if a == "--resume=true" {
				fmt.Println("No conversation found with that session ID")
				os.Exit(1)
			}
		}
		writeResult(resultPath, `{"outcome":"done","comment":"fresh session"}`)
	case "bigresult":
		writeResult(resultPath, `{"outcome":"done","comment":"`+strings.Repeat("a", 2<<20)+`"}`)
	case "hang":
		time.Sleep(time.Hour)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Hour)
	case "result_hang":
		commit(cwd)
		writeResult(resultPath, `{"outcome":"done","comment":"written, then idle"}`)
		time.Sleep(time.Hour)
	case "usage":
		fmt.Println("Claude usage limit reached. Your limit will reset at 3pm (UTC).")
		time.Sleep(time.Hour)
	case "usage_chatty":
		// The limit line is old news: the agent keeps printing and never goes quiet.
		fmt.Println("Claude usage limit reached. Your limit will reset at 3pm (UTC).")
		for {
			fmt.Println("still working")
			time.Sleep(50 * time.Millisecond)
		}
	case "big":
		for i := range 5000 {
			fmt.Printf("line %06d %s\n", i, strings.Repeat("x", 50))
		}
		for {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Println("gate open")
		writeResult(resultPath, `{"outcome":"done","comment":"big"}`)
	default:
		fmt.Println("unknown mode")
		os.Exit(4)
	}
}

func commit(dir string) {
	cmd := exec.Command("git", "commit", "--quiet", "--allow-empty", "-m", "feat: work of the fake agent")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Printf("commit failed: %v %s\n", err, out)
	}
}

func writeResult(path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		fmt.Println("cannot write the result:", err)
		os.Exit(5)
	}
}

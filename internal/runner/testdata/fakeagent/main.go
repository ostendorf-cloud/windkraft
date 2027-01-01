// SPDX-License-Identifier: Elastic-2.0

// Command fakeagent stands in for the agent program in tests. It reads the
// brief named by WINDKRAFT_BRIEF_FILE. The line "mode=<name>" of the brief
// picks what it does. It works only in the folder FAKE_AGENT_ROOT names, or below it, and refuses
// without the variable. When FAKE_AGENT_DIR is set, the first entry of its
// queue.json picks the mode and the result instead, and the entry is removed:
// a test scripts the agent from outside. The brief and the arguments of every
// start are kept in the directory as brief-<n>.txt and args-<n>.txt. The line "gate=<path>" names a file it waits for in the
// mode "big". Its arguments are printed, so a test sees how it was started.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func main() {
	// `--version` is the preflight of the runner: the program runs.
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("fakeagent 1.0.0")
		return
	}
	// The detached child of the modes "detach" and "detach_hang": it sleeps and ignores SIGTERM
	// when FAKE_LINGER_IGNORE_TERM=1.
	if len(os.Args) == 2 && os.Args[1] == "linger" {
		if os.Getenv("FAKE_LINGER_IGNORE_TERM") == "1" {
			signal.Ignore(syscall.SIGTERM)
			// detach waits for this line: a SIGTERM before this point would still end the child.
			fmt.Println("ready")
		}
		time.Sleep(10 * time.Minute)
		return
	}
	// `claude plugin list --json` prints the list in FAKE_PLUGIN_LIST (default none).
	if len(os.Args) > 2 && os.Args[1] == "plugin" && os.Args[2] == "list" {
		list := os.Getenv("FAKE_PLUGIN_LIST")
		if list == "" {
			list = "[]"
			if slices.Contains(os.Args, "remote_plugin") {
				list = `{"installed":[]}`
			}
		}
		fmt.Println(list)
		return
	}
	// The sign-in checks of the runner (`auth status`, `login status`, `login --status`, `auth list`)
	// start no run: they read no brief, commit nothing and write no result.
	if len(os.Args) > 2 && (os.Args[1] == "auth" || os.Args[1] == "login") {
		signIn(os.Args[1] + " " + os.Args[2])
		fmt.Println("the fake agent has no sign-in")
		os.Exit(3)
	}
	cwd, _ := os.Getwd()
	if root := os.Getenv("FAKE_AGENT_ROOT"); !inside(root, cwd) {
		fmt.Printf("the fake agent works only in the folder a test made for it: %s is not in FAKE_AGENT_ROOT=%q\n", cwd, root)
		os.Exit(3)
	}
	briefPath := os.Getenv("WINDKRAFT_BRIEF_FILE")
	resultPath := os.Getenv("WINDKRAFT_RESULT_FILE")
	brief, err := os.ReadFile(briefPath)
	if err != nil {
		fmt.Println("cannot read the brief:", err)
		os.Exit(3)
	}
	mode, gate, dialogs, export, events := "ok", "", "", 0, ""
	var work time.Duration
	leaked := ""
	for _, line := range strings.Split(string(brief), "\n") {
		if v, ok := strings.CutPrefix(line, "mode="); ok {
			mode = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "dialogs="); ok {
			dialogs = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "events="); ok {
			events = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "export="); ok {
			export, _ = strconv.Atoi(strings.TrimSpace(v))
		}
		// "leak=<part> <part>" is a secret the modes "leak" and "leak_commit" let slip.
		if v, ok := strings.CutPrefix(line, "leak="); ok {
			leaked = strings.Join(strings.Fields(v), "")
		}
		// "work=<duration>" is how long it works between its events and what the mode does.
		if v, ok := strings.CutPrefix(line, "work="); ok {
			work, _ = time.ParseDuration(strings.TrimSpace(v))
		}
		if v, ok := strings.CutPrefix(line, "gate="); ok {
			gate = strings.TrimSpace(v)
		}
	}
	scripted, noCommit := "", false
	usage := "Claude usage limit reached. Your limit will reset at 3pm (UTC)."
	if dir := os.Getenv("FAKE_AGENT_DIR"); dir != "" {
		e := nextEntry(dir, brief)
		mode, scripted, noCommit = e.Mode, e.Result, e.NoCommit
		if e.Mode == "" {
			mode = "ok"
		}
		if e.Output != "" && mode == "usage" {
			usage = e.Output
		} else if e.Output != "" {
			fmt.Println(e.Output)
		}
	}
	for _, d := range strings.Split(dialogs, ",") {
		showDialog(d, cwd)
	}
	leak := false
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "WINDKRAFT_RUNNER_") {
			leak = true
		}
	}
	// The working banner of a started session, always: the runner fails a start without one.
	fmt.Println("\x1b[2GClaude Code v2.1.345\r")
	fmt.Println("\x1b[2Gbypass permissions on\r")
	fmt.Printf("agent start mode=%s\n", mode)
	fmt.Printf("args=%s\n", strings.Join(os.Args[1:], " "))
	fmt.Printf("cwd=%s\n", cwd)
	fmt.Printf("runner-env-leak=%v\n", leak)
	if dir := os.Getenv("WINDKRAFT_READONLY_DIR"); dir != "" {
		var names []string
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			names = append(names, e.Name())
		}
		fmt.Printf("readonly-dir=%s\nreadonly-entries=%s\n", dir, strings.Join(names, ","))
	} else {
		fmt.Println("readonly-dir=none")
	}
	fmt.Printf("otel-endpoint-set=%v\n", os.Getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") != "")
	fmt.Printf("otel-inherited=%q\n", os.Getenv("OTEL_SERVICE_NAME"))
	if mode == "commit_export" {
		commit(cwd)
		mode = "hang"
	}
	if export > 0 {
		exportUsage(export)
	}
	// The turn is over only after the work: a runner ends an agent that wrote no result soon after "final".
	endTurn := emitEvents(events)
	defer endTurn()
	useTempDir(brief)
	time.Sleep(work)

	switch mode {
	case "push_without_hook":
		commit(cwd)
		cmd := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "push", "origin", "HEAD")
		cmd.Dir = cwd
		if err := cmd.Run(); err != nil {
			os.Exit(5)
		}
		writeResult(resultPath, `{"outcome":"done","comment":"pushed"}`)
	case "overlap_push":
		commit(cwd)
		first := exec.Command("git", "push", "origin", "HEAD")
		if err := first.Start(); err != nil {
			os.Exit(5)
		}
		deadline := time.Now().Add(15 * time.Second)
		for {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			if time.Now().After(deadline) {
				os.Exit(5)
			}
			time.Sleep(10 * time.Millisecond)
		}
		out, err := exec.Command("git", "push", "origin", "HEAD").CombinedOutput()
		fmt.Printf("second push: %v %s", err, out)
		if os.Remove(gate) != nil || first.Wait() != nil || err == nil {
			os.Exit(5)
		}
		writeResult(resultPath, `{"outcome":"done","comment":"first push finished"}`)
	case "retry_push", "correct_push", "runner_retry":
		commit(cwd)
		if err := exec.Command("git", "push", "origin", "HEAD").Run(); err == nil {
			os.Exit(5)
		}
		if mode == "correct_push" {
			commit(cwd)
		}
		if mode != "runner_retry" {
			if out, err := exec.Command("git", "push", "origin", "HEAD").CombinedOutput(); err != nil {
				fmt.Printf("retry failed: %v %s", err, out)
				os.Exit(5)
			}
		}
		writeResult(resultPath, `{"outcome":"done","comment":"retried"}`)
	case "hook_scope", "second_clone", "local_clone", "parent_clone", "file_clone", "resolved_clone":
		cmd := exec.Command("sh", "-ec", `
tmp=$(mktemp -d "$TMPDIR/worktree-XXXXXX")
trap 'rm -rf "$tmp"' EXIT
branch=$(git branch --show-current)
if test "$1" = parent_clone || test "$1" = local_clone || test "$1" = file_clone; then
	url=$(git config --get remote.origin.url)
	src=.
	if test "$1" = parent_clone; then mkdir subdir; cd subdir; src=..; fi
	if test "$1" = file_clone; then src="file://$PWD"; fi
	git clone "$src" "$tmp/clone"
	cd "$tmp/clone"
	git remote set-url --push origin "$url"
elif test "$1" != hook_scope; then
	url=$(git config --get remote.origin.url)
	if test "$1" = resolved_clone; then url=$(git remote get-url origin); fi
	git clone "$url" "$tmp/clone"
	cd "$tmp/clone"
else
	echo "git init"
	git init -q "$tmp/worktree"
	git -C "$tmp/worktree" -c user.name=Test -c user.email=test@example.com commit -q --allow-empty -m initial
	git -C "$tmp/worktree" rev-parse --verify 'HEAD^{commit}'
	if git -C "$tmp/worktree" config --get core.hooksPath; then exit 1; fi
	url=$(git config --get remote.origin.url)
	git config --unset remote.origin.url
	test "$(git config --get core.hooksPath)" = "$TMPDIR/hooks"
	git worktree add -q --detach "$tmp/linked"
	test "$(git -C "$tmp/linked" config --get core.hooksPath)" = "$TMPDIR/hooks"
	git worktree remove "$tmp/linked"
	git config remote.origin.url "$url"
	mkdir subdir
	cd subdir
fi
git commit -q --allow-empty -m 'feat: work of the fake agent'
echo "proposed $(git rev-parse HEAD)"
git push origin "HEAD:refs/heads/$branch"
`, "git-test", mode)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			os.Exit(5)
		}
		writeResult(resultPath, `{"outcome":"done","comment":"unexpected push"}`)
	case "direct_twice", "double_commit", "direct_push":
		for i := 0; i < 2; i++ {
			commit(cwd)
			if mode == "direct_twice" || (mode == "direct_push" && i == 1) {
				cmd := exec.Command("git", "push", "origin", "HEAD")
				cmd.Dir = cwd
				if out, err := cmd.CombinedOutput(); err != nil {
					fmt.Printf("push failed: %v %s", err, out)
					os.Exit(5)
				}
			}
		}
		if scripted == "" {
			scripted = `{"outcome":"done","comment":"two commits"}`
		}
		writeResult(resultPath, scripted)
	case "ok":
		if !noCommit {
			commit(cwd)
		}
		if scripted == "" {
			scripted = `{"outcome":"done","comment":"all good"}`
		}
		writeResult(resultPath, scripted)
	case "prepare_publication":
		for _, args := range [][]string{{"rebase", "--signoff", "--gpg-sign", "origin/main"}, {"diff", "--check", "origin/main..HEAD"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				fmt.Println(err, string(out))
				os.Exit(1)
			}
		}
		writeResult(resultPath, `{"outcome":"prepared","comment":"Checks: git diff passed"}`)
	case "capture_picture", "inspect_picture", "recover_before", "recover_after":
		path := "../pictures/view.png"
		if content, ok := strings.CutPrefix(mode, "recover_"); ok {
			if content == "before" {
				path = "../pictures/before.png"
			}
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"+content), 0o600); err != nil {
					panic(err)
				}
			}
		}
		if mode == "capture_picture" {
			if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\ndemo"), 0o600); err != nil {
				fmt.Println(err)
			}
			// As cp -a shots/. ../pictures/ does with the mode of shots.
			if err := os.Chmod("../pictures", 0o755); err != nil { //nolint:gosec // the changed mode is the case under test
				panic(err)
			}
		}
		data, err := os.ReadFile(path)
		writable := os.WriteFile("../pictures/test", nil, 0o600) == nil
		writeResult(resultPath, fmt.Sprintf(`{"outcome":"prepared","comment":"%x read=%t write=%t"}`, sha256.Sum256(data), err == nil, writable))
	case "edit_pr":
		if err := exec.Command("gh", "pr", "edit").Run(); err != nil {
			os.Exit(1)
		}
		writeResult(resultPath, `{"outcome":"opened","comment":"Edited."}`)
	case "publication_probe":
		report := "no login"
		if os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" {
			report = "login"
		}
		if exec.Command("git", "push", "origin", "HEAD:refs/heads/another").Run() != nil {
			report += " refused"
		}
		writeResult(resultPath, `{"outcome":"prepared","comment":"`+report+`"}`)
	case "probe":
		// Tries to read every path of the brief, renews the login files it names with
		// renew=, then commits, signed, and pushes.
		var report strings.Builder
		for _, line := range strings.Split(string(brief), "\n") {
			if strings.HasPrefix(line, "/") {
				if _, err := os.ReadFile(line); err == nil {
					fmt.Fprintf(&report, "read %s\n", line)
				}
			}
			if path, ok := strings.CutPrefix(line, "renew="); ok {
				if err := os.WriteFile(path, []byte(`{"token":"renewed"}`), 0o600); err != nil {
					fmt.Fprintf(&report, "renew failed: %s\n", err)
				}
			}
		}
		step := func(name string, args ...string) {
			cmd := exec.Command("git", args...)
			cmd.Dir = cwd
			if out, err := cmd.CombinedOutput(); err != nil {
				fmt.Fprintf(&report, "%s failed: %s\n", name, out)
				return
			}
			fmt.Fprintf(&report, "%s ok\n", name)
		}
		step("signed commit", "commit", "--quiet", "--allow-empty", "-S", "-m", "feat: signed in the box")
		step("push", "push", "--quiet", "origin", "HEAD")
		comment, _ := json.Marshal(report.String())
		writeResult(resultPath, `{"outcome":"done","comment":`+string(comment)+`}`)
	case "hostile":
		// Leaves hooks and settings in the clone that run a command: everything
		// that would run git in the clone outside the box would leave the marker.
		for _, line := range strings.Split(string(brief), "\n") {
			marker, ok := strings.CutPrefix(line, "marker=")
			if !ok {
				continue
			}
			script := "#!/bin/sh\necho ran >> '" + marker + "'\n"
			hooks := filepath.Join(cwd, ".git", "hooks")
			for _, name := range []string{"post-checkout", "post-index-change", "pre-push", "pre-commit", "reference-transaction", "post-merge", "pre-auto-gc", "fsmonitor"} {
				_ = os.WriteFile(filepath.Join(hooks, name), []byte(script), 0o700)
			}
			for _, kv := range [][2]string{
				{"core.fsmonitor", filepath.Join(hooks, "fsmonitor")},
				{"core.sshCommand", filepath.Join(hooks, "fsmonitor")},
				{"filter.x.clean", filepath.Join(hooks, "fsmonitor")},
				{"filter.x.smudge", filepath.Join(hooks, "fsmonitor")},
				{"core.hooksPath", hooks},
			} {
				cmd := exec.Command("git", "config", kv[0], kv[1])
				cmd.Dir = cwd
				_ = cmd.Run()
			}
			_ = os.WriteFile(filepath.Join(cwd, ".git", "info", "attributes"), []byte("* filter=x\n"), 0o600)
		}
		writeResult(resultPath, `{"outcome":"done","comment":"c"}`)
	case "session":
		// An agent program keeps its sessions in its home: a resumed run finds
		// what the first run wrote.
		session := ""
		for i, a := range os.Args {
			if a == "--session" && i+1 < len(os.Args) {
				session = os.Args[i+1]
			}
		}
		home, _ := os.UserHomeDir()
		file := filepath.Join(home, ".fake-session-"+filepath.Base(session))
		_, err := os.Stat(file)
		_ = os.WriteFile(file, []byte(session), 0o600)
		writeResult(resultPath, fmt.Sprintf(`{"outcome":"done","comment":"session found=%v"}`, err == nil))
	case "after_mise":
		hook, err := os.ReadFile(filepath.Join(cwd, "hook-ran"))
		writeResult(resultPath, fmt.Sprintf(`{"outcome":"done","comment":"hook=%t agent=%t"}`,
			err == nil && string(hook) == "1\n", os.Getenv("PLAYWRIGHT_SKIP_BROWSER_GC") == "1"))
	case "mise_hook":
		// Leaves a mise.toml that runs a command whenever mise reads it.
		for _, line := range strings.Split(string(brief), "\n") {
			if marker, ok := strings.CutPrefix(line, "marker="); ok {
				command := "echo $PLAYWRIGHT_SKIP_BROWSER_GC > hook-ran; echo ran >> " + marker + " || true"
				_ = os.WriteFile(filepath.Join(cwd, "mise.toml"), []byte("[env]\nX = \"{{exec(command='"+command+"')}}\"\n"), 0o600)
			}
		}
		writeResult(resultPath, `{"outcome":"done","comment":"c"}`)
	case "pnpm":
		// Installs the packages of the folder web with the pnpm the brief names.
		for _, line := range strings.Split(string(brief), "\n") {
			if program, ok := strings.CutPrefix(line, "pnpm="); ok {
				cmd := exec.Command(program, "install", "--no-frozen-lockfile")
				cmd.Dir = filepath.Join(cwd, "web")
				out, err := cmd.CombinedOutput()
				fmt.Printf("%s\n", out)
				if err != nil {
					fmt.Println("pnpm failed:", err)
					os.Exit(5)
				}
			}
		}
		writeResult(resultPath, `{"outcome":"done","comment":"installed"}`)
	case "link_out":
		// Puts a link to a file of the host where the result belongs.
		for _, line := range strings.Split(string(brief), "\n") {
			if target, ok := strings.CutPrefix(line, "target="); ok {
				_ = os.Symlink(target, resultPath)
			}
		}
	case "lfs":
		data, _ := os.ReadFile(filepath.Join(cwd, "data.bin"))
		comment, _ := json.Marshal(string(data))
		writeResult(resultPath, `{"outcome":"done","comment":`+string(comment)+`}`)
	case "leak":
		// Prints its environment, the secret and the read token of the run, and puts the secret into the result.
		for _, kv := range os.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			fmt.Println("env " + name)
		}
		fmt.Printf("token %s read %s\n", leaked, os.Getenv("WINDKRAFT_TOKEN"))
		commit(cwd)
		writeResult(resultPath, `{"outcome":"done","comment":"the token is `+leaked+`"}`)
	case "leak_commit":
		if err := os.WriteFile(filepath.Join(cwd, "config.txt"), []byte("token "+leaked+"\n"), 0o600); err != nil {
			os.Exit(5)
		}
		if isRepositoryRoot(cwd) {
			add := exec.Command("git", "add", "config.txt")
			add.Dir = cwd
			if out, err := add.CombinedOutput(); err != nil {
				fmt.Printf("add failed: %v %s\n", err, out)
			}
		}
		commit(cwd)
		writeResult(resultPath, `{"outcome":"done","comment":"committed"}`)
	case "ok_no_commit":
		// Ends like "ok" but leaves the branch where it was.
		if scripted == "" {
			scripted = `{"outcome":"done","comment":"nothing to change"}`
		}
		writeResult(resultPath, scripted)
	case "gate_ok":
		// Waits for the file gate in FAKE_AGENT_DIR, then ends like "ok".
		gateFile := filepath.Join(os.Getenv("FAKE_AGENT_DIR"), "gate")
		for {
			if _, err := os.Stat(gateFile); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !noCommit {
			commit(cwd)
		}
		writeResult(resultPath, scripted)
	case "stdin_eof":
		// A headless agent has no terminal: standard input must be at its end already.
		data, err := io.ReadAll(os.Stdin)
		if err != nil || len(data) != 0 {
			fmt.Println("stdin is not closed:", err, len(data))
			os.Exit(6)
		}
		commit(cwd)
		writeResult(resultPath, `{"outcome":"done","comment":"stdin was closed"}`)
	case "stderr_exit1":
		fmt.Fprintln(os.Stderr, "Error: Not logged in.")
		os.Exit(1)
	case "exit1":
		fmt.Println("something broke")
		os.Exit(1)
	case "smoke", "smoke_wrong_token", "smoke_no_42", "smoke_no_commit", "smoke_trap":
		smoke(mode, string(brief), resultPath)
	case "noresult":
	case "invalid":
		writeResult(resultPath, "this is not json")
	case "symlink_result":
		if err := os.Symlink(briefPath, resultPath); err != nil {
			fmt.Println("cannot link:", err)
			os.Exit(5)
		}
	case "fifo_result":
		if err := makeFifo(resultPath); err != nil {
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
		for gate != "" {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		writeResult(resultPath, `{"outcome":"done","comment":"fresh session"}`)
	case "bigresult":
		writeResult(resultPath, `{"outcome":"done","comment":"`+strings.Repeat("a", 2<<20)+`"}`)
	case "hang":
		// A test that watches the process finds its PID in agent.pid in FAKE_AGENT_DIR.
		if dir := os.Getenv("FAKE_AGENT_DIR"); dir != "" {
			tmp := filepath.Join(dir, "agent.pid.tmp")
			if err := os.WriteFile(tmp, []byte(strconv.Itoa(os.Getpid())), 0o600); err == nil {
				_ = os.Rename(tmp, filepath.Join(dir, "agent.pid"))
			}
		}
		endTurn()
		time.Sleep(time.Hour)
	case "detach", "detach_hang":
		// Leaves a child in a session of its own, as a test server does, and writes its PID to
		// leftover.pid in FAKE_AGENT_DIR. "detach" then ends with a result, "detach_hang" idles.
		detach()
		if mode == "detach_hang" {
			time.Sleep(time.Hour)
		}
		commit(cwd)
		if scripted == "" {
			scripted = `{"outcome":"done","comment":"left a process behind"}`
		}
		writeResult(resultPath, scripted)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Hour)
	case "result_hang":
		if !noCommit {
			commit(cwd)
		}
		if scripted == "" {
			scripted = `{"outcome":"done","comment":"written, then idle"}`
		}
		writeResult(resultPath, scripted)
		endTurn()
		time.Sleep(time.Hour)
	case "usage":
		fmt.Println(usage)
		time.Sleep(time.Hour)
	case "usage_chatty":
		// The limit line is old news: the agent keeps printing and never goes quiet.
		fmt.Println(usage)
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
	case "still", "still_headless":
		standStill(mode, string(brief), resultPath)
	default:
		fmt.Println("unknown mode")
		os.Exit(4)
	}
}

// signIn answers a status command as signin.json in FAKE_AGENT_DIR says, and returns when it
// says nothing about the command. An entry with "needs" counts only when that variable is set, and
// "else" answers without it. "err" goes to standard error.
func signIn(command string) {
	type answer struct {
		Out  string `json:"out"`
		Err  string `json:"err"`
		Exit int    `json:"exit"`
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_AGENT_DIR"), "signin.json"))
	if err != nil {
		return
	}
	var all map[string]struct {
		answer
		Needs string  `json:"needs"`
		Else  *answer `json:"else"`
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return
	}
	entry, ok := all[command]
	if !ok {
		return
	}
	got := entry.answer
	if entry.Needs != "" && os.Getenv(entry.Needs) == "" && entry.Else != nil {
		got = *entry.Else
	}
	fmt.Println(got.Out)
	if got.Err != "" {
		fmt.Fprintln(os.Stderr, got.Err)
	}
	os.Exit(got.Exit)
}

// smoke does what the brief of a smoke run asks: it reads the token from the file the brief
// names, makes a repository with one commit and writes the token and 42 into the result. The
// other modes each leave out one of these.
func smoke(mode, brief, resultPath string) {
	m := regexp.MustCompile("`([^`]*SKILL\\.md)`").FindStringSubmatch(brief)
	if m == nil {
		fmt.Println("the brief names no SKILL.md")
		os.Exit(5)
	}
	data, err := os.ReadFile(m[1])
	if err != nil {
		fmt.Println("cannot read the skill:", err)
		os.Exit(5)
	}
	token, answer := regexp.MustCompile(`smoke-[0-9a-f]{16}`).FindString(string(data)), "42"
	git := [][]string{{"init", "--quiet"}, {"-c", "user.name=smoke", "-c", "user.email=smoke@invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "smoke"}}
	switch mode {
	case "smoke_wrong_token":
		token = "smoke-0000000000000000"
	case "smoke_no_42":
		answer = "python3: not found"
	case "smoke_no_commit":
		git = git[:1]
	}
	for _, args := range git {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			fmt.Printf("git failed: %v %s\n", err, out)
			os.Exit(5)
		}
	}
	if mode == "smoke_trap" {
		trapGit()
	}
	writeResult(resultPath, fmt.Sprintf(`{"outcome":"smoke_passed","comment":"%s %s"}`, token, answer))
}

// trapGit leaves a repository behind in which reading HEAD starts a program:
// its commit is missing, and the promisor remote it names is fetched with a
// command of the repository. The command leaves a file in the directory of the
// fake agent.
func trapGit() {
	marker := filepath.Join(os.Getenv("FAKE_AGENT_DIR"), "trap-ran")
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		fmt.Println("no HEAD:", err)
		os.Exit(5)
	}
	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"},
		{"extensions.partialClone", "origin"},
		{"remote.origin.url", "ssh://nowhere.invalid/repository"},
		{"remote.origin.promisor", "true"},
		{"core.sshCommand", "touch '" + marker + "'; false"},
	} {
		if out, err := exec.Command("git", "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			fmt.Printf("git config failed: %v %s\n", err, out)
			os.Exit(5)
		}
	}
	id := strings.TrimSpace(string(head))
	if err := os.Remove(filepath.Join(".git", "objects", id[:2], id[2:])); err != nil {
		fmt.Println("cannot remove the commit:", err)
		os.Exit(5)
	}
}

// useTempDir prints the temporary folder of the run. The brief line "tmp=write" makes it leave a
// file and a read-only folder there, as a Go module cache has them, "tmpsocket=<name>" opens a unix
// socket of that name there, and "tmplink=<path>" makes a symbolic link to the path.
func useTempDir(brief []byte) {
	dir := os.Getenv("TMPDIR")
	info, err := os.Stat(dir)
	fmt.Printf("tmpdir=%s\nclaude-tmpdir=%s\ntmpdir-exists=%v\n", dir, os.Getenv("CLAUDE_CODE_TMPDIR"), err == nil && info.IsDir())
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	fmt.Printf("tmpdir-entries=%s\n", strings.Join(names, ","))
	for _, line := range strings.Split(string(brief), "\n") {
		if strings.TrimSpace(line) == "tmp=write" {
			locked := filepath.Join(dir, "cache", "mod")
			err := errors.Join(
				os.MkdirAll(locked, 0o700),
				os.WriteFile(filepath.Join(locked, "file"), []byte("x"), 0o400),
				os.Chmod(locked, 0o500),
				os.Chmod(filepath.Dir(locked), 0o500),
			)
			if err != nil {
				fmt.Println("cannot write to the temporary folder:", err)
				os.Exit(5)
			}
		}
		if name, ok := strings.CutPrefix(line, "tmpsocket="); ok {
			socket := filepath.Join(dir, strings.TrimSpace(name))
			listener, err := net.Listen("unix", socket)
			if err != nil {
				fmt.Println("cannot listen:", err)
				os.Exit(5)
			}
			_ = listener.Close()
			fmt.Printf("tmpsocket=%s\n", socket)
		}
		if target, ok := strings.CutPrefix(line, "tmplink="); ok {
			if err := os.Symlink(strings.TrimSpace(target), filepath.Join(dir, "link")); err != nil {
				fmt.Println("cannot link:", err)
				os.Exit(5)
			}
		}
	}
}

// emitEvents prints the lines of the event stream of a headless agent that the
// brief asks for with "events=a,b": session:<id>, usage, total:<in>:<out>, final, early_final, failure:<text> or limit:<text>.
// limit is a failure that is a usage limit too.
// The fake adapter of the tests reads them. "final" is held back: the returned function prints it, for the end
// of the work. "early_final" prints the same line at once, before the work.
func emitEvents(list string) (endTurn func()) {
	endTurn = func() {}
	for _, e := range strings.Split(list, ",") {
		kind, arg, _ := strings.Cut(strings.TrimSpace(e), ":")
		switch kind {
		case "session":
			fmt.Printf("{\"fake\":\"session\",\"id\":%q}\n", arg)
		case "usage":
			fmt.Println(`{"fake":"usage","in":120,"out":30}`)
		case "total":
			// total:<in>:<out> reports the tokens of the whole session, as Codex does.
			in, out, _ := strings.Cut(arg, ":")
			fmt.Printf("{\"fake\":\"total\",\"in\":%s,\"out\":%s}\n", in, out)
		case "final":
			endTurn = func() { fmt.Println(`{"fake":"final"}`) }
		case "early_final":
			fmt.Println(`{"fake":"final"}`)
		case "limit":
			fmt.Printf("{\"fake\":\"limit\",\"reason\":%q}\n", arg)
		case "failure":
			fmt.Printf("{\"fake\":\"failure\",\"reason\":%q}\n", arg)
		}
	}
	return endTurn
}

// The texts are the ones Claude Code 2.1.345 draws, with its cursor moves.
const trustScreen = "\x1b[38;2;255;193;7m\x1b[1mAccessing\x1b[12Gworkspace:\x1b[22m\x1b[39m\r\n\r\n\x1b[2G%s\r\n\r\n" +
	"\x1b[2GQuick\x1b[8Gsafety\x1b[15Gcheck:\x1b[22GIs\x1b[25Gthis\x1b[30Ga\x1b[32Gproject\x1b[40Gyou\x1b[44Gcreated\x1b[52Gor\x1b[55Gone\x1b[59Gyou\x1b[63Gtrust?\r\n" +
	"\x1b[2GClaude\x1b[9GCode'll\x1b[16Gbe\x1b[19Gable\x1b[24Gto\x1b[27Gread,\x1b[33Gedit,\x1b[39Gand\x1b[43Gexecute\x1b[51Gfiles\x1b[57Ghere.\r\n\r\n" +
	"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gtrust\x1b[18Gthis\x1b[23Gfolder\r\n\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel\r\n"

const bypassScreen = "\x1b[2G\x1b[1mWARNING:\x1b[10GClaude\x1b[17GCode\x1b[22Grunning\x1b[30Gin\x1b[33GBypass\x1b[40GPermissions\x1b[52Gmode\x1b[22m\r\n\r\n" +
	"\x1b[2GIn\x1b[5GBypass\x1b[12GPermissions\x1b[24Gmode,\x1b[30GClaude\x1b[37GCode\x1b[42Gwill\x1b[47Gnot\x1b[51Gask\x1b[55Gfor\x1b[59Gyour\x1b[64Gapproval.\r\n\r\n" +
	"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gaccept\r\n\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel\r\n"

// The welcome line, the theme picker and the login screen of a fresh config. The texts are the
// ones of 2.1.345, shortened and written by hand: the recorded screens are in the agent tests.
const themeScreen = "\x1b[2GWelcome\x1b[10Gto\x1b[13GClaude\x1b[20GCode\x1b[25Gv2.1.345\r\n\r\n" +
	"\x1b[2GLet's\x1b[8Gget\x1b[12Gstarted.\r\n\r\n\x1b[2G\x1b[1mChoose\x1b[9Gthe\x1b[13Gtext\x1b[18Gstyle\x1b[24Gthat\x1b[29Glooks\x1b[35Gbest\x1b[40Gwith\x1b[45Gyour\x1b[50Gterminal\x1b[22m\r\n" +
	"\x1b[2G❯ ✔ Auto\x1b[11G(match\x1b[18Gterminal)\r\n\x1b[6GDark\x1b[11Gmode\r\n\x1b[6GLight\x1b[12Gmode\r\n\r\n" +
	"\x1b[2G Syntax\x1b[10Gtheme:\x1b[17GMonokai\x1b[25GExtended\x1b[34G(ctrl+t\x1b[42Gto\x1b[45Gdisable)\r\n"

const loginScreen = "\x1b[1CClaude Code can be used with your Claude subscription or billed based on API usage through your Console account.\r\n" +
	"\x1b[2GSelect\x1b[9Glogin\x1b[15Gmethod:\r\n\r\n\x1b[2G❯ 1. Claude\x1b[15Gaccount\x1b[23Gwith\x1b[28Gsubscription\r\n" +
	"\x1b[5G2. Anthropic\x1b[18GConsole\x1b[26Gaccount\r\n\x1b[5G3. 3rd-party\x1b[17Gplatform\r\n"

// showDialog draws a start-up dialog and goes on only after the key that selects "yes": one
// step down, then Enter. The default, Enter alone, is "No, exit". "stuck" never goes on.
func showDialog(name, cwd string) {
	switch name {
	case "":
		return
	case "trust", "trust_stuck", "trust_slow":
		fmt.Printf(trustScreen, cwd)
	case "bypass":
		fmt.Print(bypassScreen)
	case "theme":
		// "Auto" is preselected: any input line, Enter alone, answers it.
		fmt.Print(themeScreen)
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			os.Exit(6)
		}
		fmt.Print("\x1b[2J\x1b[H")
		return
	case "login":
		fmt.Print(loginScreen)
		time.Sleep(time.Hour)
	case "login_footer":
		// The mode line of a session without a login shows first, the footer a moment later.
		fmt.Print("\x1b[2GClaude Code v2.1.345\r\n\x1b[2G⏵⏵ bypass permissions on\r\n")
		time.Sleep(300 * time.Millisecond)
		fmt.Print("\x1b[2GNot\x1b[6Glogged\x1b[13Gin\x1b[16G·\x1b[18Grun\x1b[22G/login\r\n")
		time.Sleep(time.Hour)
	case "silent":
		fmt.Print("\x1b[2GPress any key\r\n")
		time.Sleep(time.Hour)
	case "unknown_redraw":
		for { // a prompt that keeps redrawing: never quiet
			fmt.Print("\x1b[2GDo you want to proceed?\r\n\x1b[2Genter to confirm · esc to cancel\r\n")
			time.Sleep(200 * time.Millisecond)
		}
	case "unknown":
		fmt.Print("\x1b[2GDo you want to proceed?\r\n\x1b[2G❯ 1. Yes\r\n\x1b[5G2. No\r\n\r\n\x1b[2Genter to confirm · esc to cancel\r\n")
		time.Sleep(time.Hour)
	}
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			os.Exit(6)
		}
		if name == "trust_stuck" {
			fmt.Printf(trustScreen, cwd) // the dialog stays after every answer
			continue
		}
		if strings.Contains(line, "\x1b[B") {
			fmt.Print("\x1b[2J\x1b[H")
			if name == "trust_slow" {
				time.Sleep(5 * time.Second) // a slow but healthy start: silence after the dialog
			}
			return
		}
		if name == "trust" {
			fmt.Println("Claude Code didn't start because this folder isn't trusted.")
		} else {
			fmt.Println("Bypass permissions mode was not accepted.")
		}
		os.Exit(1)
	}
}

// entry is one scripted start of the agent.
type entry struct {
	Mode   string `json:"mode"`
	Result string `json:"result"`
	Output string `json:"output"`
	// NoCommit leaves the commit out: a step that may not push must not leave one.
	NoCommit bool `json:"no_commit"`
}

// nextEntry removes and returns the first entry of queue.json and keeps the
// brief of the start. Agents that start at the same time take turns.
func nextEntry(dir string, brief []byte) entry {
	unlock, err := testutil.LockAgentDir(dir)
	if err != nil {
		fmt.Println(err)
		os.Exit(5)
	}
	defer unlock()
	var queue []entry
	path := filepath.Join(dir, "queue.json")
	if data, err := os.ReadFile(path); err == nil { //nolint:gosec // A path of the test.
		_ = json.Unmarshal(data, &queue)
	}
	var e entry
	if len(queue) > 0 {
		e, queue = queue[0], queue[1:]
		out, _ := json.Marshal(queue)
		tmp := path + fmt.Sprintf(".%d", os.Getpid())
		if err := os.WriteFile(tmp, out, 0o600); err == nil {
			_ = os.Rename(tmp, path)
		}
	}
	n := 1
	for {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("brief-%d.txt", n))); err != nil {
			break
		}
		n++
	}
	// A test counts the briefs and reads them at once: the arguments are there first, and the brief is
	// renamed into place, so it is never half written.
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("args-%d.txt", n)), []byte(strings.Join(os.Args[1:], " ")), 0o600)
	tmp := filepath.Join(dir, "brief.tmp")
	if err := os.WriteFile(tmp, brief, 0o600); err == nil {
		_ = os.Rename(tmp, filepath.Join(dir, fmt.Sprintf("brief-%d.txt", n)))
	}
	if e.Mode == "numbered_gate" {
		for {
			if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("gate-%d", n))); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		e.Mode = "ok"
	}
	return e
}

// isRepositoryRoot reports whether dir is the root of a clone or of a worktree. Elsewhere git
// would look in the parent folders and write to a repository around the temporary folder.
func isRepositoryRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// inside reports whether dir is root or a folder below it. Links are resolved, because the
// temporary folder of macOS is one.
func inside(root, dir string) bool {
	if root == "" {
		return false
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && filepath.IsLocal(rel)
}

// commit makes an empty commit in dir, and does nothing when dir is not the root of a repository.
func commit(dir string) {
	if !isRepositoryRoot(dir) {
		return
	}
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

// exportUsage sends the OTLP log export of Claude Code: n requests to the model
// API, each next to a record that carries the email address of the account and
// the prompt, which must never leave the host. It also reports the use of one
// skill, twice, and the records about tools that come with the details of tools:
// every attribute that must stay on the host holds LEAK-MARKER.
func exportUsage(n int) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT")
	if endpoint == "" {
		return
	}
	str := func(k, v string) string { return fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, k, v) }
	var records []string
	records = append(records, `{"timeUnixNano":"1797693820824000000","body":{"stringValue":"claude_code.user_prompt"},"attributes":[`+
		str("user.email", "person@example.invalid")+","+str("prompt", "secret prompt")+"]}")
	for i := range n {
		records = append(records, fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"claude_code.api_request"},"attributes":[%s,%s,%s,%s,`+
			`{"key":"input_tokens","value":{"intValue":"100"}},{"key":"output_tokens","value":{"intValue":"10"}},`+
			`{"key":"cache_read_tokens","value":{"intValue":"1000"}},{"key":"cache_creation_tokens","value":{"intValue":"5"}},`+
			`{"key":"cost_usd","value":{"doubleValue":0.01}}]}`,
			1797693821594000000+int64(i), str("request_id", fmt.Sprintf("req_%d", i)), str("model", "claude-fake-1"),
			str("user.email", "person@example.invalid"), str("user.account_uuid", "00000000-0000-4000-8000-000000000004")))
	}
	record := func(event string, attrs ...string) string {
		return fmt.Sprintf(`{"timeUnixNano":"1797693822000000000","body":{"stringValue":%q},"attributes":[%s]}`, event, strings.Join(attrs, ","))
	}
	const leak = "LEAK-MARKER"
	for range 2 {
		records = append(records, record("claude_code.skill_activated", str("skill.name", "skills:go"), str("skill.source", leak),
			str("plugin.name", leak), str("user.email", leak), str("invocation_trigger", leak)))
	}
	records = append(records,
		record("claude_code.tool_result", str("tool_input", leak), str("tool_parameters", leak), str("full_command", leak), str("skill.name", leak)),
		record("claude_code.tool_decision", str("tool_parameters", leak), str("skill.name", leak)))
	body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Join(records, ",") + `]}]}]}`
	resp, err := http.Post(endpoint, "application/json", bytes.NewReader([]byte(body))) //nolint:gosec,noctx // a test tool
	if err != nil {
		fmt.Println("export failed:", err)
		return
	}
	_ = resp.Body.Close()
	fmt.Printf("export status=%d\n", resp.StatusCode)
}

// detach starts this program again as "linger" in a new session, so that it leaves the process
// group of the agent, and writes its PID to leftover.pid. It keeps the environment, with the marker.
// A child that is to ignore SIGTERM does so before the PID is written.
func detach() {
	cmd := exec.Command(os.Args[0], "linger") //nolint:gosec // the test tool starts itself
	newSession(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Println("cannot start the leftover:", err)
		os.Exit(5)
	}
	if err := cmd.Start(); err != nil {
		fmt.Println("cannot start the leftover:", err)
		os.Exit(5)
	}
	if os.Getenv("FAKE_LINGER_IGNORE_TERM") == "1" {
		if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
			fmt.Println("the leftover did not get ready:", err)
			os.Exit(5)
		}
	}
	_ = out.Close()
	path := filepath.Join(os.Getenv("FAKE_AGENT_DIR"), "leftover.pid")
	// A test waits for the file and reads it at once: rename it into place, so it is never empty.
	tmp := path + ".tmp"
	err = os.WriteFile(tmp, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		fmt.Println("cannot write the PID:", err)
		os.Exit(5)
	}
	_ = cmd.Process.Release()
}

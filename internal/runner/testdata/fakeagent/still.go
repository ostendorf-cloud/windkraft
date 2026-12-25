// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// standStill is an agent that waits for a command. In the mode "still" it runs in a terminal and
// writes the end of its turn to the file the argument --turn-file names, in the mode
// "still_headless" it prints the events of a headless agent. The brief says what it does:
//
//   - child=<shell line> is the command it starts and waits for. Its input stays open.
//   - turn=<json> replaces the input of the turn end, turn=none writes none, turn=link puts a link
//     to it where the file belongs.
//   - after=recover ends the command after the message and writes a result. after=again starts
//     another command after the first message and recovers after the second. Anything else
//     goes on waiting.
//   - finish=<duration> writes a result after that time, whatever happens.
func standStill(mode, brief, resultPath string) {
	values := map[string]string{}
	for _, line := range strings.Split(brief, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = value
		}
	}
	var child *exec.Cmd
	start := func(line string) {
		if line == "" {
			return
		}
		child = exec.Command("sh", "-c", line) //nolint:gosec // a line of the test
		if _, err := child.StdinPipe(); err != nil {
			fmt.Println("cannot start the command:", err)
			os.Exit(5)
		}
		if err := child.Start(); err != nil {
			fmt.Println("cannot start the command:", err)
			os.Exit(5)
		}
	}
	finish := func(comment string) {
		if child != nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
		writeResult(resultPath, `{"outcome":"done","comment":"`+comment+`"}`)
	}
	if after, err := time.ParseDuration(values["finish"]); err == nil {
		start(values["child"])
		if mode == "still" {
			writeTurn(values, values["child"], "c1")
		}
		time.Sleep(after)
		finish("finished")
		time.Sleep(time.Hour)
	}

	if mode == "still_headless" {
		for _, a := range os.Args {
			if a == "--message" && values["after"] == "recover" {
				fmt.Println(`{"fake":"total","in":180,"out":35}`)
				finish("resumed")
				return
			}
		}
		start(values["child"])
		if values["child"] != "" {
			fmt.Printf("{\"fake\":\"open\",\"id\":\"c1\",\"command\":%q}\n", values["child"])
		}
		time.Sleep(time.Hour)
	}

	start(values["child"])
	writeTurn(values, values["child"], "c1")
	in := bufio.NewReader(os.Stdin)
	messages := 0
	for {
		line, err := in.ReadString('\n')
		if err == io.EOF {
			return
		}
		if !strings.Contains(line, "nothing has happened") {
			continue
		}
		messages++
		fmt.Printf("agent got message %d\n", messages)
		switch {
		case values["after"] == "recover", values["after"] == "again" && messages == 2:
			finish(fmt.Sprintf("recovered after %d messages", messages))
		case values["after"] == "again":
			_ = child.Process.Kill()
			_ = child.Wait()
			start(values["child"])
			writeTurn(values, values["child"], "c2")
		}
	}
}

// writeTurn writes the input of the hook of a turn end as Claude Code gives it.
func writeTurn(values map[string]string, command, id string) {
	path := ""
	for i, a := range os.Args {
		if a == "--turn-file" && i+1 < len(os.Args) {
			path = os.Args[i+1]
		}
	}
	if path == "" || values["turn"] == "none" {
		return
	}
	tasks := []map[string]string{}
	if command != "" {
		tasks = append(tasks, map[string]string{"id": id, "type": "shell", "status": "running", "command": command})
	}
	data, err := json.Marshal(map[string]any{"hook_event_name": "Stop", "background_tasks": tasks, "session_crons": []string{}})
	if err != nil {
		os.Exit(5)
	}
	if v := values["turn"]; v != "" && v != "link" {
		data = []byte(v)
	}
	target := path
	if values["turn"] == "link" {
		target = path + ".elsewhere"
		if err := os.Symlink(target, path); err != nil {
			fmt.Println("cannot link:", err)
			os.Exit(5)
		}
	}
	if err := os.WriteFile(target+".new", data, 0o600); err == nil {
		err = os.Rename(target+".new", target)
		if err != nil {
			os.Exit(5)
		}
	}
	fmt.Println("agent ended its turn")
}

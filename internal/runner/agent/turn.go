// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"encoding/json"
	"errors"
	"strings"
)

// TurnReporter is implemented by a Terminal adapter whose agent reports the end of its turns, so
// the runner notices an agent that waits for a command that never ends.
type TurnReporter interface {
	// WithTurnFile returns a copy of the adapter whose program writes the input of its turn end
	// to file, a path as the program sees it.
	WithTurnFile(file string) Adapter
	// ReadTurnEnd reads the content of that file.
	ReadTurnEnd(data []byte) (TurnEnd, error)
	// EnvFileVar names the variable of a shell file the program runs before each of its commands.
	EnvFileVar() string
}

// TurnEnd is what an agent said when its turn ended.
type TurnEnd struct {
	// Commands are the commands that still run in the background.
	Commands []OpenCommand
	// Waits is true when the agent goes on without help: it scheduled its own wake-up, or a
	// background task that is no command, such as a subagent, still runs.
	Waits bool
}

// OpenCommand is a command of the agent that has not ended.
type OpenCommand struct {
	// ID tells the command from the others of the session.
	ID string
	// Line is the command as the agent gave it. It is data of the agent.
	Line string
}

// EnvFileVar is the variable of Claude Code for a file that runs before each command of its shell.
func (Claude) EnvFileVar() string { return "CLAUDE_ENV_FILE" }

// WithTurnFile returns a copy of the adapter whose hooks write the end of a turn to file.
func (c Claude) WithTurnFile(file string) Adapter {
	c.TurnFile = file
	return c
}

// ReadTurnEnd reads the input of the hooks Stop and StopFailure. The second one, for a turn that
// ends on an error of the API, names no background tasks and no wake-ups.
func (Claude) ReadTurnEnd(data []byte) (TurnEnd, error) {
	var in struct {
		Event string `json:"hook_event_name"`
		Tasks []struct {
			ID      string `json:"id"`
			Status  string `json:"status"`
			Command string `json:"command"`
		} `json:"background_tasks"`
		Crons []json.RawMessage `json:"session_crons"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return TurnEnd{}, err
	}
	if in.Event != "Stop" && in.Event != "StopFailure" {
		return TurnEnd{}, errors.New("it is not the input of the end of a turn")
	}
	end := TurnEnd{Waits: len(in.Crons) > 0}
	for _, t := range in.Tasks {
		switch {
		case t.Status == "completed" || t.Status == "failed" || t.Status == "killed":
		case t.Command == "":
			end.Waits = true
		default:
			end.Commands = append(end.Commands, OpenCommand{ID: t.ID, Line: t.Command})
		}
	}
	return end, nil
}

// turnHook is the shell line of the hooks that report the end of a turn: it writes their input
// next to file and renames it, so the runner never reads half a file.
func turnHook(file string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	return "cat > " + quote(file+".new") + " && mv -f " + quote(file+".new") + " " + quote(file)
}

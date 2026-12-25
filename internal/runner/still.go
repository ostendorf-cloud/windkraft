// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// An agent stands still when it waits for a command and nothing happens any more: its turn has
// ended, or a command of a headless agent is open, and there is no output and almost no processor
// time. A command that waits for input that never comes looks like this.

const (
	// The processor time in a minute that all processes of a run may use and still count as
	// doing nothing. A waiting Claude Code 2.1.354 used up to 0.2 s of its second, a waiting
	// Codex 0.179.0 up to 2.4 s of its five.
	stillBusyTerminal = time.Second
	stillBusyHeadless = 5 * time.Second
	// stillNamed and stillLine bound the commands a message and a reason name.
	stillNamed = 3
	stillLine  = 200
	// turnDir is the folder below the temporary folder of a run with the two files of a
	// TurnReporter.
	turnDir  = "windkraft"
	turnFile = "turn.json"
	envFile  = "env"
	// maxStillEntries bounds the folder entries one sample reads for the output files, and
	// stillBatch how many of them at once.
	maxStillEntries = 10000
	stillBatch      = 100
)

// stillSample is what one look at a run shows.
type stillSample struct {
	// waiting is true when the agent waits for its commands and for nothing else.
	waiting  bool
	commands []agent.OpenCommand
	// written is the time of the last output.
	written time.Time
	// files holds the sizes of the output files of the background commands.
	files map[string]int64
	// cpu is the processor time the processes of the run used so far, when cpuKnown is true.
	cpu      time.Duration
	cpuKnown bool
	// unsure is true when not all output files could be looked at.
	unsure bool
}

type stillAction int

const (
	stillNothing stillAction = iota
	stillTell                // tell the agent
	stillEnd                 // end the run
)

// stillHang is what a tell or an end is about.
type stillHang struct {
	// since is the last activity before the agent was told, or before the end.
	since    time.Time
	commands []agent.OpenCommand
}

// stillWatch decides from samples when an agent is told that it stands still, and when the run
// ends. It has no clock of its own.
type stillWatch struct {
	every, limit, end time.Duration
	// busy is the processor time in a minute that still counts as nothing.
	busy time.Duration
	// last is true for an agent that got the message in an earlier start: its next standstill
	// ends the run after limit.
	last bool

	next   time.Time
	prev   stillSample
	prevAt time.Time
	active time.Time // the last activity
	told   bool
	named  []string // the IDs of the commands the message named
	// hang describes the last answer that was not nothing.
	hang  stillHang
	since time.Time // the last activity before the message
}

func (r *Runner) newStillWatch(busy time.Duration, last bool) *stillWatch {
	return &stillWatch{every: r.o.StillSample, limit: r.o.StillLimit, end: r.o.StillEnd, busy: busy, last: last}
}

// due tells whether it is time for the next sample.
func (w *stillWatch) due(now time.Time) bool { return !now.Before(w.next) }

// check takes a sample and answers with nothing, tell or end. hang says what about.
func (w *stillWatch) check(now time.Time, s stillSample) stillAction {
	w.next = now.Add(w.every)
	w.look(now, s)
	if !s.waiting {
		return stillNothing
	}
	idle := now.Sub(w.active)
	if w.told {
		// The same hang: a named command is still there, or there is none both times.
		var same []agent.OpenCommand
		for _, c := range s.commands {
			if slices.Contains(w.named, c.ID) {
				same = append(same, c)
			}
		}
		if len(same) > 0 || (len(w.named) == 0 && len(s.commands) == 0) {
			if idle < w.end {
				return stillNothing
			}
			w.hang = stillHang{since: w.since, commands: same}
			return stillEnd
		}
	}
	if idle < w.limit {
		return stillNothing
	}
	w.hang = stillHang{since: w.active, commands: s.commands}
	if w.last {
		return stillEnd
	}
	w.told, w.since, w.named = true, w.active, nil
	for _, c := range s.commands[:min(len(s.commands), stillNamed)] {
		w.named = append(w.named, c.ID)
	}
	w.active = now // the agent gets its time from the message on
	return stillTell
}

// look moves the time of the last activity.
func (w *stillWatch) look(now time.Time, s stillSample) {
	switch {
	case w.prevAt.IsZero():
		w.active = now
	case !s.cpuKnown || !w.prev.cpuKnown || s.unsure:
		w.active = now // never act on doubt
	case s.cpu < w.prev.cpu: // a process ended
		w.active = now
	case s.cpu-w.prev.cpu > now.Sub(w.prevAt)/(time.Minute/w.busy):
		w.active = now
	default:
		for name, size := range s.files {
			if old, ok := w.prev.files[name]; !ok || size > old {
				w.active = now
			}
		}
		if s.written.After(w.prev.written) && s.written.After(w.active) {
			w.active = s.written
		}
	}
	w.prev, w.prevAt = s, now
}

// stillLines are the commands as a message or a reason names them: at most three, without control
// characters, so no command ends a paste, with secrets replaced before the cut. Secrets are looked
// for in the raw line, where one with a line break still matches, and again in the cleaned one,
// where a removed control character can have put one together.
func stillLines(run *run, commands []agent.OpenCommand) []string {
	var out []string
	for _, c := range commands[:min(len(commands), stillNamed)] {
		line := run.redact(wire.PlaceError, c.Line)
		line = strings.Map(func(r rune) rune {
			switch {
			case r == '\n' || r == '\t':
				return ' '
			case unicode.IsControl(r):
				return -1
			}
			return r
		}, strings.ToValidUTF8(line, ""))
		line = run.redact(wire.PlaceError, line)
		if runes := []rune(line); len(runes) > stillLine {
			line = string(runes[:stillLine]) + "…"
		}
		out = append(out, "`"+line+"`")
	}
	return out
}

// stillMessage is what the agent is told. opening says what happened.
func stillMessage(opening string, lines []string, ended bool) string {
	var b strings.Builder
	b.WriteString(opening)
	if len(lines) > 0 {
		subject, pronoun, its := "This command stands still", "It", "its"
		object := "it"
		if len(lines) > 1 {
			subject, pronoun, its, object = "These commands stand still", "They", "their", "them"
		}
		fmt.Fprintf(&b, " %s: %s. %s may wait for input that never comes.", subject, strings.Join(lines, ", "), pronoun)
		if ended {
			fmt.Fprintf(&b, " The runner ended %s. Do not run %s the same way again, and go on with your step.", object, object)
		} else {
			fmt.Fprintf(&b, " Look at %s output, end %s, and go on with your step.", its, object)
		}
	}
	b.WriteString(" If you wait for something outside, check it yourself now and wait in steps of at most 5 minutes with a command that ends by itself. When you are done, write your result file.")
	return b.String()
}

// stillReason is why a run of an agent that stood still ends. what says why the message did not help.
func stillReason(since time.Time, what string, lines []string) string {
	reason := "the agent stood still since " + since.UTC().Format("15:04 MST") + " and " + what
	if len(lines) > 0 {
		reason += ": " + strings.Join(lines, ", ") + " never ended"
	}
	return reason
}

// stillFor names a duration in a message.
func stillFor(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

// turnFiles are the two files of a start of an agent that reports the end of its turns. They lie
// in the temporary folder of the run and go with it.
type turnFiles struct {
	tmp      string // the temporary folder as the runner sees it
	reporter agent.TurnReporter
}

// newTurnFiles makes the folder with the environment file of one start. seen is the temporary
// folder as the program sees it, hostEnv the environment file the host names, or empty. It returns
// the adapter whose program writes the turn file, and the path of the environment file.
func newTurnFiles(tmp, seen, hostEnv string, reporter agent.TurnReporter) (*turnFiles, agent.Adapter, string, error) {
	if err := os.Mkdir(filepath.Join(tmp, turnDir), 0o700); err != nil {
		return nil, nil, "", err
	}
	script := ""
	if hostEnv != "" {
		quoted := "'" + strings.ReplaceAll(hostEnv, "'", `'\''`) + "'"
		script = "if [ -r " + quoted + " ]; then . " + quoted + "; fi\n"
	}
	// A command reads the end of its input at once. A pipe or a here-document still wins.
	script += "exec </dev/null\n"
	if err := os.WriteFile(filepath.Join(tmp, turnDir, envFile), []byte(script), 0o600); err != nil {
		return nil, nil, "", err
	}
	adapter := reporter.WithTurnFile(filepath.Join(seen, turnDir, turnFile))
	return &turnFiles{tmp: tmp, reporter: reporter}, adapter, filepath.Join(seen, turnDir, envFile), nil
}

// sample adds to s what the files of the agent show. They are data of the agent: nothing leads out
// of the temporary folder, and what cannot be read says nothing.
func (t *turnFiles) sample(s *stillSample) {
	root, err := os.OpenRoot(t.tmp)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	files, all := outputSizes(root)
	if !all {
		s.unsure = true // never act on doubt
		return
	}
	s.files = files
	data, err := readTurn(root)
	if err != nil {
		return
	}
	end, err := t.reporter.ReadTurnEnd(data)
	if err != nil {
		return
	}
	s.waiting, s.commands = !end.Waits, end.Commands
}

// outputSizes are the sizes of the output files of the background commands of Claude Code,
// claude-*/*/*/tasks/*.output. The agent writes these folders, and the search runs in the loop that
// also ends the run. So it has a fixed depth, goes through no link, opens nothing that blocks and
// reads at most maxStillEntries entries. With more, it answers false.
func outputSizes(root *os.Root) (map[string]int64, bool) {
	left := maxStillEntries
	sessions := []string{"."}
	for _, pattern := range []string{"claude-*", "*", "*"} {
		var next []string
		for _, dir := range sessions {
			if !readEntries(root, dir, &left, func(name string) {
				if ok, _ := path.Match(pattern, name); ok {
					next = append(next, path.Join(dir, name))
				}
			}) {
				return nil, false
			}
		}
		sessions = next
	}
	sizes := map[string]int64{}
	for _, session := range sessions {
		// The folder itself was not opened yet, and a link there would lead on.
		if st, err := root.Lstat(session); err != nil || !st.IsDir() {
			continue
		}
		tasks := path.Join(session, "tasks")
		if !readEntries(root, tasks, &left, func(name string) {
			if !strings.HasSuffix(name, ".output") {
				return
			}
			file := path.Join(tasks, name)
			if st, err := root.Lstat(file); err == nil {
				sizes[file] = st.Size()
			}
		}) {
			return nil, false
		}
	}
	return sizes, true
}

// readEntries calls visit with the name of each entry of a folder of root, and takes them off
// left. It answers false when there are more than left. What is no folder or cannot be read has no
// entries.
func readEntries(root *os.Root, name string, left *int, visit func(string)) bool {
	dir, _, err := openInside(root, name, fs.FileMode.IsDir)
	if err != nil {
		return true
	}
	defer func() { _ = dir.Close() }()
	for {
		entries, err := dir.ReadDir(stillBatch)
		if *left -= len(entries); *left < 0 {
			return false
		}
		for _, e := range entries {
			visit(e.Name())
		}
		if err != nil {
			return true
		}
	}
}

func readTurn(root *os.Root) ([]byte, error) {
	dir, err := root.Lstat(turnDir)
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() {
		return nil, errors.New("it is not a folder")
	}
	return readLogin(root, filepath.Join(turnDir, turnFile))
}

// stillSampleOf is what the runner itself knows of a run.
func stillSampleOf(run *run) stillSample {
	var s stillSample
	_, s.written = run.tailBytes()
	s.cpu, s.cpuKnown = processorTime(run.id)
	return s
}

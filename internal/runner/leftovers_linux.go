// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
)

const (
	// clockTicks is the unit of the start time in /proc/<pid>/stat: 100 per second on Linux for
	// amd64 and arm64. A wrong value only changes the age in the log.
	clockTicks = 100
	// leftoverPoll is the time between two looks while the processes get time to end.
	leftoverPoll = 100 * time.Millisecond
	// leftoverRounds is how often the processes that are left get SIGKILL.
	leftoverRounds = 5
	doubtPoll      = 5 * time.Millisecond
	doubtWait      = 250 * time.Millisecond
)

// leftover is one process that carries the marker of a run.
type leftover struct {
	pid   int
	start int64 // start time in clock ticks after boot: with the PID it names the process
	comm  string
	runID string
}

// leftoverKey is the identity of a process: the PID alone can be reused.
type leftoverKey struct {
	pid   int
	start int64
}

// ended is a process the runner signaled, for its log line.
type ended struct {
	leftover
	age    time.Duration
	signal string
}

// endLeftovers ends every process that carries the marker of one of the runs, also those that
// left the process group of the agent: SIGTERM, then SIGKILL after the grace period. It keeps
// the shared services, skips the runner itself and every process whose environment stays
// unreadable. Each ended process goes into the log with its name, PID and age. With more than one run
// the lines carry the ID of the run. Callers never touch /proc: a control group can be added
// behind this function.
func (r *Runner) endLeftovers(log *slog.Logger, runIDs ...uuid.UUID) {
	if len(runIDs) == 0 {
		return
	}
	ids := make([]string, len(runIDs))
	for i, id := range runIDs {
		ids[i] = id.String()
	}
	boot := bootTime()
	e := &leftoverEnd{log: log, ids: ids, boot: boot, self: os.Getpid(), kept: map[leftoverKey]bool{}, unreadable: map[leftoverKey]bool{}, signaled: map[leftoverKey]*ended{}}

	found := e.scan()
	if len(found) == 0 {
		return
	}
	for _, p := range found {
		e.signal(p, syscall.SIGTERM, "SIGTERM")
	}
	deadline := time.Now().Add(r.o.TermGrace)
	for time.Now().Before(deadline) && len(e.scan()) > 0 {
		time.Sleep(leftoverPoll)
	}
	// A scan finds the processes that forked in the meantime too.
	for range leftoverRounds {
		found = e.scan()
		if len(found) == 0 {
			e.report()
			return
		}
		for _, p := range found {
			e.signal(p, syscall.SIGKILL, "SIGKILL")
		}
		time.Sleep(leftoverPoll)
	}
	e.report()
	if left := e.scan(); len(left) > 0 {
		names := make([]string, len(left))
		for i, p := range left {
			names[i] = fmt.Sprintf("%s (%d)", p.comm, p.pid)
		}
		log.Error("processes of the run survived SIGKILL", "processes", strings.Join(names, ", "))
	}
}

// leftoverEnd holds the state of one call of endLeftovers.
type leftoverEnd struct {
	log  *slog.Logger
	ids  []string
	boot time.Time
	self int
	// kept holds the shared services already noted, signaled the processes already signaled.
	kept       map[leftoverKey]bool
	signaled   map[leftoverKey]*ended
	order      []leftoverKey
	unreadable map[leftoverKey]bool
}

// A negative scan can land during exec, when /proc cannot show the run marker.
func (e *leftoverEnd) scan() []leftover {
	deadline := time.Now().Add(doubtWait)
	for {
		found, doubtful := e.look()
		if len(found) > 0 || len(doubtful) == 0 {
			return found
		}
		if time.Now().After(deadline) {
			for _, key := range doubtful {
				e.unreadable[key] = true
			}
			return nil
		}
		time.Sleep(doubtPoll)
	}
}

// look goes through /proc once. It returns the live processes that carry a marker of the call or
// were signaled before, and those whose environment is in doubt. A shared service is noted once
// and is in neither list. A zombie counts as gone.
func (e *leftoverEnd) look() (out []leftover, doubtful []leftoverKey) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, nil
	}
	buffer := make([]byte, 4096)
	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid == e.self {
			continue
		}
		dir := filepath.Join("/proc", ent.Name())
		p, ok := readStat(dir)
		if !ok || p.state == 'Z' {
			continue
		}
		p.pid = pid
		key := leftoverKey{p.pid, p.start}
		if en, ok := e.signaled[key]; ok {
			p.runID = en.runID
		} else {
			buf, n := readEnviron(dir, buffer)
			buffer = buf
			environ := buffer[:n]
			id, marked := markerMatch(environ, e.ids)
			if !marked {
				inDoubt := n == 0 || environ[n-1] != 0
				if inDoubt && !e.unreadable[key] && !isSharedService(p.comm) && ownProcess(dir) {
					doubtful = append(doubtful, key)
				}
				continue
			}
			p.runID = id
		}
		if isSharedService(p.comm) {
			if !e.kept[key] {
				e.kept[key] = true
				e.logger(p).Info("kept a shared service", "name", p.comm, "pid", p.pid, "age", e.age(p.start))
			}
			continue
		}
		out = append(out, p.leftover)
	}
	return out, doubtful
}

// readEnviron returns the environment of a process. It takes it with one read: between two reads
// the process can replace its program, and the part read so far would look like all of it.
func readEnviron(dir string, buf []byte) ([]byte, int) {
	for {
		f, err := os.Open(filepath.Join(dir, "environ")) //nolint:gosec // /proc of a process id
		if err != nil {
			return buf, 0
		}
		n, err := f.Read(buf)
		_ = f.Close()
		if err != nil {
			return buf, 0
		}
		if n < len(buf) {
			return buf, n
		}
		buf = make([]byte, 2*len(buf))
	}
}

// ownProcess tells whether a process runs as the user of the runner. The owner of the files in
// /proc does not tell it: they belong to root while a process is unreadable.
func ownProcess(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "status")) //nolint:gosec // /proc of a process id
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(line, "Uid:"); ok {
			fields := strings.Fields(v)
			return len(fields) > 0 && fields[0] == strconv.Itoa(os.Getuid())
		}
	}
	return false
}

// markedProcesses returns the live processes but self that carry the marker of one of the runs.
func markedProcesses(ids []string, self int) []statInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []statInfo
	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join("/proc", ent.Name())
		environ, err := os.ReadFile(filepath.Join(dir, "environ")) //nolint:gosec // /proc of a process id
		if err != nil {
			continue // another user, or a process that made itself non-dumpable
		}
		id, ok := markerMatch(environ, ids)
		if !ok {
			continue
		}
		p, ok := readStat(dir)
		if !ok || p.state == 'Z' {
			continue
		}
		p.pid, p.runID = pid, id
		out = append(out, p)
	}
	return out
}

// statInfo is what a process shows in /proc/<pid>/stat and comm.
type statInfo struct {
	leftover
	state byte
	// cpu is the processor time of the process and of the children it waited for.
	cpu time.Duration
}

// readStat reads the name, the state, the processor time and the start time of a process. They are
// the fields 14 to 17 (utime, stime, cutime, cstime) and 22 of stat, counted after the last ")"
// because the name in the first fields can hold spaces and brackets.
func readStat(dir string) (statInfo, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "stat")) //nolint:gosec // /proc of a process id
	if err != nil {
		return statInfo{}, false
	}
	text := string(data)
	i := strings.LastIndexByte(text, ')')
	if i < 0 {
		return statInfo{}, false
	}
	fields := strings.Fields(text[i+1:])
	if len(fields) < 20 {
		return statInfo{}, false
	}
	start, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return statInfo{}, false
	}
	var ticks int64
	for _, field := range fields[11:15] {
		n, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			return statInfo{}, false
		}
		ticks += n
	}
	comm, err := os.ReadFile(filepath.Join(dir, "comm")) //nolint:gosec // /proc of a process id
	if err != nil {
		return statInfo{}, false
	}
	return statInfo{leftover: leftover{start: start, comm: strings.TrimSpace(string(comm))}, state: fields[0][0], cpu: time.Duration(ticks) * time.Second / clockTicks}, true
}

// signal sends sig to the process, if it is still the one that was found: the start time is read
// again right before, which protects against a reused PID.
func (e *leftoverEnd) signal(p leftover, sig syscall.Signal, name string) {
	cur, ok := readStat(filepath.Join("/proc", strconv.Itoa(p.pid)))
	if !ok || cur.start != p.start {
		return
	}
	key := leftoverKey{p.pid, p.start}
	if err := syscall.Kill(p.pid, sig); err != nil {
		return
	}
	if en, ok := e.signaled[key]; ok {
		en.signal = name
		return
	}
	e.signaled[key] = &ended{leftover: p, age: e.age(p.start), signal: name}
	e.order = append(e.order, key)
}

// report writes one line for each process that was signaled, with the last signal it got.
func (e *leftoverEnd) report() {
	for _, key := range e.order {
		en := e.signaled[key]
		e.logger(statInfo{leftover: en.leftover}).Warn("ended a process the run left behind",
			"name", en.comm, "pid", en.pid, "age", en.age, "signal", en.signal)
	}
	e.order = nil
}

// logger adds the run ID when the call covers several runs.
func (e *leftoverEnd) logger(p statInfo) *slog.Logger {
	if len(e.ids) > 1 {
		return e.log.With("run_id", p.runID)
	}
	return e.log
}

// age is how long the process lived, rounded to seconds.
func (e *leftoverEnd) age(start int64) time.Duration {
	if e.boot.IsZero() {
		return 0
	}
	began := e.boot.Add(time.Duration(start) * time.Second / clockTicks)
	return max(time.Since(began), 0).Round(time.Second)
}

// bootTime is the time the host started, from btime in /proc/stat. It is zero when unknown.
func bootTime() time.Time {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}

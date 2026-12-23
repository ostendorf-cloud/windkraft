// SPDX-License-Identifier: Elastic-2.0

package boundary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Bubblewrap builds a box with bwrap: a user, PID and IPC namespace of its own,
// a fresh /proc, an own /dev and /tmp, and the network of the host. Nested user
// namespaces stay allowed, because Chromium builds its sandbox with one.
type Bubblewrap struct {
	// Program is the bwrap program. Default "bwrap".
	Program string
}

func (b Bubblewrap) program() string {
	if b.Program != "" {
		return b.Program
	}
	return "bwrap"
}

// Boxed is true.
func (Bubblewrap) Boxed() bool { return true }

// probeTimeout bounds the test box.
const probeTimeout = 20 * time.Second

// Probe builds a box that runs true.
func (b Bubblewrap) Probe(ctx context.Context) error {
	program, err := exec.LookPath(b.program())
	if err != nil {
		return &Unavailable{Cause: CauseMissing}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	args := append(arguments(Box{NoNetwork: true}, ""), "/usr/bin/true")
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // fixed arguments
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(stderr.String())
		detail := text
		if detail == "" {
			detail = err.Error()
		}
		return &Unavailable{Cause: causeOf(text), Detail: clip(detail, 200)}
	}
	return nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Command builds the bwrap process of a command.
func (b Bubblewrap) Command(ctx context.Context, box Box, path string, args ...string) (*Command, error) {
	program, err := exec.LookPath(b.program())
	if err != nil {
		return nil, &Unavailable{Cause: CauseMissing}
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("make the pipe of the box: %w", err)
	}
	// The first extra file is descriptor 3 of the child.
	full := append(append(arguments(box, strconv.Itoa(3)), path), args...)
	cmd := exec.CommandContext(ctx, program, full...) //nolint:gosec // the arguments are paths of the runner and the command of the caller
	cmd.Env, cmd.ExtraFiles = box.Env, []*os.File{w}
	// bwrap changes the directory inside the box.
	cmd.Dir = "/"
	end := &namespace{read: r, write: w, ready: make(chan struct{}), pidfd: -1}
	cmd.Cancel = func() error {
		end.kill(cmd)
		return nil
	}
	return &Command{Cmd: cmd, box: end}, nil
}

// namespace ends a box through the first process of its PID namespace: the
// kernel ends every process of the namespace with it, also one that left the
// session and the environment of the command.
type namespace struct {
	read, write *os.File
	once        sync.Once
	ready       chan struct{}

	mu    sync.Mutex
	pid   int
	pidfd int
	dead  bool
}

// started reads the ID of the first process of the box.
func (n *namespace) started() {
	n.once.Do(func() {
		_ = n.write.Close()
		go func() {
			defer close(n.ready)
			defer func() { _ = n.read.Close() }()
			var info struct {
				Child int `json:"child-pid"`
			}
			if err := json.NewDecoder(io.LimitReader(n.read, 4096)).Decode(&info); err != nil || info.Child <= 1 {
				return
			}
			fd, err := unix.PidfdOpen(info.Child, 0)
			if err != nil {
				return
			}
			n.mu.Lock()
			n.pid, n.pidfd = info.Child, fd
			n.mu.Unlock()
		}()
	})
}

// first waits for the first process of the box. It returns 0 when there is none.
func (n *namespace) first() (pid, pidfd int) {
	n.started()
	select {
	case <-n.ready:
	case <-time.After(2 * time.Second):
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.pid, n.pidfd
}

// terminate signals the processes of the command. A signal to the outer bwrap
// would end it at once and leave them running.
func (n *namespace) terminate(cmd *exec.Cmd) {
	pid, _ := n.first()
	if pid == 0 {
		n.kill(cmd)
		return
	}
	for _, p := range descendants(pid) {
		_ = unix.Kill(p, unix.SIGTERM)
	}
}

func (n *namespace) kill(cmd *exec.Cmd) {
	_, fd := n.first()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.dead {
		return
	}
	n.dead = true
	if fd >= 0 {
		// The descriptor names the process, so a reused ID is never signaled.
		_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
		waitGone(fd)
		_ = unix.Close(fd)
		n.pidfd = -1
	}
	if cmd.Process != nil {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		}
	}
}

// waitGone waits until the process of a pidfd ended: a namespace ends after its
// first process, so no process of the box writes after this.
func waitGone(fd int) {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}} //nolint:gosec // a file descriptor
	for range 50 {
		if n, err := unix.Poll(fds, 100); n > 0 || (err != nil && !errors.Is(err, unix.EINTR)) {
			return
		}
	}
}

// descendants are the processes below a process.
func descendants(root int) []int {
	children := map[int][]int{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat") //nolint:gosec // a process of this host
		if err != nil {
			continue
		}
		// The name in brackets may hold anything: the fields follow the last one.
		fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
		if len(fields) < 2 {
			continue
		}
		if parent, err := strconv.Atoi(fields[1]); err == nil {
			children[parent] = append(children[parent], pid)
		}
	}
	var out []int
	queue := []int{root}
	for len(queue) > 0 {
		next := children[queue[0]]
		queue = append(queue[1:], next...)
		out = append(out, next...)
	}
	return out
}

// New returns the boundary of this system.
func New() Boundary { return Bubblewrap{} }

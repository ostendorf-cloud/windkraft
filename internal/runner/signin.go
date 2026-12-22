// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// signInScreenLimit is how much output of a sign-in command the runner keeps
// while it waits for the prompt. The buffer is dropped once the prompt is read.
const signInScreenLimit = 64 << 10

// statusEnv is the environment of a status command and of a sign-in: the one
// of an agent run without the files of a run, so the command sees the same
// configuration directories and key variables as a run does.
func statusEnv() []string {
	kept := make([]string, 0, 64)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TERM=") || strings.HasPrefix(kv, agent.EnvBriefFile+"=") || strings.HasPrefix(kv, agent.EnvResultFile+"=") ||
			strings.HasPrefix(kv, agent.EnvReadonlyDir+"=") || strings.HasPrefix(kv, agent.EnvServerURL+"=") || strings.HasPrefix(kv, agent.EnvServer+"=") ||
			strings.HasPrefix(kv, agent.EnvTokenFile+"=") || strings.HasPrefix(kv, agent.EnvToken+"=") {
			continue
		}
		kept = append(kept, kv)
	}
	return config.ChildEnv(kept, "TERM=xterm-256color")
}

// signInState is what the runner keeps about sign-ins and their status checks.
type signInState struct {
	mu       sync.Mutex
	sessions map[gen.AgentType]*signInSession
	checking bool
	again    bool
}

// signInSession is one sign-in command of an agent type.
type signInSession struct {
	id     uuid.UUID
	cancel context.CancelFunc
	// why the sign-in was ended from outside, "" while it runs.
	why string
}

func (r *Runner) signInEnv() []string {
	if r.o.SignInEnv != nil {
		return r.o.SignInEnv()
	}
	return statusEnv()
}

// collectSignIn runs the status command of every agent type of the host.
func (r *Runner) collectSignIn(ctx context.Context) wire.SignInStatus {
	frame := wire.SignInStatus{Type: wire.TypeSignInStatus, Statuses: []wire.SignInStatusEntry{}}
	env := r.signInEnv()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range r.o.Adapters {
		rep, ok := a.(agent.SignInReporter)
		if !ok || a.Probe() != nil {
			continue
		}
		wg.Go(func() {
			st := rep.SignInStatus(ctx, env)
			entry := wire.SignInStatusEntry{AgentType: a.Type(), State: st.State, Kind: st.Kind, EndsAt: st.EndsAt, Reason: st.Reason}
			mu.Lock()
			frame.Statuses = append(frame.Statuses, entry)
			mu.Unlock()
		})
	}
	wg.Wait()
	return frame
}

// checkSignIn reads the sign-in state of the host and sends it. A check that
// runs already is not repeated at once: one more follows it.
func (r *Runner) checkSignIn() {
	r.signIn.mu.Lock()
	if r.signIn.checking {
		r.signIn.again = true
		r.signIn.mu.Unlock()
		return
	}
	r.signIn.checking = true
	r.signIn.mu.Unlock()
	go func() {
		for {
			// A host with no program that can report sends nothing: it has no state to show.
			if frame := r.collectSignIn(r.workCtx); r.workCtx.Err() == nil && len(frame.Statuses) > 0 {
				r.emitLive(frame)
			}
			r.signIn.mu.Lock()
			if !r.signIn.again {
				r.signIn.checking = false
				r.signIn.mu.Unlock()
				return
			}
			r.signIn.again = false
			r.signIn.mu.Unlock()
		}
	}()
}

// signInLoop reports the state after the hello and then at an interval, until the connection ends.
func (r *Runner) signInLoop(ctx context.Context) {
	r.checkSignIn()
	t := time.NewTicker(r.o.SignInInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.checkSignIn()
		}
	}
}

// emitLive sends a frame when a connection exists and drops it otherwise. A
// status is outdated after a reconnect and a prompt must never be sent twice,
// so neither waits in the outbox.
func (r *Runner) emitLive(frame any) {
	data, err := wire.Marshal(frame)
	if err != nil {
		r.log.Error("encode frame", "error", err)
		return
	}
	r.mu.Lock()
	s := r.cur
	r.mu.Unlock()
	if s == nil {
		return
	}
	// A frame that cannot be written is dropped like one without a connection.
	_ = s.conn.Write(s.ctx, websocket.MessageText, data)
}

// handleSignInStart starts the sign-in of an agent type, at most one for each type.
func (r *Runner) handleSignInStart(f *wire.SignInStart) { //nolint:contextcheck // a sign-in belongs to the runner and ends with it
	finish := func(reason string) {
		r.emitLive(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: f.SignInID, Outcome: wire.SignInFailed, Reason: reason})
	}
	if err := f.Validate(); err != nil {
		r.log.Warn("refused a sign-in", "error", err.Error())
		finish("start_failed")
		return
	}
	starter, ok := r.adapters[f.AgentType].(agent.SignInStarter)
	if !ok {
		r.log.Warn("refused a sign-in: the agent type has none on this host", "agent_type", f.AgentType)
		finish("start_failed")
		return
	}
	r.mu.Lock()
	accepting := r.accepting
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.workCtx, r.o.SignInLimit)
	sess := &signInSession{id: f.SignInID, cancel: cancel}
	r.signIn.mu.Lock()
	if _, busy := r.signIn.sessions[f.AgentType]; busy || !accepting {
		r.signIn.mu.Unlock()
		cancel()
		finish("start_failed")
		return
	}
	r.signIn.sessions[f.AgentType] = sess
	r.signIn.mu.Unlock()
	r.jobs.Add(1)
	go func() {
		defer r.jobs.Done()
		defer cancel()
		outcome, reason := r.runSignIn(ctx, sess, starter)
		r.signIn.mu.Lock()
		delete(r.signIn.sessions, f.AgentType)
		r.signIn.mu.Unlock()
		r.log.Info("sign-in ended", "agent_type", f.AgentType, "outcome", outcome, "reason", reason)
		r.emitLive(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: f.SignInID, Outcome: outcome, Reason: reason})
		r.checkSignIn()
	}()
}

// runSignIn runs the sign-in command in a terminal and sends the prompt when it
// shows. It never logs the screen and drops it once link and code are read.
func (r *Runner) runSignIn(ctx context.Context, sess *signInSession, starter agent.SignInStarter) (outcome, reason string) {
	command := starter.SignInCommand()
	cmd := exec.CommandContext(ctx, command.Path, command.Args...) //nolint:gosec // the program comes from the adapter, the arguments are fixed
	cmd.Env = r.signInEnv()
	ptmx, tty, err := startTerminal(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		return wire.SignInFailed, "start_failed"
	}
	defer func() { _ = ptmx.Close() }()
	defer func() { _ = tty.Close() }() // a second close after the one below is harmless
	pid := cmd.Process.Pid
	defer killGroup(pid)

	var (
		bufMu    sync.Mutex
		screen   bytes.Buffer
		promised bool
	)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		chunk := make([]byte, 4<<10)
		for {
			n, err := ptmx.Read(chunk)
			if n > 0 {
				bufMu.Lock()
				if !promised && screen.Len()+n <= signInScreenLimit {
					screen.Write(chunk[:n])
				}
				bufMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	// exited closes when the command ended. waitErr is read only after that.
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()

	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(r.o.SignInPromptWait)
	defer deadline.Stop()
	for !promised {
		select {
		case <-poll.C:
			bufMu.Lock()
			p, found := starter.ParseSignInPrompt(screen.Bytes())
			if found {
				promised = true
				screen.Reset() // the screen is dropped once link and code are read
			}
			bufMu.Unlock()
			if found {
				r.emitLive(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: sess.id, URL: p.URL, UserCode: p.UserCode, ExpiresAt: r.o.Now().Add(r.o.SignInLimit)})
			}
		case <-exited:
			// The command may end right after it printed: read what is left once.
			_ = tty.Close()
			select {
			case <-readerDone:
			case <-time.After(time.Second):
			}
			bufMu.Lock()
			p, found := starter.ParseSignInPrompt(screen.Bytes())
			screen.Reset()
			bufMu.Unlock()
			if found {
				r.emitLive(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: sess.id, URL: p.URL, UserCode: p.UserCode, ExpiresAt: r.o.Now().Add(r.o.SignInLimit)})
			}
			return r.signInEnd(ctx, sess, found, waitErr)
		case <-deadline.C:
			terminateGroup(pid)
			<-exited
			return wire.SignInFailed, "no_prompt"
		case <-ctx.Done():
			terminateGroup(pid)
			<-exited
			return r.signInEnd(ctx, sess, false, ctx.Err())
		}
	}
	select {
	case <-exited:
		return r.signInEnd(ctx, sess, true, waitErr)
	case <-ctx.Done():
		terminateGroup(pid)
		<-exited
		return r.signInEnd(ctx, sess, true, ctx.Err())
	}
}

// signInEnd maps the end of the command to an outcome. A command that exits 0 after the prompt
// has signed in. One that exits before the prompt has shown nothing to enter.
func (r *Runner) signInEnd(ctx context.Context, sess *signInSession, prompted bool, waitErr error) (outcome, reason string) {
	r.signIn.mu.Lock()
	why := sess.why
	r.signIn.mu.Unlock()
	switch {
	case why != "":
		return wire.SignInCanceled, "canceled"
	case ctx.Err() == context.DeadlineExceeded:
		return wire.SignInTimeout, "timeout"
	case ctx.Err() != nil:
		return wire.SignInCanceled, "canceled"
	case waitErr != nil:
		return wire.SignInFailed, "exited"
	case !prompted:
		return wire.SignInFailed, "no_prompt"
	}
	return wire.SignInOK, ""
}

// handleSignInCancel ends the sign-in with this ID.
func (r *Runner) handleSignInCancel(f *wire.SignInCancel) {
	r.signIn.mu.Lock()
	defer r.signIn.mu.Unlock()
	for _, sess := range r.signIn.sessions {
		if sess.id == f.SignInID {
			sess.why = "canceled"
			sess.cancel()
		}
	}
}

// cancelSignIns ends every sign-in. The server cannot show a prompt after the connection is gone.
func (r *Runner) cancelSignIns() {
	r.signIn.mu.Lock()
	defer r.signIn.mu.Unlock()
	for _, sess := range r.signIn.sessions {
		sess.why = "canceled"
		sess.cancel()
	}
}

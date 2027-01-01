// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"errors"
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
func statusEnv(base []string, allow envAllow) []string {
	var kept []string
	for _, kv := range base {
		if name, _, ok := strings.Cut(kv, "="); ok && allow.allows(name) {
			kept = append(kept, kv)
		}
	}
	return config.ChildEnv(kept, "TERM=xterm-256color")
}

// signInState is what the runner keeps about sign-ins and their status checks.
type signInState struct {
	mu       sync.Mutex
	sessions map[signInKey]*signInSession
	checking bool
	again    bool
}

// signInKey names one login of a program.
type signInKey struct {
	agentType gen.AgentType
	login     string
}

// signInSession is one sign-in command of a login.
type signInSession struct {
	id     uuid.UUID
	cancel context.CancelFunc
	// why the sign-in was ended from outside, "" while it runs.
	why string
}

func (r *Runner) signInEnv(a agent.Adapter) []string {
	if r.o.SignInEnv != nil {
		return loginEnv(a, r.o.SignInEnv())
	}
	base := os.Environ()
	if r.o.Workspace != nil {
		base = r.o.Workspace.BaseEnv()
	}
	return loginEnv(a, statusEnv(base, r.envAllow(a)))
}

// collectSignIn runs the status command of every agent type of the host, once
// for the default login and once for every further account.
func (r *Runner) collectSignIn(ctx context.Context) wire.SignInStatus {
	frame := wire.SignInStatus{Type: wire.TypeSignInStatus, Statuses: []wire.SignInStatusEntry{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	add := func(entry wire.SignInStatusEntry) {
		mu.Lock()
		defer mu.Unlock()
		frame.Statuses = append(frame.Statuses, entry)
	}
	check := func(agentType gen.AgentType, login string) {
		base, ok := r.adapters[agentType]
		if !ok || base.Probe() != nil {
			return
		}
		if _, ok := base.(agent.SignInReporter); !ok {
			return
		}
		wg.Go(func() {
			entry := wire.SignInStatusEntry{AgentType: agentType, Login: login, State: agent.StateUnknown, Reason: agent.ReasonStatusFailed}
			a, err := r.adapterFor(agentType, login)
			if err != nil {
				r.log.Warn("cannot read a sign-in state", "agent_type", agentType, "account", login, "error", err)
			} else if rep, ok := a.(agent.SignInReporter); ok {
				seen := r.gate.snapshot(login)
				var before [32]byte
				if seen != nil && agentType == gen.Codex {
					before = credentialID(r.signInEnv(a))
				}
				st := r.signInStatus(ctx, a, rep)
				if seen != nil && agentType == gen.Codex && st.State == agent.StateSignedIn {
					r.gate.recover(login, seen, before, credentialID(r.signInEnv(a)))
				}
				entry.State, entry.Kind, entry.EndsAt, entry.Reason = st.State, st.Kind, st.EndsAt, st.Reason
			}
			add(entry)
		})
	}
	for _, a := range r.o.Adapters {
		check(a.Type(), "")
	}
	for _, ref := range r.further.all() {
		check(ref.AgentType, ref.Login)
	}
	wg.Wait()
	return frame
}

// checkSignIn reads the sign-in state of the host and sends it. A check that
// runs already is not repeated at once: one more follows it. A shutdown waits
// for the check, so a login it renewed is not lost.
func (r *Runner) checkSignIn() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.accepting {
		return
	}
	r.signIn.mu.Lock()
	if r.signIn.checking {
		r.signIn.again = true
		r.signIn.mu.Unlock()
		return
	}
	r.signIn.checking = true
	r.signIn.mu.Unlock()
	r.jobs.Add(1)
	go func() {
		defer r.jobs.Done()
		for {
			// A host with no program that can report sends nothing: it has no state to show.
			if frame := r.collectSignIn(r.workCtx); r.workCtx.Err() == nil && len(frame.Statuses) > 0 {
				r.gate.mu.Lock()
				r.gate.filter(frame)
				r.emitLive(frame)
				r.gate.mu.Unlock()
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

// handleSignInStart starts the sign-in of a login, at most one for each login.
func (r *Runner) handleSignInStart(f *wire.SignInStart) { //nolint:contextcheck // a sign-in belongs to the runner and ends with it
	finish := func() {
		r.emitLive(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: f.SignInID, Outcome: wire.SignInFailed, Reason: "start_failed"})
	}
	if err := f.Validate(); err != nil {
		r.log.Warn("refused a sign-in", "error", err.Error())
		finish()
		return
	}
	adapter, err := r.adapterFor(f.AgentType, f.Login)
	if err != nil {
		r.log.Warn("refused a sign-in", "error", err.Error())
		finish()
		return
	}
	starter, ok := adapter.(agent.SignInStarter)
	if !ok {
		r.log.Warn("refused a sign-in: the agent type has none on this host", "agent_type", f.AgentType)
		finish()
		return
	}
	r.mu.Lock()
	accepting := r.accepting
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.workCtx, r.o.SignInLimit)
	sess := &signInSession{id: f.SignInID, cancel: cancel}
	r.signIn.mu.Lock()
	key := signInKey{agentType: f.AgentType, login: f.Login}
	if _, busy := r.signIn.sessions[key]; busy || !accepting {
		r.signIn.mu.Unlock()
		cancel()
		finish()
		return
	}
	r.signIn.sessions[key] = sess
	r.signIn.mu.Unlock()
	r.jobs.Add(1)
	go func() {
		defer r.jobs.Done()
		defer cancel()
		seen := r.gate.snapshot(f.Login)
		outcome, reason := r.runSignIn(ctx, sess, adapter, starter)
		if outcome == wire.SignInOK && f.AgentType == gen.Codex && agent.CodexKeyring(agent.CodexHome(r.signInEnv(adapter))) {
			r.gate.signedIn(f.Login, seen)
		}
		r.signIn.mu.Lock()
		delete(r.signIn.sessions, key)
		r.signIn.mu.Unlock()
		r.log.Info("sign-in ended", "agent_type", f.AgentType, "account", f.Login, "outcome", outcome, "reason", reason)
		r.emitLive(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: f.SignInID, Outcome: outcome, Reason: reason})
		r.checkSignIn()
	}()
}

// runSignIn runs the sign-in command in a terminal and sends the prompt when it
// shows. It never logs the screen and drops it once link and code are read.
func (r *Runner) runSignIn(ctx context.Context, sess *signInSession, a agent.Adapter, starter agent.SignInStarter) (outcome, reason string) {
	command := starter.SignInCommand()
	cmd := exec.CommandContext(ctx, command.Path, command.Args...) //nolint:gosec // the program comes from the adapter, the arguments are fixed
	cmd.Env = r.signInEnv(a)
	if a.Type() == "codex" {
		env, done, err := r.prepareCodexHome(cmd.Env, true)
		if err != nil {
			return wire.SignInFailed, "start_failed"
		}
		defer func() {
			if done(outcome == wire.SignInOK && ctx.Err() == nil) != nil {
				outcome, reason = wire.SignInFailed, agent.ReasonIncomplete
			}
		}()
		cmd.Env = env
	}
	ptmx, tty, err := startTerminal(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return wire.SignInFailed, string(gen.ProgramMissing)
		}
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

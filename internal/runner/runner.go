// SPDX-License-Identifier: Elastic-2.0

// Package runner connects to the windkraft server and runs agent sessions and
// checks on its host. The server owns the slots: the runner starts what it is
// told to start.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/link"
	"github.com/ostendorf-cloud/windkraft/internal/runner/metrics"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Errors that end the runner.
var (
	// ErrDisabled is returned when the server closed the connection with 4001.
	ErrDisabled = errors.New("the server disabled this runner (close code 4001): resume it in the web app")
	// ErrProtocol is returned when the server closed the connection with 4002.
	ErrProtocol = errors.New("the server refuses this protocol version (close code 4002): update the runner")
	// ErrReplaced is returned when the server closed the connection with 4003.
	ErrReplaced = errors.New("a newer connection replaced this one (close code 4003): another process uses the same token")

	errResend = errors.New("the server asked for the output again (close code 4004)")
)

// ErrNoBoundary is returned by New for options without a box for the agents.
var ErrNoBoundary = errors.New("the runner options name no boundary")

// Options configure a Runner.
type Options struct {
	// ConnectURL is the websocket URL of the runner endpoint.
	ConnectURL string
	// ServerURL is the base URL of the server. A run with a read token gets it
	// as WINDKRAFT_SERVER_URL.
	ServerURL string
	// Token is the bearer token.
	Token config.Secret
	// Version is the version of the runner binary.
	Version string
	// Workspace holds the files of the runner.
	Workspace *workspace.Workspace
	// Adapters are the agent programs this runner can start.
	Adapters []agent.Adapter
	// Home is the home directory that holds the logins of further accounts. Default: the one
	// of the user.
	Home string
	// AgentEnv names variables of the environment of the runner an agent gets
	// besides the ones every agent gets.
	AgentEnv []string
	// GitHubToken reads the login of gh, to find it in the texts of a run. Default "gh auth token".
	GitHubToken func(ctx context.Context) (string, error)
	// Policy limits the repositories.
	Policy wire.Policy
	// Checker runs the built-in checks.
	Checker *checks.Checker
	// HostProblems lists problems of the host for the hello. It may be nil.
	HostProblems func(ctx context.Context) []string
	// HostPreflight is called before the workspace of a run is prepared. A problem makes the runner
	// refuse the run, and a problem of the host makes it not ready. It may be nil: nothing is checked.
	HostPreflight func(ctx context.Context, adapter agent.Adapter, runDir string) host.Result
	// RepositoryPreflight is called after the workspace is prepared, with its worktree. A problem
	// makes the runner refuse the run, with a cause when the error is one of the host. It may be nil.
	RepositoryPreflight func(ctx context.Context, in host.Checkout) host.RepositoryResult
	// Boundary builds the box every agent runs in. It is required: a test without a box asks
	// for boundary.None{}.
	Boundary boundary.Boundary
	// AllowWithoutBoundary lets runs start without a box when none can be built.
	AllowWithoutBoundary bool
	// BoundaryReadPaths are paths a box reads besides the system.
	BoundaryReadPaths []string
	// HidePaths are files no box sees, such as the token file of the runner.
	HidePaths []string
	// BoxExtra changes the box of a run. It is a hook for tests and may be nil.
	BoxExtra func(*boundary.Box)
	// DiskSpace returns what the runner user may still write on the volume of dir and its size.
	// It is a hook for tests. Default: the figures of the file system.
	DiskSpace func(dir string) (free, total uint64, err error)
	// CacheInterval is how often the caches of the projects are trimmed. Default 1 hour. It is a
	// hook for tests.
	CacheInterval time.Duration
	// ReadyInterval is how often a runner that is not ready checks its host. Default DefaultReadyInterval.
	ReadyInterval time.Duration
	// ReadyChecked is called after a check of a runner that is not ready. It is a hook for tests and may be nil.
	ReadyChecked func(passed bool)
	// Logger receives the log lines. It must never get the token.
	Logger *slog.Logger

	// Usage turns the collection of the usage of agent runs on.
	Usage bool
	// RequireEnabledPlugins fails a run whose repository enables a plugin that is not loaded. Otherwise the run warns.
	RequireEnabledPlugins bool
	// PluginExec runs the program that lists the plugins, in a directory. Default checks.OSExec. It is a hook for tests.
	PluginExec func(dir string) checks.Exec
	// UsageGrace is how long the receiver of the usage export waits for a request in flight after the agent ended. Default 2 s.
	UsageGrace time.Duration

	// Settle is how long the result file must stay unchanged before the agent is ended. Default 5 s.
	Settle time.Duration
	// TermGrace is the time between SIGTERM and SIGKILL. Default 10 s.
	TermGrace time.Duration
	// ShutdownGrace is the time runs get to end on shutdown. Default 30 s.
	ShutdownGrace time.Duration
	// ShutdownLinger is how long the connection stays open after a shutdown
	// interrupted a run, so a repeat the server sends at once is refused and not
	// lost. Default 1 s.
	ShutdownLinger time.Duration
	// SpoolLimit is the most terminal output a run keeps, in bytes. Default 256 MiB.
	SpoolLimit int64
	// ResumeProbe is the time within which a resumed run that ends without a result counts as a failed resume. Default 5 s.
	ResumeProbe time.Duration
	// StartupWindow is how long after the start the runner waits for a working session and answers the
	// known dialogs. If the window ends without a working session, a pending prompt fails the run.
	// With no pending prompt, the runner logs a warning and the run continues. Default 60 s.
	StartupWindow time.Duration
	// StartupSettle is how long an unknown prompt may wait before the run ends. Default 3 s.
	StartupSettle time.Duration
	// StartupStuck is how long an answered dialog may stay the newest thing on screen. Default 15 s.
	StartupStuck time.Duration
	// StartupRearm is the silence a dialog must keep after its answer, before it counts as stuck. A late redraw restarts it. Default 1 s.
	StartupRearm time.Duration
	// StartupQuiet is the silence that tells a dialog is drawn completely. Default 300 ms.
	StartupQuiet time.Duration
	// QuietLimit is the silence of the terminal after which a usage limit message counts. Default 10 s.
	QuietLimit time.Duration
	// StillLimit is how long an agent may stand still before it is told. Default 10 min.
	StillLimit time.Duration
	// StillEnd is how long it may stand still after the message. Default 5 min.
	StillEnd time.Duration
	// StillSample is the time between two looks whether it stands still. Default 1 min.
	StillSample time.Duration
	// BackoffMin and BackoffMax bound the pause between two connection attempts. Default 1 s and 60 s.
	BackoffMin, BackoffMax time.Duration
	// DisabledRetry is the pause before a disabled runner asks the server again. Default 5 minutes.
	DisabledRetry time.Duration
	// OOMKills counts the processes the kernel killed for lack of memory in the control group of
	// the runner, and tells whether the count could be read. It is a hook for tests. Default: the
	// count of the control group on Linux.
	OOMKills func() (uint64, bool)
	// CheckEnded is called when a check job ends, with whether it answered. It is a hook for tests and may be nil.
	CheckEnded func(id uuid.UUID, answered bool)
	// ConfirmTimeout is how long the runner waits for the server to confirm that it is still responsible
	// before it pushes or merges. Default 30 s.
	ConfirmTimeout time.Duration
	// Now returns the current time. Default time.Now.
	Now func() time.Time
	// SignInInterval is how often the runner reports its sign-in state. Default 10 minutes.
	SignInInterval time.Duration
	// SignInLimit is how long a sign-in from the app may take. Default 15 minutes.
	SignInLimit time.Duration
	// SignInPromptWait is how long the sign-in command may take to print its link and code. Default 30 s.
	SignInPromptWait time.Duration
	// SignInEnv is the environment of a status command and of a sign-in. Default is the environment of
	// a run without its files. It is a hook for tests and may be nil.
	SignInEnv func() []string
}

func (o *Options) defaults() {
	if o.Home == "" {
		o.Home = homeDir()
	}
	if o.DiskSpace == nil {
		o.DiskSpace = diskSpace
	}
	if o.CacheInterval <= 0 {
		o.CacheInterval = DefaultCacheInterval
	}
	if o.ReadyInterval <= 0 {
		o.ReadyInterval = DefaultReadyInterval
	}
	if o.UsageGrace <= 0 {
		o.UsageGrace = 2 * time.Second
	}
	if o.Settle <= 0 {
		o.Settle = 5 * time.Second
	}
	if o.TermGrace <= 0 {
		o.TermGrace = 10 * time.Second
	}
	if o.ShutdownGrace <= 0 {
		o.ShutdownGrace = 30 * time.Second
	}
	if o.ShutdownLinger <= 0 {
		o.ShutdownLinger = time.Second
	}
	if o.SpoolLimit <= 0 {
		o.SpoolLimit = 256 << 20
	}
	if o.ResumeProbe <= 0 {
		o.ResumeProbe = 5 * time.Second
	}
	if o.StartupWindow <= 0 {
		o.StartupWindow = 60 * time.Second
	}
	if o.StartupSettle <= 0 {
		o.StartupSettle = 3 * time.Second
	}
	if o.StartupStuck <= 0 {
		o.StartupStuck = 15 * time.Second
	}
	if o.StartupRearm <= 0 {
		o.StartupRearm = time.Second
	}
	if o.StartupQuiet <= 0 {
		o.StartupQuiet = 300 * time.Millisecond
	}
	if o.QuietLimit <= 0 {
		o.QuietLimit = 10 * time.Second
	}
	if o.StillLimit <= 0 {
		o.StillLimit = 10 * time.Minute
	}
	if o.StillEnd <= 0 {
		o.StillEnd = 5 * time.Minute
	}
	if o.StillSample <= 0 {
		o.StillSample = time.Minute
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = time.Second
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = max(60*time.Second, o.BackoffMin)
	}
	if o.OOMKills == nil {
		o.OOMKills = oomKills
	}
	if o.DisabledRetry <= 0 {
		o.DisabledRetry = 5 * time.Minute
	}
	if o.ConfirmTimeout <= 0 {
		o.ConfirmTimeout = DefaultConfirmTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SignInInterval <= 0 {
		o.SignInInterval = 10 * time.Minute
	}
	if o.SignInLimit <= 0 {
		o.SignInLimit = wire.SignInLimit
	}
	if o.SignInPromptWait <= 0 {
		o.SignInPromptWait = 30 * time.Second
	}
	if o.GitHubToken == nil {
		o.GitHubToken = ghAuthToken
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
}

// noRedirectClient never follows a redirect: the token must reach the
// configured server and no other.
var noRedirectClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type outFrame struct {
	data    []byte
	checkID uuid.UUID // set for check_finished, listed in the hello until it is sent
}

// Runner is the connection to the server and everything that runs on its behalf.
type Runner struct {
	o        Options
	adapters map[gen.AgentType]agent.Adapter
	log      *slog.Logger

	// workCtx is the context of everything that runs. It ends after the shutdown.
	workCtx    context.Context
	cancelWork context.CancelFunc

	mu        sync.Mutex
	runs      map[uuid.UUID]*run
	checkJobs map[uuid.UUID]*checkJob
	outbox    []outFrame
	cur       *session
	accepting bool
	cleaning  map[uuid.UUID]chan struct{}       // tasks under cleanup: a start waits until the channel closes
	confirms  map[uuid.UUID]chan wire.Confirmed // confirm frames that wait for their answer
	jobs      sync.WaitGroup
	sampler   *metrics.Sampler
	gate      loginGate
	signIn    signInState
	further   furtherAccounts
	ready     *readiness
	// sandbox is the box, or none where work without it is allowed.
	sandbox *boundary.Selected
	logins  logins
	// cacheMu is held while a run takes a cache folder and while a trim moves one away.
	cacheMu sync.Mutex
	// trimWake asks for a trim of the caches now.
	trimWake chan struct{}
	// installs serializes `mise install` per data folder.
	installs installLocks
	// ghUnread is set while the login of gh cannot be read.
	ghUnread atomic.Bool
}

// New creates a runner. It returns ErrNoBoundary when the options name no boundary.
func New(o Options) (*Runner, error) {
	if o.Boundary == nil {
		return nil, ErrNoBoundary
	}
	o.defaults()
	adapters := make(map[gen.AgentType]agent.Adapter, len(o.Adapters))
	for _, a := range o.Adapters {
		adapters[a.Type()] = a
	}
	// No box shows the secrets of the runner, or the work directory beyond what
	// the box lists.
	hide := slices.Clone(o.HidePaths)
	if o.Workspace != nil {
		hide = append(hide, o.Workspace.Root())
	}
	sandbox := boundary.Select(o.Boundary, o.AllowWithoutBoundary, hide...)
	if o.Workspace != nil {
		o.Workspace.Boundary = sandbox
	}
	workCtx, cancel := context.WithCancel(context.Background())
	root := ""
	if o.Workspace != nil {
		root = o.Workspace.Root()
	}
	return &Runner{
		sampler: metrics.New(root, time.Now(), o.Logger),
		o:       o, adapters: adapters, log: o.Logger,
		workCtx: workCtx, cancelWork: cancel,
		runs: map[uuid.UUID]*run{}, checkJobs: map[uuid.UUID]*checkJob{},
		accepting: true, cleaning: map[uuid.UUID]chan struct{}{}, confirms: map[uuid.UUID]chan wire.Confirmed{},
		signIn:   signInState{sessions: map[signInKey]*signInSession{}},
		ready:    newReadiness(),
		sandbox:  sandbox,
		trimWake: make(chan struct{}, 1),
	}, nil
}

// Probe returns the agent types found on the host and the problems of the host.
func Probe(ctx context.Context, adapters []agent.Adapter, hostProblems func(context.Context) []string) ([]gen.AgentType, []string) {
	types := []gen.AgentType{}
	problems := []string{}
	for _, a := range adapters {
		if err := a.Probe(); err != nil {
			problems = append(problems, err.Error())
			continue
		}
		types = append(types, a.Type())
		if w := agent.VersionWarning(ctx, a); w != "" {
			problems = append(problems, w)
		}
	}
	if hostProblems != nil {
		problems = append(problems, hostProblems(ctx)...)
	}
	for i, p := range problems {
		if len(p) > 500 {
			problems[i] = p[:500]
		}
	}
	if len(problems) > 20 {
		problems = problems[:20]
	}
	return types, problems
}

// Run connects to the server and works until ctx ends or the server ends the
// runner. On ctx it stops taking work, ends the runs gracefully, reports them
// and closes the connection. It returns nil after a shutdown and one of the
// Err values when the server refused the runner. A disabled runner is not
// refused for good: it stays and asks again after Options.DisabledRetry.
func (r *Runner) Run(ctx context.Context) error {
	r.logWithheld(os.Environ())
	if err := r.sandbox.Probe(ctx); err != nil {
		r.log.Warn("no box for agents can be built: runs are refused", "error", err)
	} else if state, reason := r.sandbox.State(); state == boundary.StateOff {
		r.log.Warn("agents run without a box, as the settings allow", "reason", reason)
	}
	r.recoverRuns(r.workCtx) //nolint:contextcheck // recovered runs belong to the runner, not to its caller

	loopCtx, stopLoop := context.WithCancel(context.WithoutCancel(ctx))
	defer stopLoop()
	checked := make(chan struct{})
	readyCtx, stopReady := context.WithCancel(ctx)
	go func() { defer close(checked); r.readyLoop(readyCtx) }()
	defer func() { stopReady(); <-checked }()
	trimmed := make(chan struct{})
	trimCtx, stopTrim := context.WithCancel(ctx)
	go func() { defer close(trimmed); r.cacheLoop(trimCtx) }()
	defer func() { stopTrim(); <-trimmed }()
	done := make(chan error, 1)
	go func() { done <- r.loop(loopCtx) }()

	select {
	case err := <-done:
		r.shutdown(stopLoop)
		return err
	case <-ctx.Done():
		r.shutdown(stopLoop)
		if err := <-done; err != nil {
			r.log.Debug("connection loop ended", "error", err)
		}
		return nil
	}
}

// shutdown stops taking work, ends the runs and gives their final frames time to leave.
func (r *Runner) shutdown(stopLoop context.CancelFunc) {
	r.mu.Lock()
	r.accepting = false
	for _, run := range r.runs {
		run.requestStop(stopShutdown)
	}
	for _, job := range r.checkJobs {
		job.cancel()
	}
	r.mu.Unlock()
	r.cancelSignIns()

	waited := make(chan struct{})
	go func() { r.jobs.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(r.o.ShutdownGrace):
		r.log.Warn("runs did not end within the shutdown deadline")
	}
	r.cancelWork()
	r.flushFinished(5 * time.Second)
	if r.interruptedRun() {
		time.Sleep(r.o.ShutdownLinger)
	}
	stopLoop()
}

// interruptedRun reports whether a run waits for the confirmation of an end
// the shutdown caused, while there is a connection.
func (r *Runner) interruptedRun() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		return false
	}
	for _, run := range r.runs {
		if _, fin, _, _ := run.snapshot(); fin != nil && fin.Interrupted {
			return true
		}
	}
	return false
}

// flushFinished waits until the final frame of every run has been sent, at most d.
// An acknowledgment is not awaited: the frame stays on disk and is sent again after a restart.
func (r *Runner) flushFinished(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		pending := 0
		connected := r.cur != nil
		for _, run := range r.runs {
			if run.waitingToSend() {
				pending++
			}
		}
		r.mu.Unlock()
		if pending == 0 || !connected {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *Runner) loop(ctx context.Context) error {
	backoff := link.Backoff{Min: r.o.BackoffMin, Max: r.o.BackoffMax}
	saidDisabled := false
	for {
		welcomed, err := r.serve(ctx)
		if welcomed && !errors.Is(err, ErrDisabled) {
			saidDisabled = false
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrDisabled):
			// An exit would only make the service manager start it again at once.
			if !saidDisabled {
				saidDisabled = true
				r.log.Warn("the server disabled this runner: resume it in the web app, the runner asks again until then", "retry_every", r.o.DisabledRetry.String())
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(link.Jitter(r.o.DisabledRetry)):
			}
			continue
		case errors.Is(err, ErrProtocol), errors.Is(err, ErrReplaced):
			r.log.Error("server ended the runner", "reason", err.Error())
			return err
		case errors.Is(err, errResend):
			r.log.Info("server asked for the output again, reconnecting")
			backoff.Reset()
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		if welcomed {
			backoff.Reset()
		}
		pause := backoff.Next()
		r.log.Warn("connection to the server ended", "error", err, "retry_in", pause.String())
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

type session struct {
	conn *websocket.Conn
	ctx  context.Context
	wg   sync.WaitGroup
}

func (r *Runner) serve(ctx context.Context) (welcomed bool, err error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, 20*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, r.o.ConnectURL, &websocket.DialOptions{
		HTTPClient: noRedirectClient,
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + r.o.Token.Reveal()}},
	})
	cancelDial()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil {
			return false, fmt.Errorf("connect: HTTP status %d", resp.StatusCode)
		}
		return false, fmt.Errorf("connect: %w", errorWithoutURL(err))
	}
	conn.SetReadLimit(wire.MaxTextFrame + 4096)
	sctx, cancel := context.WithCancel(ctx)
	s := &session{conn: conn, ctx: sctx}
	defer func() {
		cancel()
		s.wg.Wait()
		_ = conn.CloseNow()
	}()
	go func() {
		<-sctx.Done()
		if ctx.Err() != nil {
			_ = conn.Close(websocket.StatusNormalClosure, "runner shutting down")
		}
	}()

	hello := r.buildHello(sctx)
	data, err := wire.Marshal(hello)
	if err != nil {
		return false, err
	}
	if err := conn.Write(sctx, websocket.MessageText, data); err != nil {
		return false, closeError(err)
	}

	readCtx, cancelRead := context.WithTimeout(sctx, 30*time.Second)
	_, raw, err := conn.Read(readCtx)
	cancelRead()
	if err != nil {
		return false, closeError(err)
	}
	frame, err := wire.Parse(raw)
	if err != nil {
		return false, fmt.Errorf("read welcome: %w", err)
	}
	welcome, ok := frame.(*wire.Welcome)
	if !ok {
		return false, errors.New("the first frame of the server is not a welcome")
	}
	welcome.HeartbeatSeconds = min(max(welcome.HeartbeatSeconds, 1), 300)
	r.log.Info("connected", "heartbeat_seconds", welcome.HeartbeatSeconds, "runs", len(welcome.Runs))

	// The state of the welcome comes first: it is older than any check that
	// passes once the connection takes frames.
	r.adopt(welcome.NotReady)
	r.attach(s, welcome)
	r.wakeCheck()
	defer r.detach(s)
	// A prompt cannot reach the person after the connection is gone: its sign-ins end with it.
	defer r.cancelSignIns()

	s.wg.Go(func() { r.heartbeat(sctx, s, welcome.HeartbeatSeconds, cancel) })
	s.wg.Go(func() { r.signInLoop(sctx) })

	for {
		typ, raw, err := conn.Read(sctx)
		if err != nil {
			return true, closeError(err)
		}
		if typ != websocket.MessageText {
			continue
		}
		r.dispatch(sctx, raw)
	}
}

// errorWithoutURL drops the request URL from an error, in case the URL ever holds something private.
func errorWithoutURL(err error) error {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && ue.Unwrap() != nil {
		return ue.Unwrap()
	}
	return err
}

func closeError(err error) error {
	//nolint:exhaustive // StatusCode is a code space, not an enum: only the codes of the wire protocol matter here.
	switch websocket.CloseStatus(err) {
	case wire.CloseDisabled:
		return ErrDisabled
	case wire.CloseProtocol:
		return ErrProtocol
	case wire.CloseReplaced:
		return ErrReplaced
	case wire.CloseResendOutput:
		return errResend
	}
	return err
}

// heartbeatInterval clamps the interval the server names to 1..300 seconds.
func heartbeatInterval(seconds int) time.Duration {
	return time.Duration(min(max(seconds, 1), 300)) * time.Second
}

func (r *Runner) heartbeat(ctx context.Context, s *session, seconds int, stop context.CancelFunc) {
	beat := func(ctx context.Context) error {
		// A failed sample never stops the heartbeat: without one it is a plain heartbeat.
		limits, accountLimits := r.limits(ctx)
		hb, err := wire.Marshal(wire.Heartbeat{Type: wire.TypeHeartbeat, Metrics: r.sampler.Sample(), Limits: limits, AccountLimits: accountLimits, CheckLimits: r.checkLimits()})
		if err != nil {
			hb, _ = wire.Marshal(wire.Heartbeat{Type: wire.TypeHeartbeat})
		}
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return s.conn.Write(wctx, websocket.MessageText, hb)
	}
	if err := link.Heartbeat(ctx, heartbeatInterval(seconds), beat, s.conn.Ping, nil); err != nil {
		r.log.Warn("heartbeat failed", "error", err)
		stop()
	}
}

func (r *Runner) buildHello(ctx context.Context) wire.Hello {
	var hostProblems func(context.Context) []string
	if r.o.HostProblems != nil {
		// Replaced before Probe cuts them, so no half of a secret stays.
		hostProblems = func(ctx context.Context) []string {
			found := r.o.HostProblems(ctx)
			set := r.secretSet(ctx, "")
			for i, p := range found {
				found[i], _ = set.Redact(p)
			}
			return found
		}
	}
	types, problems := Probe(ctx, r.o.Adapters, hostProblems)
	h := wire.Hello{
		Type: wire.TypeHello, Protocol: wire.Protocol, Version: clip(r.o.Version, 40),
		AgentTypes: types, Problems: problems,
		Runs: []wire.RunReport{}, Checks: []uuid.UUID{}, Workspaces: []uuid.UUID{},
		ReadyCheck: true, Features: []string{wire.FeatureAccounts, wire.FeatureRepositories, wire.FeatureCheckedCleanup, wire.TypePreReview},
		AllowedRepositories: r.o.Policy.Repositories,
		Platform:            hostPlatform(),
	}
	// Without a box for tests there is nothing to say.
	if _, none := r.o.Boundary.(boundary.None); !none {
		state, reason := r.sandbox.State()
		reason, _ = r.secretSet(ctx, "").Redact(reason)
		h.Boundary = &wire.Boundary{State: string(state), Reason: clip(reason, 1000)}
	}
	r.mu.Lock()
	for _, run := range r.runs {
		if state := run.reportState(); state != "" {
			h.Runs = append(h.Runs, wire.RunReport{RunID: run.id, State: state})
		}
	}
	for id := range r.checkJobs {
		h.Checks = append(h.Checks, id)
	}
	for _, f := range r.outbox {
		if f.checkID != uuid.Nil {
			h.Checks = append(h.Checks, f.checkID)
		}
	}
	r.mu.Unlock()
	h.Workspaces = append(h.Workspaces, r.o.Workspace.Tasks()...)
	return h
}

// attach makes s the current session, starts the output of every run from the
// offset of the welcome and sends the frames that waited for a connection.
func (r *Runner) attach(s *session, w *wire.Welcome) {
	offsets := make(map[uuid.UUID]int64, len(w.Runs))
	for _, ro := range w.Runs {
		offsets[ro.RunID] = max(ro.ReceivedOffset, 0)
	}
	// The frames that waited go out first, so a started frame never comes after
	// the finished frame of its run. The session becomes current when none is left.
	for {
		r.mu.Lock()
		queued := r.outbox
		r.outbox = nil
		if len(queued) == 0 {
			r.cur = s
			for _, run := range r.runs {
				if run.pendingAck() {
					r.startPump(s, run, offsets[run.id])
				}
			}
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		for i, f := range queued {
			if err := s.conn.Write(s.ctx, websocket.MessageText, f.data); err != nil {
				r.mu.Lock()
				r.outbox = append(append([]outFrame{}, queued[i:]...), r.outbox...)
				r.mu.Unlock()
				return
			}
		}
	}
}

func (r *Runner) detach(s *session) {
	r.mu.Lock()
	if r.cur == s {
		r.cur = nil
	}
	r.mu.Unlock()
}

// startPump sends the output of a run from offset on and then its finished
// frame. The caller holds r.mu or owns the session.
func (r *Runner) startPump(s *session, run *run, offset int64) {
	s.wg.Go(func() { r.pump(s, run, offset) })
}

// sendNow sends a frame on the current connection and reports whether it went
// out. It keeps nothing for later.
func (r *Runner) sendNow(frame any) bool {
	data, err := wire.Marshal(frame)
	if err != nil {
		r.log.Error("encode frame", "error", err)
		return false
	}
	r.mu.Lock()
	s := r.cur
	r.mu.Unlock()
	return s != nil && s.conn.Write(s.ctx, websocket.MessageText, data) == nil
}

// emit sends a frame now, or keeps it until the next connection.
func (r *Runner) emit(frame any, checkID uuid.UUID) {
	data, err := wire.Marshal(frame)
	if err != nil {
		r.log.Error("encode frame", "error", err)
		return
	}
	r.mu.Lock()
	s := r.cur
	r.mu.Unlock()
	if s != nil {
		if err := s.conn.Write(s.ctx, websocket.MessageText, data); err == nil {
			return
		}
	}
	r.mu.Lock()
	r.outbox = append(r.outbox, outFrame{data: data, checkID: checkID})
	r.mu.Unlock()
}

func (r *Runner) dispatch(ctx context.Context, raw []byte) {
	frame, err := wire.Parse(raw)
	if err != nil {
		r.log.Warn("ignored a frame", "error", err)
		return
	}
	switch f := frame.(type) {
	case *wire.Start:
		r.handleStart(ctx, f)
	case *wire.Stop:
		r.handleStop(f)
	case *wire.FinishedAck:
		r.handleAck(f)
	case *gen.RunnerPreReview:
		r.preReview(ctx, f)
	case *wire.Check:
		r.handleCheck(ctx, f)
	case *wire.CheckCancel:
		r.handleCheckCancel(f)
	case *wire.Cleanup:
		r.handleCleanup(f)
	case *wire.Accounts:
		r.handleAccounts(f) //nolint:contextcheck // the check of the sign-ins belongs to the runner
	case *wire.SignInCheck:
		r.checkSignIn()
	case *wire.SignInStart:
		r.handleSignInStart(f) //nolint:contextcheck // a sign-in belongs to the runner and ends with it
	case *wire.SignInCancel:
		r.handleSignInCancel(f)
	case *wire.Confirmed:
		r.handleConfirmed(f)
	default:
		r.log.Warn("ignored a frame of an unexpected type")
	}
}

func (r *Runner) handleStop(f *wire.Stop) {
	r.mu.Lock()
	run := r.runs[f.RunID]
	r.mu.Unlock()
	if run == nil {
		r.log.Warn("stop for an unknown run", "run_id", f.RunID)
		return
	}
	run.requestStop(stopServer)
}

func (r *Runner) handleAck(f *wire.FinishedAck) {
	r.mu.Lock()
	run := r.runs[f.RunID]
	r.mu.Unlock()
	if run == nil {
		return
	}
	if err := run.ack(); err != nil {
		r.log.Warn("clean up after the acknowledgment", "run_id", f.RunID, "error", err)
	}
	if run.initiativeID != uuid.Nil {
		// The server has the result: the scratch directory of the turn is not needed any more.
		if err := r.o.Workspace.RemoveInitiativeRun(run.initiativeID, run.id); err != nil {
			r.log.Warn("remove the directory of a turn", "run_id", f.RunID, "error", err)
		}
		// No cleanup of a task ever reaches a turn: forget it here.
		r.mu.Lock()
		delete(r.runs, run.id)
		r.mu.Unlock()
	}
}

func (r *Runner) handleCleanup(f *wire.Cleanup) {
	if err := f.Validate(); err != nil {
		r.log.Warn("refused a cleanup", "error", err)
		return
	}
	r.mu.Lock()
	if !r.accepting {
		r.mu.Unlock()
		return
	}
	if r.cleaning[f.TaskID] != nil {
		r.mu.Unlock()
		return
	}
	// A start from here on waits for the cleanup. Its run is not among these, so the cleanup never stops it.
	cleaned := make(chan struct{})
	r.cleaning[f.TaskID] = cleaned
	var mine []*run
	for _, run := range r.runs {
		if run.taskID == f.TaskID {
			mine = append(mine, run)
		}
	}
	r.jobs.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.jobs.Done()
		defer func() {
			r.mu.Lock()
			delete(r.cleaning, f.TaskID)
			r.mu.Unlock()
			close(cleaned)
		}()
		r.cleanup(f, mine)
	}()
}

func (r *Runner) cleanup(f *wire.Cleanup, mine []*run) {
	for _, run := range mine {
		run.requestStop(stopServer)
		select {
		case <-run.wait():
		case <-time.After(2*r.o.TermGrace + 10*time.Second): // the end of the agent, then the cleanup of its leftovers
			// The directory stays while a run uses it. The server asks again after the next hello.
			r.log.Error("a run of the task did not end, the task directory stays", "task_id", f.TaskID, "run_id", run.id)
			return
		case <-r.workCtx.Done():
			return
		}
	}
	if f.KeepUnpushed {
		kept, err := r.o.Workspace.HoldsUnpushed(r.workCtx, f.TaskID, f.Branch)
		if r.workCtx.Err() != nil {
			return // The server asks again after the next hello.
		}
		if kept {
			if err != nil {
				msg, _ := r.secretSet(r.workCtx, "").Redact(err.Error())
				r.log.Warn("the workspace cannot be checked and stays", "task_id", f.TaskID, "error", msg)
			} else {
				r.log.Info("the workspace holds work that is not pushed and stays", "task_id", f.TaskID)
			}
			r.emit(wire.CleanupFinished{Type: wire.TypeCleanupFinished, TaskID: f.TaskID, Kept: true}, uuid.Nil)
			return
		}
	}
	if err := r.o.Workspace.Cleanup(r.workCtx, f.TaskID, f.Branch); err != nil {
		r.log.Error("clean up the task", "task_id", f.TaskID, "error", err)
		return
	}
	r.mu.Lock()
	for _, run := range mine {
		delete(r.runs, run.id)
	}
	r.mu.Unlock()
	// Releases up to 0.8 kept checkouts of a skills repository here.
	if err := os.RemoveAll(filepath.Join(r.o.Workspace.Root(), "skills")); err != nil {
		r.log.Warn("the old skills directory cannot be removed", "error", err)
	}
	r.log.Info("task cleaned up", "task_id", f.TaskID)
	r.emit(wire.CleanupFinished{Type: wire.TypeCleanupFinished, TaskID: f.TaskID}, uuid.Nil)
}

// handleCheck starts a check. Like a run, it belongs to the runner and uses workCtx.
func (r *Runner) handleCheck(_ context.Context, f *wire.Check) { //nolint:contextcheck // a check belongs to the runner and outlives the connection
	if err := r.vetCheck(f); err != nil {
		r.log.Warn("refused a check", "check_id", f.CheckID, "error", err.Error())
		r.emit(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: f.CheckID, Lease: f.Lease, Outcome: wire.OutcomeError, Detail: clip("refused: "+err.Error(), 20000)}, f.CheckID)
		return
	}
	r.mu.Lock()
	if !r.accepting {
		r.mu.Unlock()
		return
	}
	if _, alive := r.checkJobs[f.CheckID]; alive {
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(r.workCtx)
	r.checkJobs[f.CheckID] = &checkJob{cancel: cancel}
	r.jobs.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.jobs.Done()
		defer cancel()
		res, err := r.o.Checker.Run(ctx, checks.Request{
			Action: f.Action, RepositoryURL: f.RepositoryURL, PullRequestURL: f.PullRequestURL,
			Timeout: time.Duration(f.TimeoutSecs) * time.Second,
			OnLimit: func(until time.Time) { r.checkLimit(f.CheckID, until) },
			Rebase: func(ctx context.Context, branch, base, headSHA string) (string, error) {
				return r.o.Workspace.RebaseBranch(ctx, workspace.RebaseInput{
					TaskID: f.TaskID, RepositoryURL: f.RepositoryURL, Branch: branch, Base: base, Head: headSHA,
					Secrets:    r.secretSet(ctx, ""),
					BeforePush: func(ctx context.Context) error { return r.confirmMerge(ctx, f.TaskID, f.Lease) },
				})
			},
			Confirm: func(ctx context.Context) error { return r.confirmMerge(ctx, f.TaskID, f.Lease) },
			OnRepeat: func(names []string) {
				// uuid.Nil: the outbox keys the answer of a check with its ID.
				r.emit(wire.CheckRepeat{Type: wire.TypeCheckRepeat, CheckID: f.CheckID, Checks: repeatNames(names)}, uuid.Nil)
			},
		})
		if err == nil {
			res.Detail, _ = r.secretSet(ctx, "").Redact(res.Detail)
			r.log.Info("check finished", "check_id", f.CheckID, "action", f.Action, "outcome", res.Outcome)
			r.emit(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: f.CheckID, Lease: f.Lease, Outcome: res.Outcome, Detail: clip(res.Detail, 20000), Conflict: res.Conflict, ChangedLines: res.Lines}, f.CheckID)
		} else {
			r.log.Info("check ended without an answer", "check_id", f.CheckID, "reason", err.Error())
		}
		r.mu.Lock()
		delete(r.checkJobs, f.CheckID)
		r.mu.Unlock()
		if r.o.CheckEnded != nil {
			r.o.CheckEnded(f.CheckID, err == nil)
		}
	}()
}

func (r *Runner) handleCheckCancel(f *wire.CheckCancel) {
	r.mu.Lock()
	job := r.checkJobs[f.CheckID]
	r.mu.Unlock()
	if job != nil {
		job.cancel()
	}
}

// vetCheck refuses a check for a repository this runner does not serve, or one
// that differs from the repository recorded for its task.
func (r *Runner) vetCheck(f *wire.Check) error {
	if err := f.Validate(); err != nil {
		return err
	}
	repo, err := wire.ParseRepository(f.RepositoryURL)
	if err != nil {
		return err
	}
	if !r.o.Policy.RepositoryAllowed(repo) {
		return fmt.Errorf("repository %s is not on the list of repositories of this runner", repo.Slug())
	}
	if key, known := r.o.Workspace.TaskRepository(f.TaskID); known && key != repo.Key() {
		return errors.New("the repository of the check differs from the repository of its task")
	}
	return nil
}

// repeatNames cuts the names of repeated checks to the limits of the protocol.
func repeatNames(names []string) []string {
	out := make([]string, 0, min(len(names), wire.MaxRepeatChecks))
	for _, name := range names[:min(len(names), wire.MaxRepeatChecks)] {
		if runes := []rune(name); len(runes) > wire.MaxRepeatCheckName {
			name = string(runes[:wire.MaxRepeatCheckName])
		}
		out = append(out, name)
	}
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (r *Runner) preReview(parent context.Context, f *gen.RunnerPreReview) {
	repo, err := wire.ParseRepository(f.RepositoryUrl)
	key, known := r.o.Workspace.TaskRepository(f.TaskId)
	if err != nil || !r.o.Policy.RepositoryAllowed(repo) || known && key != repo.Key() || f.TaskId == uuid.Nil || f.CheckId == uuid.Nil || f.TimeoutSeconds < 1 || f.TimeoutSeconds > 120 {
		r.log.WarnContext(parent, "refused pre-review comparison", "check_id", f.CheckId)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.accepting || r.checkJobs[f.CheckId] != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(f.TimeoutSeconds)*time.Second)
	r.checkJobs[f.CheckId] = &checkJob{cancel: cancel}
	r.jobs.Add(1)
	go func() {
		defer r.jobs.Done()
		defer cancel()
		result, e := r.o.Workspace.PreReview(ctx, *f)
		if e != nil {
			r.log.WarnContext(ctx, "pre-review comparison unavailable", "check_id", f.CheckId)
		}
		if data, err := wire.Marshal(result); err != nil || len(data) > wire.MaxTextFrame {
			result.Status = "indeterminate"
			result.Collisions = []gen.NumberCollision{}
			result.Conflicts = []string{}
		}
		r.emitLive(result)
		r.mu.Lock()
		delete(r.checkJobs, f.CheckId)
		r.mu.Unlock()
	}()
}

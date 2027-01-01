// SPDX-License-Identifier: Elastic-2.0

// Package hostservice is the service on a machine that was added to windkraft with its command.
// It connects to the server and runs the fixed operations of a host, the steps of the set-up,
// as root on the machine. It runs no other command. It does not trust the server: it checks the
// form of a set-up itself, takes the address of the server from its own configuration, has the
// pinned versions built in and updates itself only to a higher, signed release.
package hostservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/link"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

// ErrDeleted says that the server withdrew the token of the service: the host was deleted or
// added again. The service stops.
var ErrDeleted = errors.New("the host was deleted in Windkraft, or added again")

// ErrUpdated says that the service installed a new version and must start again.
var ErrUpdated = errors.New("the service was updated")

const (
	dialTimeout    = 20 * time.Second
	writeTimeout   = 10 * time.Second
	welcomeTimeout = 30 * time.Second
	firstBackoff   = time.Second
	longestBackoff = time.Minute
)

// Service is the connection to the server and what runs on it.
type Service struct {
	// Server is the base URL of the server, from the configuration of the service.
	Server string
	Token  string
	// Version is the release of the running program, and Program its path.
	Version, Program string
	WSL              bool
	Updater          *Updater
	Log              *slog.Logger
	// Remote runs the steps. The default runs them on this machine. A test replaces it.
	Remote ops.Remote
	// client opens the connection. The default is noRedirect. A test replaces it.
	client *http.Client
}

// Run keeps the connection until ctx ends. It returns ErrDeleted when the server withdrew the
// token and ErrUpdated when a new version is installed.
func (s *Service) Run(ctx context.Context) error {
	if err := config.ValidateServerURL(s.Server); err != nil {
		return err
	}
	backoff := link.Backoff{Min: firstBackoff, Max: longestBackoff}
	for {
		welcomed, err := s.serve(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrDeleted), errors.Is(err, ErrUpdated):
			return err
		}
		if welcomed {
			backoff.Reset()
		}
		pause := backoff.Next()
		s.Log.Warn("connection to the server ended", "error", err, "retry_in", pause.String())
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

func connectURL(server string) (string, error) {
	return config.Config{ServerURL: server}.ConnectURL()
}

// session is one connection.
type session struct {
	s      *Service
	ws     *websocket.Conn
	ctx    context.Context
	writeM sync.Mutex

	mu sync.Mutex
	// running is the registrar of the operation that runs, nil when none does.
	running *registrar
	wg      sync.WaitGroup
	// updating says that an update runs. It runs in the loop that reads, so no ping is answered.
	updating atomic.Bool
}

//nolint:contextcheck // A write ends with the connection, not with a caller.
func (c *session) send(frame any) error {
	data, err := wire.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode the frame: %w", err)
	}
	c.writeM.Lock()
	defer c.writeM.Unlock()
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

func (s *Service) serve(ctx context.Context) (welcomed bool, err error) {
	url, err := connectURL(s.Server)
	if err != nil {
		return false, err
	}
	client := s.client
	if client == nil {
		client = noRedirect
	}
	dctx, dcancel := context.WithTimeout(ctx, dialTimeout)
	ws, resp, err := websocket.Dial(dctx, url, &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + s.Token}},
	})
	dcancel()
	// A host that was deleted while the machine was off never gets the close code.
	unknown := resp != nil && resp.StatusCode == http.StatusUnauthorized && tokenRefused(resp.Body)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if unknown {
		return false, ErrDeleted
	}
	if err != nil {
		if resp != nil {
			return false, fmt.Errorf("connect: HTTP status %d", resp.StatusCode)
		}
		return false, fmt.Errorf("connect: %w", err)
	}
	ws.SetReadLimit(wire.MaxTextFrame + 4096)
	sctx, cancel := context.WithCancel(ctx)
	c := &session{s: s, ws: ws, ctx: sctx}
	// The end of the connection ends the operation: it belongs to it.
	defer func() {
		cancel()
		c.wg.Wait()
		_ = ws.CloseNow()
	}()

	if err := c.send(hostwire.HostHello{AddAgent: true, Type: wire.TypeHello, Role: hostwire.RoleHost, Version: s.Version}); err != nil {
		return false, closeError(err)
	}
	rctx, rcancel := context.WithTimeout(sctx, welcomeTimeout)
	_, data, err := ws.Read(rctx)
	rcancel()
	if err != nil {
		return false, closeError(err)
	}
	frame, err := hostwire.ParseHostFrame(data)
	if err != nil {
		return false, fmt.Errorf("read the welcome: %w", err)
	}
	welcome, ok := frame.(*hostwire.Welcome)
	if !ok {
		return false, errors.New("the first frame of the server is not a welcome")
	}
	s.Log.Info("connected", "version", s.Version)

	interval := time.Duration(min(max(welcome.HeartbeatSeconds, 1), 300)) * time.Second
	c.wg.Go(func() {
		beat := func(context.Context) error { return c.send(hostwire.Heartbeat{Type: wire.TypeHeartbeat}) }
		if err := link.Heartbeat(sctx, interval, beat, ws.Ping, c.updating.Load); err != nil {
			s.Log.Warn("heartbeat failed", "error", err)
			cancel()
		}
	})

	for {
		_, data, err := ws.Read(sctx)
		if err != nil {
			return true, closeError(err)
		}
		frame, err := hostwire.ParseHostFrame(data)
		if err != nil {
			// A frame of a newer server that this version does not know.
			s.Log.Warn("a frame was not understood", "error", err)
			continue
		}
		switch f := frame.(type) {
		case *hostwire.HostServiceUpdate:
			c.updating.Store(true)
			err := s.update(sctx, c, f.Version)
			c.updating.Store(false)
			if err != nil {
				return true, err
			}
		case *hostwire.HostOperation:
			c.start(f) //nolint:contextcheck // An operation belongs to the connection.
		case *hostwire.HostReply:
			c.mu.Lock()
			r := c.running
			c.mu.Unlock()
			if r != nil && r.op == f.ID {
				r.reply(f)
			}
		}
	}
}

// tokenRefused reports whether the answer is the one of windkraft to a token it does not know.
// Another 401, for example of a proxy before the server, does not stop the service.
func tokenRefused(body io.Reader) bool {
	var p gen.Problem
	return body != nil && json.NewDecoder(io.LimitReader(body, 4096)).Decode(&p) == nil && p.Code == gen.Unauthenticated
}

func closeError(err error) error {
	if websocket.CloseStatus(err) == hostwire.CloseDeleted {
		return ErrDeleted
	}
	return err
}

// update brings the service to a version. A failure is told to the server, and the service goes
// on as it is.
func (s *Service) update(ctx context.Context, c *session, version string) error {
	c.mu.Lock()
	busy := c.running != nil
	c.mu.Unlock()
	var err error
	if busy {
		err = errors.New("an operation is running on the machine")
	} else {
		err = s.Updater.Update(ctx, s.Version, version)
	}
	if err == nil {
		s.Log.Info("updated", "version", version)
		_ = c.ws.Close(websocket.StatusNormalClosure, "updated")
		return ErrUpdated
	}
	s.Log.Error("the update failed", "version", version, "error", err)
	_ = c.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, Error: "The service on the machine could not update itself: " + err.Error()})
	return nil
}

// start runs one operation in the background.
func (c *session) start(f *hostwire.HostOperation) {
	refuse := func(why string) {
		_ = c.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: f.ID, Error: why})
	}
	reg := &registrar{send: c.send, op: f.ID}
	c.mu.Lock()
	if c.running != nil {
		c.mu.Unlock()
		refuse("An operation is already running on the machine.")
		return
	}
	c.running = reg
	c.mu.Unlock()
	done := func() {
		c.mu.Lock()
		// The next operation may already run.
		if c.running == reg {
			c.running = nil
		}
		c.mu.Unlock()
	}
	steps, err := c.s.steps(f, reg)
	if err != nil {
		done()
		refuse("The service on the machine refused the operation: " + err.Error())
		return
	}
	c.wg.Go(func() {
		defer done()
		remote := c.s.Remote
		if remote == nil {
			remote = local{}
		}
		ok := ops.Run(c.ctx, steps, &ops.Session{Remote: remote}, time.Now, func(list []gen.HostStep) {
			_ = c.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: f.ID, Steps: list})
		})
		// The next operation may follow at once, so the service is free before it says it ended.
		done()
		_ = c.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: f.ID, OK: ok})
	})
}

// steps builds the steps of an operation. An unknown kind and a bad form are refused.
func (s *Service) steps(f *hostwire.HostOperation, reg ops.Registrar) ([]ops.Step, error) {
	built, err := setup.New(setup.Options{Version: s.Version, ServerURL: strings.TrimRight(s.Server, "/"), Registrar: reg, SelfProgram: s.Program})
	if err != nil {
		return nil, err
	}
	target := ops.Target{Prove: s.prove, WSL: s.WSL}
	if f.Kind == "check" && f.Login != nil {
		return nil, errors.New("a check cannot take a login")
	}
	if p := f.Plugins; p != nil {
		if len(form.PluginErrors("plugins", p.Entries)) > 0 || len(p.Accounts) > wire.MaxAccounts {
			return nil, errors.New("invalid plugin plan")
		}
		for _, ids := range [][]string{p.Required, p.Installed} {
			for _, id := range ids {
				if !form.ValidPluginID(id) {
					return nil, errors.New("invalid plugin ID")
				}
			}
		}
		for _, a := range p.Accounts {
			if !accounts.Supported(a.AgentType) || !wire.ValidLogin(a.Login) {
				return nil, errors.New("invalid plugin account")
			}
		}
	}
	var login ops.HostLogin
	if f.Login != nil {
		for _, id := range f.Login.Installed {
			if !form.ValidPluginID(id) {
				return nil, errors.New("invalid installed plugin ID")
			}
		}
		if fields := loginErrors(f.Login.Login); len(fields) > 0 {
			return nil, fmt.Errorf("the stored login is not valid: %s", strings.Join(fields, ", "))
		}
		login = ops.HostLogin{Login: f.Login.Login, Version: f.Login.Version, Installed: f.Login.Installed}
	}
	var host uuid.UUID
	switch gen.HostOperationKind(f.Kind) {
	case gen.HostOperationKindCheck:
		steps := ops.CheckSteps()
		if s.WSL {
			steps = append(steps, setup.WSLSteps()...)
		}
		steps = append(steps, built.LoginCheckStep(host))
		if f.Plugins != nil {
			steps = append(steps, built.PluginCheckStep(f.Plugins))
		}
		return steps, nil
	case gen.HostOperationKindSetup:
		if f.Setup == nil {
			return nil, errors.New("the set-up has no form")
		}
		if f.Setup.AddAgent != nil && f.Login != nil {
			return nil, errors.New("adding a program takes no login")
		}
		if fields := ops.ValidateSetup(f.Setup); len(fields) > 0 {
			names := make([]string, len(fields))
			for i, field := range fields {
				names[i] = field.Field
			}
			return nil, fmt.Errorf("the form is not valid: %s", strings.Join(names, ", "))
		}
		return built.Steps(target, host, *f.Setup, login)
	case gen.HostOperationKindUpdate:
		if f.Login == nil {
			return built.UpdateSteps(target, host, nil, f.Plugins)
		}
		return built.UpdateSteps(target, host, &login, f.Plugins)
	case gen.HostOperationKindLogins:
		return built.LoginSteps(target, host, login)
	case gen.HostOperationKindRemove:
		return built.RemoveSteps(target, host, f.RequireSaved)
	}
	return nil, fmt.Errorf("unknown operation %q", f.Kind)
}

// loginErrors names the fields of a stored login that do not have the form the server stores. The
// service checks them itself, as it checks the form of a set-up.
func loginErrors(l form.Login) []string {
	var out []string
	for _, f := range []struct {
		name, value string
		limit       int
	}{{"git_name", l.GitName.Value, form.MaxShort}, {"git_email", l.GitEmail.Value, form.MaxShort}, {"gh_token", l.GhToken.Value, form.MaxToken}} {
		if _, ok := form.CheckLine(f.value, f.limit); !ok {
			out = append(out, f.name)
		}
	}
	if l.SigningKey.Value != "" && form.SigningKeyError("signing_key", l.SigningKey.Value) != nil {
		out = append(out, "signing_key")
	}
	for _, e := range form.PluginErrors("plugins", l.Plugins) {
		out = append(out, e.Field)
	}
	return out
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// prove opens a new connection to the server, after a change of the firewall or of sshd.
func (s *Service) prove(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyFromEnvironment}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.Server, "/")+"/v1/instance", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("a new connection to the server does not work after the change: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("a new connection to the server does not work after the change: HTTP status %d", resp.StatusCode)
	}
	return nil
}

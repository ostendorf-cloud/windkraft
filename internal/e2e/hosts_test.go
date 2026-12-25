// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hostservice"
)

// serveHosts restarts the server with a release version and its own address as the public one, so it
// can give out the command of a host.
func (w *world) serveHosts(version string) {
	w.t.Helper()
	w.stopServer()
	w.version, w.publicURL = version, "http://"+w.addr
	w.startServer(w.addr)
}

// connectHost does what the command of a host does on its machine, runs the service on the machine
// until the test ends and waits until the server sees it.
func (w *world) connectHost(c *windkraftcli.Client, id uuid.UUID, machine *hoststest.Host) {
	w.t.Helper()
	command, err := c.CreateHostCommand(w.t.Context(), id)
	if err != nil {
		w.t.Fatalf("CreateHostCommand: %v", err)
	}
	_, token, _ := strings.Cut(command.Command, "--token ")
	install := hostservice.Install{Root: w.t.TempDir(), Systemctl: func(context.Context, ...string) error { return nil }}
	if err := install.Enroll(w.t.Context(), w.publicURL, token); err != nil {
		w.t.Fatalf("Enroll: %v", err)
	}
	cfg, err := install.Load()
	if err != nil {
		w.t.Fatalf("Load: %v", err)
	}
	s := &hostservice.Service{
		Server: cfg.Server, Token: cfg.Token, Version: w.version, Program: "/opt/windkraft-host/" + w.version + "/windkraft-runner",
		Log: slog.New(slog.DiscardHandler), Remote: machine,
	}
	ctx, cancel := context.WithCancel(w.t.Context())
	done := make(chan struct{})
	go func() { _ = s.Run(ctx); close(done) }()
	w.t.Cleanup(func() { cancel(); <-done })
	w.eventually("the machine of the host is connected", func() bool {
		h, err := c.GetHost(w.t.Context(), id)
		return err == nil && h.Connected
	})
}

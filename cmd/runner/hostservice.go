// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/runner"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hostservice"
)

// hostServiceCommand is the second service of the program: it manages the machine for windkraft.
func (a *app) hostServiceCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "host-service",
		Short: "The service that manages this machine for Windkraft, as root (Linux)",
		Long:  "The command of a host in Windkraft installs this service. It connects to the server and runs the fixed operations of a host: check, set up, update, remove the runner and send the login. It runs no other command.",
		Args:  cobra.NoArgs,
	}
	install := hostservice.Install{Systemctl: systemctl}
	var server string
	enroll := &cobra.Command{
		Use:   "enroll",
		Short: "Exchange the token of a command, read from standard input, and start the service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := needRoot(); err != nil {
				return a.fail(err)
			}
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return a.fail(fmt.Errorf("read the token: %w", err))
			}
			if err := install.Enroll(cmd.Context(), server, strings.TrimSpace(line)); err != nil {
				return a.fail(err)
			}
			return nil
		},
	}
	enroll.Flags().StringVar(&server, "server", "", "base URL of the server")
	root.AddCommand(&cobra.Command{
		Use: "plugin-check", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var c runner.PluginCheck
			if err := json.NewDecoder(cmd.InOrStdin()).Decode(&c); err != nil {
				return errors.New("invalid plugin check")
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("runner home: %w", err)
			}
			return json.NewEncoder(a.stdout).Encode(c.Run(cmd.Context(), home))
		},
	}, enroll, &cobra.Command{
		Use:   "run",
		Short: "Connect to the server and run its operations",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.runHostService(cmd.Context(), install) },
	}, &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the service and remove its files; the runner stays",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := needRoot(); err != nil {
				return a.fail(err)
			}
			if err := install.Uninstall(cmd.Context()); err != nil {
				return a.fail(err)
			}
			_, _ = fmt.Fprintln(a.stdout, "the service is removed")
			return nil
		},
	})
	return root
}

func needRoot() error {
	if runtime.GOOS != "linux" {
		return errors.New("the service of a host runs on Linux only")
	}
	if os.Geteuid() != 0 {
		return errors.New("run this as root")
	}
	return nil
}

func systemctl(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // Fixed arguments.
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (a *app) runHostService(ctx context.Context, install hostservice.Install) error {
	if err := needRoot(); err != nil {
		return a.fail(err)
	}
	cfg, err := install.Load()
	if err != nil {
		return a.fail(err)
	}
	// The running program, not the link: an update switches the link.
	program, err := os.Executable()
	if err != nil {
		return a.fail(err)
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return a.fail(err)
	}
	built, err := setup.New(setup.Options{})
	if err != nil {
		return a.fail(err)
	}
	cosign, base, identity, issuer := built.Release()
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	logger := slog.New(slog.NewJSONHandler(a.stdout, nil))
	service := &hostservice.Service{
		Server: cfg.Server, Token: cfg.Token, Version: version, Program: program, Log: logger,
		WSL:     strings.Contains(strings.ToLower(string(kernel)), "microsoft"),
		Updater: &hostservice.Updater{Dir: hostservice.OptDir, Base: base, Identity: identity, Issuer: issuer, Cosign: cosign},
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	switch err := service.Run(ctx); {
	case errors.Is(err, hostservice.ErrUpdated):
		// systemd starts the new program.
		return nil
	case errors.Is(err, hostservice.ErrDeleted):
		// The unit stays enabled: a new command that runs at this moment enables it, and a disable
		// here could come after that. systemd does not restart this exit code, and after a boot
		// the server refuses the token again.
		logger.Info("the service stops", "reason", err.Error())
		return exitError{code: hostservice.ExitDeleted}
	case err != nil:
		return a.fail(err)
	}
	return nil
}

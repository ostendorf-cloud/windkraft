// SPDX-License-Identifier: Elastic-2.0

// Command runner-pod prepares the image and the pod of a runner in Kubernetes.
// It is part of the runner image only, not of a release archive.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/runnerpod"
)

// Set at build time: -ldflags "-X main.version=1.2.3 -X main.revision=<commit>".
var (
	version  = "dev"
	revision = "unknown"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	root := &cobra.Command{
		Use:           "runner-pod",
		Short:         "Prepares the image and the pod of a windkraft runner in Kubernetes",
		Version:       version + " (" + revision + ")",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("runner-pod {{.Version}}\n")

	image := &cobra.Command{
		Use:   "image",
		Short: "Install the packages and uv of the runner image (build time, as root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { //nolint:contextcheck // cobra carries the context in the command
			v, err := setup.LoadVersions()
			if err != nil {
				return err
			}
			return runnerpod.Image(cmd.Context(), runnerpod.ImageOptions{Versions: v, Arch: runtime.GOARCH, Client: client(), Run: runnerpod.OSExec, Log: log})
		},
	}

	o := runnerpod.PrepareOptions{Arch: runtime.GOARCH, RetryFor: time.Minute, RetryPause: 5 * time.Second, Run: runnerpod.OSExec, Log: log}
	prepare := &cobra.Command{
		Use:   "prepare",
		Short: "Make the folders, download the agent programs and write the logins (init container)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { //nolint:contextcheck // cobra carries the context in the command
			v, err := setup.LoadVersions()
			if err != nil {
				return err
			}
			o.Versions, o.Client = v, client()
			return runnerpod.Prepare(cmd.Context(), o)
		},
	}
	f := prepare.Flags()
	f.StringVar(&o.Volume, "volume", "/volume", "where the whole volume is mounted")
	f.StringVar(&o.Home, "home", "/var/lib/windkraft-runner", "the home of the runner in the runner container")
	f.StringVar(&o.LoginDir, "login-dir", "/etc/windkraft-runner/login", "where the login Secret is mounted")
	f.StringVar(&o.RunDir, "run-dir", "/run/windkraft", "the folder in memory for the login files")
	f.BoolVar(&o.Claude, "claude", true, "install Claude Code")
	f.BoolVar(&o.Codex, "codex", false, "install Codex")
	f.BoolVar(&o.Antigravity, "antigravity", false, "install Antigravity")

	root.AddCommand(image, prepare, &cobra.Command{
		Use:   "version",
		Short: "Print the version and the revision",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "runner-pod %s (%s)\n", version, revision)
		},
	})
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// client gives up fast on a connection that does not open, so a download that a
// network policy holds back is tried again.
func client() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	return &http.Client{Transport: t, Timeout: 10 * time.Minute}
}

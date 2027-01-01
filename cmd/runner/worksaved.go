// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"errors"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// workSavedCommand tells whether the work of every task on this host is on the
// remote. The removal of a rented server asks it before it deletes anything.
func (a *app) workSavedCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "work-saved",
		Short: "Tell for every task on this host whether its work is pushed",
		Long: "Looks at every directory below tasks/ in the work directory, fetches from the remote and prints one line of JSON for each: " +
			"the ID of the task and saved, unsaved or unknown. Stop the runner first: a run that works at the same time changes the answer. " +
			"The command needs no server and no token, and it deletes nothing.",
		Args: cobra.NoArgs,
		RunE: a.workSaved,
	}
}

func (a *app) workSaved(cmd *cobra.Command, _ []string) error {
	file, err := a.file(cmd)
	if err != nil {
		return a.fail(err)
	}
	cfg, _, wrong := config.Read(a.flags, file, a.lookup)
	if len(wrong) > 0 {
		return a.fail(errors.Join(wrong...))
	}
	config.ScrubEnvironment() // as in run: the token must not reach git
	ws, err := workspace.New(cfg.WorkDir)
	if err != nil {
		return a.fail(err)
	}
	sandbox := boundary.Select(newBoundary(), cfg.AllowWithoutBoundary, append(hidden(cfg.SecretFiles), ws.Root())...)
	if err := sandbox.Probe(cmd.Context()); err != nil {
		return a.fail(err)
	}
	ws.Boundary = sandbox
	enc := json.NewEncoder(a.stdout)
	if err := ws.WorkOfTasks(cmd.Context(), func(t workspace.TaskWork) error { return enc.Encode(t) }); err != nil {
		return a.fail(err)
	}
	return nil
}

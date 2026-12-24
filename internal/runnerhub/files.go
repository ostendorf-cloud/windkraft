// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const (
	// fileRetention is how long the content of a file of the conversation stays.
	fileRetention = 90 * 24 * time.Hour
	// unsentRetention is how long an upload that no message took stays.
	unsentRetention = 24 * time.Hour
)

// ServeRunFile serves the content of a file to the runner of a turn: a live run
// of an enabled runner, and a file of a message that its turn took.
func (h *Hub) ServeRunFile() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := h.identityFor(r)
		if err != nil {
			var pe *problem.Error
			switch {
			case errors.As(err, &pe):
				writeError(w, err)
			case errors.Is(err, auth.ErrUnauthenticated):
				writeProblemJSON(w, http.StatusUnauthorized, gen.Unauthenticated, "A valid runner token is required", nil)
			default:
				h.log.ErrorContext(r.Context(), "runner authentication failed", "error", err)
				writeError(w, err)
			}
			return
		}
		runID, errRun := uuid.Parse(r.PathValue("run_id"))
		fileID, errFile := uuid.Parse(r.PathValue("file_id"))
		if id.Host || !id.Enabled || errRun != nil || errFile != nil {
			writeError(w, problem.ErrNotFound)
			return
		}
		content, err := h.q.GetRunnerFileContent(r.Context(), sqlcgen.GetRunnerFileContentParams{ID: fileID, RunID: runID, RunnerID: id.ID})
		if db.IsNoRows(err) {
			writeError(w, problem.ErrNotFound)
			return
		}
		if err != nil {
			h.log.ErrorContext(r.Context(), "read a file for a runner", "run_id", runID, "error", err)
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = w.Write(content) //nolint:gosec // Sent as a download, to a runner.
	})
}

// ExpireFiles removes the content of the files older than 90 days and the
// uploads that no message took within 24 hours.
func (h *Hub) ExpireFiles(ctx context.Context) error {
	now := h.clock.Now()
	if _, err := h.q.ExpireOrchestratorFiles(ctx, sqlcgen.ExpireOrchestratorFilesParams{RemovedAt: &now, UploadedBefore: now.Add(-fileRetention)}); err != nil {
		return fmt.Errorf("remove the content of old files: %w", err)
	}
	if _, err := h.q.DeleteUnsentOrchestratorFiles(ctx, now.Add(-unsentRetention)); err != nil {
		return fmt.Errorf("delete the uploads no message took: %w", err)
	}
	return nil
}

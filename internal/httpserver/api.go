// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/agentprofile"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/project"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
	"github.com/ostendorf-cloud/windkraft/internal/settings"
	"github.com/ostendorf-cloud/windkraft/internal/task"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The handlers of the domains, under names that do not clash as embedded fields.
type (
	agentProfileHandlers = agentprofile.Handlers
	workflowHandlers     = workflow.Handlers
	projectHandlers      = project.Handlers
	runnerHandlers       = runners.Handlers
	settingsHandlers     = settings.Handlers
	taskHandlers         = task.Handlers
)

// API implements the operations of the contract. The handlers of the domains
// are at the first level, so their methods win over the stubs one level down, in Server.
// A later step adds its handlers here and the compiler keeps the set complete.
type API struct {
	*agentProfileHandlers
	*workflowHandlers
	*projectHandlers
	*runnerHandlers
	*settingsHandlers
	*taskHandlers
	Server
}

var _ gen.StrictServerInterface = (*API)(nil)

// NewAPI builds the handlers of every domain on a database pool.
func NewAPI(pool *pgxpool.Pool, authService *auth.Service, logger *slog.Logger, svc *engine.Service) (*API, error) {
	workflows, err := workflow.NewHandlers(pool, logger, svc.WorkflowReplaced)
	if err != nil {
		return nil, fmt.Errorf("build workflow handlers: %w", err)
	}
	return &API{
		agentProfileHandlers: agentprofile.NewHandlers(pool),
		workflowHandlers:     workflows,
		projectHandlers:      project.NewHandlers(pool, logger, svc.ProjectSwitched),
		runnerHandlers:       runners.NewHandlers(pool),
		settingsHandlers:     settings.NewHandlers(pool),
		taskHandlers:         task.NewHandlers(svc),
		Server:               Server{Auth: authService},
	}, nil
}

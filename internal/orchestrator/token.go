// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// Authenticate checks the token of the orchestrator. It returns
// auth.ErrUnauthenticated for a token that is not the current one, and for any
// token while the mode is not external.
func (g *Gate) Authenticate(ctx context.Context, value string) error {
	if !token.Shape(value, token.OrchestratorPrefix) {
		return auth.ErrUnauthenticated
	}
	q := sqlcgen.New(g.svc.Pool())
	o, err := q.GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return auth.ErrUnauthenticated
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode != string(gen.ModeExternal) || o.TokenHash == nil || !token.Equal(value, o.TokenHash) {
		return auth.ErrUnauthenticated
	}
	if err := q.TouchOrchestratorToken(ctx); err != nil {
		g.logger.WarnContext(ctx, "note the use of the token of the orchestrator", "error", err)
	}
	// Any call shows that the session is back, also within a minute of the
	// last one that was noted.
	if o.NotReactingCause != nil && *o.NotReactingCause == string(gen.CauseNoCall) {
		if err := g.svc.OrchestratorCalled(ctx); err != nil {
			g.logger.WarnContext(ctx, "note that the orchestrator reacts again", "error", err)
		}
	}
	return nil
}

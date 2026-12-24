// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// RenameAccount moves the models that open proposals of a round name to the new
// name of an account, so that a person can still accept them. Two proposals can
// ask the same models afterwards: both stay open for the person. The caller
// holds the lock of the provider accounts.
func RenameAccount(ctx context.Context, q *sqlcgen.Queries, from, to string) error {
	rows, err := q.LockOpenProposalsOf(ctx, opRequestOpinions)
	if err != nil {
		return fmt.Errorf("list the open proposals: %w", err)
	}
	for _, l := range rows {
		body, err := decode[gen.OpinionRoundRequest](l.Request)
		if err != nil {
			return err
		}
		renamed := false
		if body.Models != nil {
			for i, m := range *body.Models {
				if m.Account != nil && *m.Account == from {
					(*body.Models)[i].Account, renamed = &to, true
				}
			}
		}
		if !renamed {
			continue
		}
		request, err := jsonOf(body)
		if err != nil {
			return err
		}
		a := Action{Operation: l.Operation, TaskID: l.TaskID}
		key := dedupe(a, request)
		if _, err := q.GetOpenProposalID(ctx, key); err == nil {
			// Only one open proposal may have the dedupe of this request, so the
			// renamed one gets its own.
			key = dedupe(a, append(slices.Clone(request), l.ID.String()...))
		} else if !db.IsNoRows(err) {
			return fmt.Errorf("find the open proposal: %w", err)
		}
		if err := q.SetOrchestratorEntryRequest(ctx, sqlcgen.SetOrchestratorEntryRequestParams{
			ID: l.ID, Request: request, Dedupe: key,
		}); err != nil {
			return fmt.Errorf("change the proposal: %w", err)
		}
	}
	return nil
}

// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// RenameAccount gives the choices of every workflow that name an account its
// new name. The order of the fallbacks stays. Call it inside a transaction.
func RenameAccount(ctx context.Context, q *sqlcgen.Queries, from, to string) error {
	rows, err := q.LockRunSettingsNamingAccount(ctx, from)
	if err != nil {
		return fmt.Errorf("list the workflows naming the account: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	rename := func(c *gen.RunChoice) {
		if c.Account != nil && *c.Account == from {
			c.Account = &to
		}
	}
	ids := make([]uuid.UUID, 0, len(rows))
	changed := make([]string, 0, len(rows))
	for _, r := range rows {
		settings, err := parseRunSettings(r.RunSettings)
		if err != nil {
			return fmt.Errorf("workflow %s: %w", r.ID, err)
		}
		for _, s := range settings {
			if s.Run != nil {
				rename(s.Run)
			}
			if s.Fallbacks != nil {
				for i := range *s.Fallbacks {
					rename(&(*s.Fallbacks)[i])
				}
			}
		}
		raw, err := settings.encode()
		if err != nil {
			return err
		}
		ids, changed = append(ids, r.ID), append(changed, string(raw))
	}
	if err := q.SetRunSettings(ctx, sqlcgen.SetRunSettingsParams{Ids: ids, RunSettings: changed}); err != nil {
		return fmt.Errorf("rename the account in the workflows: %w", err)
	}
	return nil
}

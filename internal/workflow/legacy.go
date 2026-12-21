// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed" // The list of the default prompts of the releases is embedded.
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// legacyPrompts lists the SHA-256 of the default prompt of every step of every
// release before the rules came from a skills repository, one line each:
// the key of the step, a space and the hash. The prompts themselves are not
// kept. scripts/legacy_prompts.py writes the file.
//
//go:embed legacy_prompts.txt
var legacyPrompts string

var (
	legacyOnce   sync.Once
	legacyHashes map[string]bool
)

func isDefaultPrompt(stepKey, prompt string) bool {
	legacyOnce.Do(func() {
		legacyHashes = map[string]bool{}
		sc := bufio.NewScanner(strings.NewReader(legacyPrompts))
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); line != "" && !strings.HasPrefix(line, "#") {
				legacyHashes[line] = true
			}
		}
	})
	sum := sha256.Sum256([]byte(strings.TrimSpace(prompt)))
	return legacyHashes[stepKey+" "+hex.EncodeToString(sum[:])]
}

// ConvertStoredWorkflows rewrites every stored workflow below the current shape
// in one transaction, so the database holds no document of an older shape and
// no copy of a default prompt afterwards. It runs at every start and changes
// nothing once every document has the current shape.
func ConvertStoredWorkflows(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	return db.InTx(ctx, pool, func(q *sqlcgen.Queries) error {
		if err := q.LockDefaults(ctx); err != nil {
			return fmt.Errorf("lock the workflows: %w", err)
		}
		rows, err := q.ListWorkflowsForUpdate(ctx)
		if err != nil {
			return fmt.Errorf("list workflows: %w", err)
		}
		for _, w := range rows {
			shape, err := ShapeOf(w.Document)
			if err != nil {
				return fmt.Errorf("workflow %s: %w", w.Name, err)
			}
			if shape >= CurrentShape {
				continue
			}
			steps, kept, err := load(w.Document)
			if err != nil {
				return fmt.Errorf("convert workflow %s: %w", w.Name, err)
			}
			raw, err := Marshal(Normalize(steps))
			if err != nil {
				return err
			}
			if _, err := q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: w.ID, Name: w.Name, Document: raw}); err != nil {
				return fmt.Errorf("store workflow %s: %w", w.Name, err)
			}
			logger.InfoContext(ctx, "converted a workflow to the current shape", "workflow", w.Name, "from_shape", shape, "to_shape", CurrentShape)
			for _, key := range kept {
				logger.InfoContext(ctx, "kept the prompt of a step as its own instruction", "workflow", w.Name, "step", key)
			}
		}
		return nil
	})
}

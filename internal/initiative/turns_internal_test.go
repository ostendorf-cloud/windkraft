// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// turnWorld is a migrated database with a user and an agent profile.
type turnWorld struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
	user uuid.UUID
}

func newTurnWorld(t *testing.T) *turnWorld {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	w := &turnWorld{t: t, pool: pool, q: sqlcgen.New(pool), user: uuid.New()}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 1, 'tester', 'https://example.com/a.png', now(), now())`, w.user); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO agent_profiles (name, agent_type, model) VALUES ('claude-sonnet', 'claude', 'sonnet')`); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	return w
}

func (w *turnWorld) setProfile(on bool) {
	w.t.Helper()
	sql := `UPDATE settings SET initiative_agent_profile = NULL`
	if on {
		sql = `UPDATE settings SET initiative_agent_profile = 'claude-sonnet'`
	}
	if err := w.exec(sql); err != nil {
		w.t.Fatalf("set profile: %v", err)
	}
}

func (w *turnWorld) exec(sql string, args ...any) error {
	_, err := w.pool.Exec(w.t.Context(), sql, args...)
	return err
}

func (w *turnWorld) initiative(state string) sqlcgen.Initiative {
	w.t.Helper()
	row, err := w.q.InsertInitiative(w.t.Context(), sqlcgen.InsertInitiativeParams{Title: "t", Idea: "i", CreatedByUserID: w.user})
	if err != nil {
		w.t.Fatalf("insert initiative: %v", err)
	}
	if state != "asking" {
		if err := w.q.UpdateInitiativeState(w.t.Context(), sqlcgen.UpdateInitiativeStateParams{ID: row.ID, State: state}); err != nil {
			w.t.Fatalf("set state: %v", err)
		}
		row.State = state
	}
	return row
}

func (w *turnWorld) turns(id uuid.UUID) (pending, running int) {
	w.t.Helper()
	rows, err := w.q.ListInitiativeTurns(w.t.Context(), id)
	if err != nil {
		w.t.Fatalf("list turns: %v", err)
	}
	for _, r := range rows {
		switch r.State {
		case TurnPending:
			pending++
		case TurnRunning:
			running++
		}
	}
	return pending, running
}

func TestEnqueueTurn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(w *turnWorld, row sqlcgen.Initiative)
		state string
		on    bool
		// enqueue is how often the trigger fires, in a row.
		enqueue                  int
		wantPending, wantRunning int
	}{
		{name: "the setting is null", state: "asking", on: false, enqueue: 1},
		{name: "one trigger", state: "asking", on: true, enqueue: 1, wantPending: 1},
		{name: "a second trigger merges into the pending turn", state: "asking", on: true, enqueue: 3, wantPending: 1},
		{
			name: "a new pending turn while one runs", state: "asking", on: true, enqueue: 2, wantPending: 1, wantRunning: 1,
			setup: func(w *turnWorld, row sqlcgen.Initiative) {
				if _, err := w.q.InsertPendingInitiativeTurn(w.t.Context(), sqlcgen.InsertPendingInitiativeTurnParams{InitiativeID: row.ID, Trigger: "created"}); err != nil {
					w.t.Fatal(err)
				}
				if err := w.exec(`UPDATE initiative_turns SET state = 'running' WHERE initiative_id = $1`, row.ID); err != nil {
					w.t.Fatal(err)
				}
			},
		},
		{name: "none for a canceled initiative", state: "canceled", on: true, enqueue: 1},
		{name: "none for a live initiative", state: "live", on: true, enqueue: 1},
		{name: "none for a failed initiative", state: "failed", on: true, enqueue: 1},
		{name: "a building initiative still talks", state: "building", on: true, enqueue: 1, wantPending: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newTurnWorld(t)
			w.setProfile(tt.on)
			row := w.initiative(tt.state)
			if tt.setup != nil {
				tt.setup(w, row)
			}
			for range tt.enqueue {
				if err := enqueueTurn(t.Context(), w.q, row, TriggerMessage); err != nil {
					t.Fatalf("enqueueTurn: %v", err)
				}
			}
			if pending, running := w.turns(row.ID); pending != tt.wantPending || running != tt.wantRunning {
				t.Errorf("pending = %d, running = %d, want %d and %d", pending, running, tt.wantPending, tt.wantRunning)
			}
		})
	}
}

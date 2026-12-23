// SPDX-License-Identifier: Elastic-2.0

// Package demodata fills an empty database of a test instance with invented data, so every page of
// the web app has something to show: tasks in every state, runs, chats, runners, hosts and usage.
//
// Two guards keep it away from a real instance. The instance must opt in with
// WINDKRAFT_DEMO_DATA=true, and the database must hold none of the data that people make. The check
// and the inserts run in one transaction behind an advisory lock, so two loads cannot both pass,
// and any error rolls everything back.
package demodata

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

//go:embed demo.sql
var script string

// ErrDisabled is returned when the instance did not opt in.
var ErrDisabled = errors.New("demo data is off: set WINDKRAFT_DEMO_DATA=true on a test instance, never on a real one")

// NotEmptyError names the tables that already hold rows.
type NotEmptyError struct {
	// Tables are the names of the tables that are not empty.
	Tables []string
}

// Error says what to do.
func (e *NotEmptyError) Error() string {
	return "the database is not empty (" + strings.Join(e.Tables, ", ") +
		"): demo data goes into an empty database only. Start over with a new database"
}

// Summary counts the rows of the main tables after the load.
type Summary struct {
	Users, Projects, Tasks, Sessions, Runs, Comments, HumanRequests, Checks   int64
	Initiatives, InitiativeTurns, Runners, Hosts, HostOperations, UsageEvents int64
	ProviderAccounts, Notifications                                           int64
}

// String is the short summary the command prints.
func (s Summary) String() string {
	return fmt.Sprintf("inserted demo data: %d users, %d projects, %d tasks, %d comments, %d human requests, "+
		"%d checks, %d sessions, %d runs, %d usage events, %d initiatives, %d initiative turns, "+
		"%d runners, %d hosts, %d host operations, %d provider accounts, %d notifications",
		s.Users, s.Projects, s.Tasks, s.Comments, s.HumanRequests, s.Checks, s.Sessions, s.Runs,
		s.UsageEvents, s.Initiatives, s.InitiativeTurns, s.Runners, s.Hosts, s.HostOperations,
		s.ProviderAccounts, s.Notifications)
}

// Enabled returns ErrDisabled unless the instance opted in.
func Enabled(on bool) error {
	if !on {
		return ErrDisabled
	}
	return nil
}

// Load inserts the demo data. The default workflows must exist: the demo projects use them. Rows of
// users, web sessions and what the migrations create do not count as data, so a person can sign in
// before the load.
func Load(ctx context.Context, pool *pgxpool.Pool, enabled bool) (Summary, error) {
	if err := Enabled(enabled); err != nil {
		return Summary{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	q := sqlcgen.New(tx)
	if err := q.LockDemoData(ctx); err != nil {
		return Summary{}, fmt.Errorf("lock the demo data: %w", err)
	}
	before, err := q.CountDemoData(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("count the rows: %w", err)
	}
	if tables := notEmpty(before); len(tables) > 0 {
		return Summary{}, &NotEmptyError{Tables: tables}
	}
	if _, err := tx.Exec(ctx, script); err != nil {
		return Summary{}, fmt.Errorf("insert the demo data: %w", err)
	}
	after, err := q.CountDemoData(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("count the rows: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Summary{}, fmt.Errorf("commit transaction: %w", err)
	}
	return summary(after), nil
}

// notEmpty lists the tables of the guard that hold rows. Users are not in it: a person may sign in
// before the load.
func notEmpty(c sqlcgen.CountDemoDataRow) []string {
	var out []string
	for _, t := range []struct {
		name  string
		count int64
	}{
		{"projects", c.Projects},
		{"tasks", c.Tasks},
		{"runners", c.Runners},
		{"hosts", c.Hosts},
		{"initiatives", c.Initiatives},
		{"provider_accounts", c.ProviderAccounts},
		{"api_tokens", c.ApiTokens},
		{"usage_events", c.UsageEvents},
		{"notifications", c.Notifications},
		{"orchestrator", c.Orchestrator},
		{"orchestrator_authority", c.OrchestratorAuthority},
		{"orchestrator_log", c.OrchestratorLog},
		{"task_holds", c.TaskHolds},
	} {
		if t.count > 0 {
			out = append(out, t.name)
		}
	}
	return out
}

func summary(c sqlcgen.CountDemoDataRow) Summary {
	return Summary{
		Users: c.Users, Projects: c.Projects, Tasks: c.Tasks, Sessions: c.Sessions, Runs: c.Runs,
		Comments: c.Comments, HumanRequests: c.HumanRequests, Checks: c.Checks,
		Initiatives: c.Initiatives, InitiativeTurns: c.InitiativeTurns, Runners: c.Runners,
		Hosts: c.Hosts, HostOperations: c.HostOperations, UsageEvents: c.UsageEvents,
		ProviderAccounts: c.ProviderAccounts, Notifications: c.Notifications,
	}
}

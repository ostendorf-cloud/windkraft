// SPDX-License-Identifier: Elastic-2.0

// Package provideraccounts serves the provider accounts: the logins of the
// agent programs, with their model family, billing, reserve and limits, and the
// runners each is on.
package provideraccounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// outdated tells whether a runner is connected and cannot use a further account.
func (h *Handlers) outdated(runnerID uuid.UUID) bool {
	if h.hub == nil {
		return false
	}
	for _, c := range h.hub.Connected() {
		if c.ID == runnerID {
			return !c.Accounts
		}
	}
	return false
}

// changed tells the runner and the app that the accounts of a runner changed.
func (h *Handlers) changed(ctx context.Context, runnerID uuid.UUID) {
	if h.hub != nil {
		h.hub.SyncAccounts(ctx, runnerID)
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner, ID: runnerID})
}

// Handlers implements the provider account operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	bus  events.Bus
	now  func() time.Time
	hub  RunnerHub
}

// RunnerHub is what the handlers need of the runner hub: ask a runner for its sign-in state and
// tell whether the answer is still out.
type RunnerHub interface {
	RequestSignInCheck(runnerID uuid.UUID) error
	SignInChecking(runnerID uuid.UUID) bool
	// Connected lists the runners with a live connection.
	Connected() []engine.ConnectedRunner
	// SyncAccounts tells a runner about a change of its accounts.
	SyncAccounts(ctx context.Context, runnerID uuid.UUID)
}

// SetRunnerHub sets the runner hub. Call it before the handlers serve. Without one no runner is
// asked for its sign-in.
func (h *Handlers) SetRunnerHub(hub RunnerHub) { h.hub = hub }

func (h *Handlers) checking(runnerID uuid.UUID) bool {
	return h.hub != nil && h.hub.SignInChecking(runnerID)
}

// NewHandlers returns the handlers on a pool. A nil bus drops the events and a
// nil clock is the system clock.
func NewHandlers(pool *pgxpool.Pool, bus events.Bus, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	if bus == nil {
		bus = events.Discard{}
	}
	return &Handlers{pool: pool, bus: bus, now: now}
}

// SetClock replaces the clock. Call it before the handlers serve.
func (h *Handlers) SetClock(now func() time.Time) { h.now = now }

// weekStart is the Monday 00:00 UTC of the week of a time.
func weekStart(t time.Time) time.Time {
	d := usagestore.DayStart(t)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// limitOrder sorts the limits of an account: the tightest first, then the ones without a
// value, and by window name for a stable order.
func limitOrder(l []gen.ProviderLimit) {
	rank := func(x gen.ProviderLimit) int {
		if x.LeftPercent == nil {
			return 101
		}
		return *x.LeftPercent
	}
	sort.SliceStable(l, func(i, j int) bool {
		if ri, rj := rank(l[i]), rank(l[j]); ri != rj {
			return ri < rj
		}
		return l[i].Window < l[j].Window
	})
}

func signIn(state string, kind *string, endsAt *time.Time, reason *string, checkedAt *time.Time) gen.RunnerSignIn {
	out := gen.RunnerSignIn{State: gen.RunnerSignInState(state), EndsAt: endsAt, Reason: reason, CheckedAt: checkedAt}
	if kind != nil {
		k := gen.RunnerSignInKind(*kind)
		out.Kind = &k
	}
	return out
}

func command(agentType, login string) *string {
	if c := provider.AccountSignInCommand(agentType, login); c != "" {
		return &c
	}
	return nil
}

func (h *Handlers) list(ctx context.Context, q *sqlcgen.Queries) ([]gen.ProviderAccount, error) {
	now := h.now()
	rows, err := q.ListProviderAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list provider accounts: %w", err)
	}
	pauses, err := q.ListActiveLimitPauses(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("list pauses: %w", err)
	}
	budgets, err := usagestore.BudgetsIn(ctx, q, now)
	if err != nil {
		return nil, fmt.Errorf("read budgets: %w", err)
	}
	limitRows, err := q.ListProviderLimits(ctx)
	if err != nil {
		return nil, fmt.Errorf("list limits: %w", err)
	}
	runnerRows, err := q.ListAccountRunners(ctx)
	if err != nil {
		return nil, fmt.Errorf("list account runners: %w", err)
	}
	day, err := h.tokensSince(ctx, q, usagestore.DayStart(now))
	if err != nil {
		return nil, err
	}
	week, err := h.tokensSince(ctx, q, weekStart(now))
	if err != nil {
		return nil, err
	}
	paused := map[string]time.Time{}
	for _, p := range pauses {
		if p.PausedUntil.After(paused[p.Account]) {
			paused[p.Account] = p.PausedUntil
		}
	}
	hasBudget, spent := map[string]bool{}, map[string]bool{}
	for _, b := range budgets {
		hasBudget[b.Account] = b.MonthlyMicros != nil || b.DailyMicros != nil
		spent[b.Account] = b.Exceeded(now)
	}
	limits := map[string][]gen.ProviderLimit{}
	readings := map[string][]engine.LimitReading{}
	for _, l := range limitRows {
		out := gen.ProviderLimit{Window: l.Window, ResetsAt: l.ResetsAt, ObservedAt: l.ObservedAt}
		reading := engine.LimitReading{Window: l.Window, ResetsAt: l.ResetsAt, ObservedAt: l.ObservedAt}
		if l.LeftPercent != nil {
			v := int(*l.LeftPercent)
			out.LeftPercent, reading.LeftPercent = &v, &v
		}
		if l.Unavailable != nil {
			u := gen.ProviderLimitUnavailable(*l.Unavailable)
			out.Unavailable = &u
		}
		limits[l.Account] = append(limits[l.Account], out)
		readings[l.Account] = append(readings[l.Account], reading)
	}
	runners := map[string][]gen.ProviderAccountRunner{}
	for _, r := range runnerRows {
		state := signIn(r.SignInState, r.SignInKind, r.SignInEndsAt, r.SignInReason, r.SignInCheckedAt)
		state.Checking = h.checking(r.RunnerID)
		runners[r.Account] = append(runners[r.Account], gen.ProviderAccountRunner{
			RunnerId: r.RunnerID, RunnerName: r.RunnerName, AgentType: gen.AgentType(r.AgentType), Slots: int(r.Slots),
			SignIn: state, SignInCommand: command(r.AgentType, r.Login),
		})
	}
	out := make([]gen.ProviderAccount, 0, len(rows))
	for _, r := range rows {
		info := engine.AccountInfo{
			Name: r.Name, Family: r.Family, Billing: r.Billing, ReservePercent: int(r.ReservePercent),
			PublicProjects: r.PublicProjects, Limits: readings[r.Name],
		}
		_, isPaused := paused[r.Name]
		a := gen.ProviderAccount{
			Name: r.Name, Family: gen.ProviderFamily(r.Family), Provider: gen.AgentType(provider.AgentType(r.Family)),
			Billing: gen.ProviderBilling(r.Billing), ReservePercent: int(r.ReservePercent), PublicProjects: r.PublicProjects,
			Limits: limits[r.Name], Runners: runners[r.Name],
			Usage: gen.ProviderAccountUsage{TodayTokens: day.of(r.Name), WeekTokens: week.of(r.Name)},
		}
		if a.Limits == nil {
			a.Limits = []gen.ProviderLimit{}
		}
		if a.Runners == nil {
			a.Runners = []gen.ProviderAccountRunner{}
		}
		limitOrder(a.Limits)
		if until, ok := paused[r.Name]; ok {
			a.PausedUntil = &until
		}
		// The block that applies to every run of the account: the project and the
		// family belong to a task, so the account is judged as if for a private project.
		reason := engine.Eligible(engine.Candidate{
			Account: &info, HasBudget: hasBudget[r.Name], Paused: isPaused, BudgetSpent: spent[r.Name],
			ProjectPrivate: true, Now: now,
		})
		if reason != "" {
			s := gen.ProviderAccountBlockedBy(reason)
			a.BlockedBy = &s
		}
		out = append(out, a)
	}
	return out, nil
}

// ListProviderAccounts returns the accounts with the reason that blocks each.
func (h *Handlers) ListProviderAccounts(ctx context.Context, _ gen.ListProviderAccountsRequestObject) (gen.ListProviderAccountsResponseObject, error) {
	out, err := h.list(ctx, sqlcgen.New(h.pool))
	if err != nil {
		return nil, err
	}
	return gen.ListProviderAccounts200JSONResponse{Items: out, KnownModels: provider.AllKnownModels(), ThinkingLevels: thinkingLevelsOf()}, nil
}

// one returns a single account by name.
func (h *Handlers) one(ctx context.Context, q *sqlcgen.Queries, name string) (gen.ProviderAccount, error) {
	all, err := h.list(ctx, q)
	if err != nil {
		return gen.ProviderAccount{}, err
	}
	for _, a := range all {
		if a.Name == name {
			return a, nil
		}
	}
	return gen.ProviderAccount{}, problem.ErrNotFound
}

// checkFamily returns the field errors of a family that does not fit an agent type that signs in with the account.
func checkFamily(uses []sqlcgen.ListCapacityAccountTypesRow, name, family string) []gen.FieldError {
	var fields []gen.FieldError
	for _, u := range uses {
		if u.Account == name && !provider.Fits(u.AgentType, family) {
			fields = append(fields, problem.FieldWithDetail("family", gen.InvalidFormat,
				fmt.Sprintf("The agent type %s is on a runner with this account and needs the family %s.", u.AgentType, provider.DefaultFamily(u.AgentType))))
			break
		}
	}
	return fields
}

// CreateProviderAccount adds an account.
func (h *Handlers) CreateProviderAccount(ctx context.Context, req gen.CreateProviderAccountRequestObject) (gen.CreateProviderAccountResponseObject, error) {
	body := *req.Body
	var out gen.ProviderAccount
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		var fields []gen.FieldError
		if body.ReservePercent < 0 || body.ReservePercent > 90 {
			fields = append(fields, problem.Field("reserve_percent", gen.OutOfRange))
		}
		if _, err := q.GetProviderAccount(ctx, body.Name); err == nil {
			fields = append(fields, problem.Field("name", gen.NotUnique))
		} else if !db.IsNoRows(err) {
			return fmt.Errorf("get provider account: %w", err)
		}
		if len(fields) > 0 {
			return problem.Invalid(fields...)
		}
		if err := q.CreateProviderAccount(ctx, sqlcgen.CreateProviderAccountParams{
			Name: body.Name, Family: string(body.Family), Billing: string(body.Billing),
			ReservePercent: int32(body.ReservePercent), PublicProjects: body.PublicProjects, //nolint:gosec // The schema limits it to 90.
		}); err != nil {
			return fmt.Errorf("create provider account: %w", err)
		}
		var err error
		out, err = h.one(ctx, q, body.Name)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner})
	return gen.CreateProviderAccount201JSONResponse(out), nil
}

// UpdateProviderAccount changes the fields that are sent. A new name moves
// everything that names the account to it, in the same transaction.
func (h *Handlers) UpdateProviderAccount(ctx context.Context, req gen.UpdateProviderAccountRequestObject) (gen.UpdateProviderAccountResponseObject, error) {
	body := *req.Body
	name := req.Name
	if body.Name != nil {
		name = *body.Name
	}
	renamed := name != req.Name
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if renamed {
			// A tick that already chose the old name would write a run under it.
			if err := engine.LockTick(ctx, q); err != nil {
				return err
			}
		}
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		cur, err := q.GetProviderAccount(ctx, req.Name)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get provider account: %w", err)
		}
		p := sqlcgen.UpdateProviderAccountParams{
			Name: cur.Name, Family: cur.Family, Billing: cur.Billing, ReservePercent: cur.ReservePercent, PublicProjects: cur.PublicProjects,
		}
		var fields []gen.FieldError
		if renamed {
			if fields, err = checkNewName(ctx, q, name); err != nil {
				return err
			}
		}
		if body.Family != nil {
			p.Family = string(*body.Family)
		}
		if body.Billing != nil {
			p.Billing = string(*body.Billing)
		}
		if body.ReservePercent != nil {
			if *body.ReservePercent < 0 || *body.ReservePercent > 90 {
				fields = append(fields, problem.Field("reserve_percent", gen.OutOfRange))
			}
			p.ReservePercent = int32(*body.ReservePercent) //nolint:gosec // Checked above, and the schema limits it to 90.
		}
		if body.PublicProjects != nil {
			p.PublicProjects = *body.PublicProjects
		}
		if p.Family != cur.Family {
			uses, err := q.ListCapacityAccountTypes(ctx)
			if err != nil {
				return fmt.Errorf("list account uses: %w", err)
			}
			fields = append(fields, checkFamily(uses, cur.Name, p.Family)...)
		}
		if len(fields) > 0 {
			return problem.Invalid(fields...)
		}
		if renamed {
			if err := rename(ctx, q, cur.Name, name); err != nil {
				return err
			}
			p.Name = name
		}
		if err := q.UpdateProviderAccount(ctx, p); err != nil {
			return fmt.Errorf("update provider account: %w", err)
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if renamed && errors.As(err, &pgErr) && (pgErr.Code == deadlockDetected || pgErr.Code == lockNotAvailable) {
		return nil, problem.Conflict("The account was in use at the same moment and nothing was changed. Try again")
	}
	if err != nil {
		return nil, err
	}
	// Published before the answer is read: the change is stored, also when that fails.
	if renamed {
		// Workflows, settings, budgets and usage changed too.
		h.bus.Publish(events.Event{Kind: events.KindResync})
	} else {
		h.bus.Publish(events.Event{Kind: events.KindRunner})
	}
	// Read after the commit: the budgets are read outside of the transaction.
	out, err := h.one(ctx, sqlcgen.New(h.pool), name)
	if err != nil {
		return nil, err
	}
	return gen.UpdateProviderAccount200JSONResponse(out), nil
}

// deadlockDetected is the SQLSTATE of a transaction that PostgreSQL ended to resolve a deadlock.
const deadlockDetected = "40P01"

// lockNotAvailable is the SQLSTATE of a lock that NOWAIT did not get.
const lockNotAvailable = "55P03"

// checkNewName returns the field errors of a new name of an account.
func checkNewName(ctx context.Context, q *sqlcgen.Queries, name string) ([]gen.FieldError, error) {
	if _, err := q.GetProviderAccount(ctx, name); err == nil {
		return []gen.FieldError{problem.Field("name", gen.NotUnique)}, nil
	} else if !db.IsNoRows(err) {
		return nil, fmt.Errorf("get provider account: %w", err)
	}
	used, err := q.AccountNameInHistory(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("look up the name in the records: %w", err)
	}
	if used {
		return []gen.FieldError{problem.FieldWithDetail("name", gen.NameInHistory,
			fmt.Sprintf("No account is called %s, but earlier runs, sessions, budgets, runners or computers that report usage still use the name. Choose another one.", name))}, nil
	}
	return nil, nil
}

// rename moves everything that names an account to its new name. Runs come
// first: a report locks its run before anything else, so it ends before the
// rename or reads the new name. The settings come next: a round that starts by
// itself locks them before it writes its models, so the rename waits here and
// then sees these models. The runs of the orchestrator come last: an action of
// the orchestrator holds its row and then takes the lock of the accounts, and a
// report locks its run and then the row. So the rename takes the row when it
// waits for nothing after it, and does not wait for it (NOWAIT).
func rename(ctx context.Context, q *sqlcgen.Queries, from, to string) error {
	steps := []struct {
		what string
		run  func() error
	}{
		{"the runs", func() error {
			return q.RenameRunsAccount(ctx, sqlcgen.RenameRunsAccountParams{OldName: from, NewName: to})
		}},
		{"the settings", func() error {
			return q.RenameSettingsAccount(ctx, sqlcgen.RenameSettingsAccountParams{OldName: from, NewName: to})
		}},
		// A change of a round locks its run first and then the round.
		{"the rounds of opinions", func() error { return q.LockRunningOpinionRounds(ctx) }},
		{"the models of the rounds", func() error {
			return q.RenameOpinionJobsAccount(ctx, sqlcgen.RenameOpinionJobsAccountParams{OldName: from, NewName: to})
		}},
		{"the open proposals of the orchestrator", func() error { return orchestrator.RenameAccount(ctx, q, from, to) }},
		{"the sessions", func() error {
			return q.RenameSessionsAccount(ctx, sqlcgen.RenameSessionsAccountParams{OldName: from, NewName: to})
		}},
		{"the pauses left under the new name", func() error { return q.DeleteLimitPausesOfAccount(ctx, to) }},
		{"the pauses", func() error {
			return q.RenameLimitPausesAccount(ctx, sqlcgen.RenameLimitPausesAccountParams{OldName: from, NewName: to})
		}},
		{"the budget", func() error {
			return q.RenameBudgetAccount(ctx, sqlcgen.RenameBudgetAccountParams{OldName: from, NewName: to})
		}},
		{"the runners", func() error {
			return q.RenameCapacitiesAccount(ctx, sqlcgen.RenameCapacitiesAccountParams{OldName: from, NewName: to})
		}},
		{"the workflows", func() error { return workflow.RenameAccount(ctx, q, from, to) }},
		{"the computers that report usage", func() error {
			return q.RenameReportersAccount(ctx, sqlcgen.RenameReportersAccountParams{OldName: from, NewName: to})
		}},
		{"the account", func() error {
			return q.RenameProviderAccount(ctx, sqlcgen.RenameProviderAccountParams{OldName: from, NewName: to})
		}},
		{"the runs of the orchestrator", func() error {
			if err := q.LockOrchestratorNamingAccount(ctx, from); err != nil {
				return err
			}
			return q.RenameOrchestratorAccount(ctx, sqlcgen.RenameOrchestratorAccountParams{OldName: from, NewName: to})
		}},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			return fmt.Errorf("rename %s: %w", s.what, err)
		}
	}
	return nil
}

// DeleteProviderAccount removes an account that no workflow and no setting names. An account on a runner
// is only removed with detach, which takes it off every runner in the same transaction.
func (h *Handlers) DeleteProviderAccount(ctx context.Context, req gen.DeleteProviderAccountRequestObject) (gen.DeleteProviderAccountResponseObject, error) {
	detach := req.Params.Detach != nil && *req.Params.Detach
	var runners []uuid.UUID
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		if _, err := q.GetProviderAccount(ctx, req.Name); err != nil {
			if db.IsNoRows(err) {
				return problem.ErrNotFound
			}
			return fmt.Errorf("get provider account: %w", err)
		}
		if !detach {
			n, err := q.CountCapacitiesOfAccount(ctx, req.Name)
			if err != nil {
				return fmt.Errorf("count capacities: %w", err)
			}
			if n > 0 {
				return problem.InvalidState(fmt.Sprintf("The account %s is on a runner and cannot be removed. Take it off the runners first", req.Name))
			}
		}
		workflows, err := q.ListWorkflowsNamingAccount(ctx, req.Name)
		if err != nil {
			return fmt.Errorf("list workflows naming the account: %w", err)
		}
		settings, err := q.SettingsNamingAccount(ctx, req.Name)
		if err != nil {
			return fmt.Errorf("list settings naming the account: %w", err)
		}
		if len(workflows)+len(settings) > 0 {
			return problem.Conflict(fmt.Sprintf("The account %s is named by %s. Choose another account there first", req.Name, strings.Join(append(settingNames(settings), workflowNames(workflows)...), ", ")))
		}
		if detach {
			if runners, err = q.DeleteCapacitiesOfAccount(ctx, req.Name); err != nil {
				return fmt.Errorf("delete capacities: %w", err)
			}
		}
		if err := q.DeleteProviderAccount(ctx, req.Name); err != nil {
			return fmt.Errorf("delete provider account: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, id := range runners {
		h.changed(ctx, id)
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner})
	return gen.DeleteProviderAccount204Response{}, nil
}

func settingNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, "the setting "+n)
	}
	return out
}

func workflowNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, "the workflow "+n)
	}
	return out
}

// AttachProviderAccount puts an account on a runner.
func (h *Handlers) AttachProviderAccount(ctx context.Context, req gen.AttachProviderAccountRequestObject) (gen.AttachProviderAccountResponseObject, error) {
	replace := req.Params.Replace != nil && *req.Params.Replace
	var out gen.ProviderAccountRunner
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		acc, err := q.GetProviderAccount(ctx, req.Name)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get provider account: %w", err)
		}
		ids, err := q.ShareRunnerIDs(ctx, []uuid.UUID{req.RunnerId})
		if err != nil {
			return fmt.Errorf("get runner: %w", err)
		}
		if len(ids) == 0 {
			return problem.ErrNotFound
		}
		if err := h.attach(ctx, q, req.RunnerId, provider.AgentType(acc.Family), acc.Name, acc.LoginName, replace); err != nil {
			return err
		}
		out, err = h.runnerOf(ctx, q, acc.Name, req.RunnerId)
		return err
	})
	if err != nil {
		return nil, err
	}
	// The account is on the runner now. A runner that is not connected, or too old to report its
	// sign-in, cannot be asked, and that is no error of this call: it reports when it connects.
	if h.hub != nil {
		// The runner learns its accounts first: a check before that would not cover the new one.
		h.hub.SyncAccounts(ctx, req.RunnerId)
		_ = h.hub.RequestSignInCheck(req.RunnerId)
		out.SignIn.Checking = h.checking(req.RunnerId)
	}
	h.changed(ctx, req.RunnerId)
	return gen.AttachProviderAccount200JSONResponse(out), nil
}

// attach puts an account on a runner. The first account of an agent type takes the default login of
// the program, every further one a login directory of its own, named after the first name of the account. With replace
// the account takes the default login from the one that holds it. When none holds it, it replaces the
// only account of the program on the runner.
func (h *Handlers) attach(ctx context.Context, q *sqlcgen.Queries, runnerID uuid.UUID, agentType, account, loginName string, replace bool) error {
	rows, err := q.ListTypeCapacities(ctx, sqlcgen.ListTypeCapacitiesParams{RunnerID: runnerID, AgentType: agentType})
	if err != nil {
		return fmt.Errorf("list the accounts of the runner: %w", err)
	}
	var mine, def *sqlcgen.ListTypeCapacitiesRow
	for i := range rows {
		if rows[i].Account != nil && *rows[i].Account == account {
			mine = &rows[i]
		}
		if rows[i].Login == "" {
			def = &rows[i]
		}
	}
	if mine != nil && (!replace || mine.Login == "") {
		if err := q.EnsureCapacitySlot(ctx, sqlcgen.EnsureCapacitySlotParams{RunnerID: runnerID, AgentType: agentType, Account: account}); err != nil {
			return fmt.Errorf("set the slots of the account: %w", err)
		}
		return nil
	}
	// moved is the capacity whose slots the account takes to the default login: its own, or the
	// one of the only account of the program, which it replaces.
	moved := mine
	if moved == nil && replace && def == nil && len(rows) == 1 && rows[0].Account != nil {
		moved = &rows[0]
	}
	if moved != nil {
		if err := q.DeleteCapacity(ctx, sqlcgen.DeleteCapacityParams{RunnerID: runnerID, AgentType: agentType, Account: *moved.Account}); err != nil {
			return fmt.Errorf("remove the account: %w", err)
		}
	}
	login, slots := "", int32(1)
	if moved != nil {
		slots = max(moved.Slots, 1)
	}
	switch {
	case def != nil && (replace || def.Account == nil):
		if err := q.ReplaceDefaultCapacityAccount(ctx, sqlcgen.ReplaceDefaultCapacityAccountParams{RunnerID: runnerID, AgentType: agentType, Account: account}); err != nil {
			return fmt.Errorf("replace the account: %w", err)
		}
		if moved != nil {
			if err := q.SetCapacitySlots(ctx, sqlcgen.SetCapacitySlotsParams{RunnerID: runnerID, AgentType: agentType, Account: account, Slots: slots}); err != nil {
				return fmt.Errorf("set the slots of the account: %w", err)
			}
		}
		return nil
	case replace || len(rows) == 0:
	case !provider.SeveralAccounts(agentType):
		return problem.InvalidState(fmt.Sprintf("The runner has the account %s for %s already. Replace it on purpose", deref(rows[0].Account), agentType))
	case h.outdated(runnerID):
		return problem.InvalidState("The runner is too old for a second account. Update the runner first")
	default:
		login = loginName
	}
	if moved == nil {
		if err := roomForAccount(ctx, q, runnerID); err != nil {
			return err
		}
	}
	if err := q.InsertCapacity(ctx, sqlcgen.InsertCapacityParams{RunnerID: runnerID, AgentType: agentType, Slots: slots, Account: account, Login: login}); err != nil {
		return fmt.Errorf("add the account: %w", err)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// roomForAccount refuses one more account on a runner that holds as many as the protocol and the
// runner form carry.
func roomForAccount(ctx context.Context, q *sqlcgen.Queries, runnerID uuid.UUID) error {
	rows, err := q.ListRunnerCapacities(ctx, []uuid.UUID{runnerID})
	if err != nil {
		return fmt.Errorf("list runner capacities: %w", err)
	}
	if len(rows) >= wire.MaxAccounts {
		return problem.InvalidState(fmt.Sprintf("The runner holds %d accounts already, the most it can. Take one off first", wire.MaxAccounts))
	}
	return nil
}

// runnerOf returns the account on one runner.
func (h *Handlers) runnerOf(ctx context.Context, q *sqlcgen.Queries, account string, runnerID uuid.UUID) (gen.ProviderAccountRunner, error) {
	rows, err := q.ListAccountRunners(ctx)
	if err != nil {
		return gen.ProviderAccountRunner{}, fmt.Errorf("list account runners: %w", err)
	}
	for _, r := range rows {
		if r.Account == account && r.RunnerID == runnerID {
			return gen.ProviderAccountRunner{
				RunnerId: r.RunnerID, RunnerName: r.RunnerName, AgentType: gen.AgentType(r.AgentType), Slots: int(r.Slots),
				SignIn:        signIn(r.SignInState, r.SignInKind, r.SignInEndsAt, r.SignInReason, r.SignInCheckedAt),
				SignInCommand: command(r.AgentType, r.Login),
			}, nil
		}
	}
	return gen.ProviderAccountRunner{}, errors.New("the capacity is gone")
}

// DetachProviderAccount takes an account off a runner.
func (h *Handlers) DetachProviderAccount(ctx context.Context, req gen.DetachProviderAccountRequestObject) (gen.DetachProviderAccountResponseObject, error) {
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		acc, err := q.GetProviderAccount(ctx, req.Name)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get provider account: %w", err)
		}
		agentType := provider.AgentType(acc.Family)
		rows, err := q.ListTypeCapacities(ctx, sqlcgen.ListTypeCapacitiesParams{RunnerID: req.RunnerId, AgentType: agentType})
		if err != nil {
			return fmt.Errorf("list the accounts of the runner: %w", err)
		}
		if !slices.ContainsFunc(rows, func(r sqlcgen.ListTypeCapacitiesRow) bool { return deref(r.Account) == acc.Name }) {
			return problem.ErrNotFound
		}
		return q.DeleteCapacity(ctx, sqlcgen.DeleteCapacityParams{RunnerID: req.RunnerId, AgentType: agentType, Account: acc.Name})
	})
	if err != nil {
		return nil, err
	}
	h.changed(ctx, req.RunnerId)
	return gen.DetachProviderAccount204Response{}, nil
}

type tokens map[string]int64

func (t tokens) of(name string) int64 { return t[name] }

func (h *Handlers) tokensSince(ctx context.Context, q *sqlcgen.Queries, since time.Time) (tokens, error) {
	rows, err := q.AccountTokensSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("sum the tokens since %s: %w", since.Format(time.RFC3339), err)
	}
	out := make(tokens, len(rows))
	for _, r := range rows {
		out[r.Account] = r.Tokens
	}
	return out, nil
}

// thinkingLevelsOf returns the thinking levels of every agent type for the API.
func thinkingLevelsOf() map[string][]gen.ThinkingLevel {
	all := provider.AllThinkingLevels()
	out := make(map[string][]gen.ThinkingLevel, len(all))
	for k, levels := range all {
		list := make([]gen.ThinkingLevel, 0, len(levels))
		for _, l := range levels {
			list = append(list, gen.ThinkingLevel(l))
		}
		out[k] = list
	}
	return out
}

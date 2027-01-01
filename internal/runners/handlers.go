// SPDX-License-Identifier: Elastic-2.0

// Package runners serves the runners: the machines that run agent sessions.
// The connection a runner keeps is a later step.
package runners

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhours"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/token"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// Handlers implements the runner operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	bus  events.Bus
	hub  Hub
	// deleter deletes a runner with everything that belongs to it.
	deleter Deleter
	// usage keeps the samples of the hosts of the runners.
	usage *usagestore.Store
	// newToken makes a token and its hash.
	newToken func() (string, []byte, error)
	// now is the clock the hours of a runner count on, the one of the engine.
	now func() time.Time
}

// Hub is what the handlers need of the runner hub: which runners are connected
// and a way to end a connection. A nil hub means no runner is ever connected.
type Hub interface {
	Connected() []engine.ConnectedRunner
	Drop(runnerID uuid.UUID)
	// RunnerMetrics is the latest sample of a connected runner.
	RunnerMetrics(runnerID uuid.UUID) (runnerhub.RunnerMetrics, bool)
}

// Deleter deletes a runner. The engine is one.
type Deleter interface {
	DeleteRunner(ctx context.Context, id uuid.UUID, discardUnpushed bool) error
}

// SetDeleter sets the engine that deletes runners. Call it before the handlers serve.
func (h *Handlers) SetDeleter(d Deleter) { h.deleter = d }

// accountSyncer is a hub that tells a runner about a change of its accounts.
type accountSyncer interface {
	SyncAccounts(ctx context.Context, runnerID uuid.UUID)
}

// SetHub sets the runner hub. Call it before the handlers serve.
func (h *Handlers) SetHub(hub Hub) { h.hub = hub }

// connected reports which runners have a live connection.
func (h *Handlers) connected() map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	if h.hub != nil {
		for _, c := range h.hub.Connected() {
			out[c.ID] = true
		}
	}
	return out
}

// metrics is the latest sample of a runner, or nil. Only a connected runner has one.
func (h *Handlers) metrics(id uuid.UUID) *gen.RunnerMetrics {
	if h.hub == nil {
		return nil
	}
	m, ok := h.hub.RunnerMetrics(id)
	if !ok {
		return nil
	}
	s := m.Sample
	return &gen.RunnerMetrics{
		SampledAt: m.At, CpuPercent: s.CPUPercent,
		MemoryUsedBytes: s.MemoryUsedBytes, MemoryTotalBytes: s.MemoryTotalBytes,
		DiskUsedBytes: s.DiskUsedBytes, DiskTotalBytes: s.DiskTotalBytes, UptimeSeconds: s.UptimeSeconds,
	}
}

// NewHandlers returns the handlers on a pool. now is the clock of the engine; nil is time.Now.
func NewHandlers(pool *pgxpool.Pool, bus events.Bus, now func() time.Time) *Handlers {
	if bus == nil {
		bus = events.Discard{}
	}
	if now == nil {
		now = time.Now
	}
	return &Handlers{pool: pool, bus: bus, usage: usagestore.New(pool), newToken: token.Generate, now: now}
}

func toAPI(r sqlcgen.RunnersPublic, capacities []sqlcgen.RunnerCapacity, connected bool, metrics *gen.RunnerMetrics, checking bool, work sqlcgen.CountLiveWorkByRunnerRow, projects []gen.RunnerProjectRefusal) gen.Runner {
	types := make([]gen.AgentType, 0, len(r.AgentTypes))
	for _, t := range r.AgentTypes {
		types = append(types, gen.AgentType(t))
	}
	capacity := make([]gen.RunnerCapacityState, 0, len(capacities))
	for _, c := range capacities {
		state := gen.RunnerCapacityState{AgentType: gen.AgentType(c.AgentType), Slots: int(c.Slots), Account: c.Account}
		state.SignIn, state.SignInCommand = provider.SignIn(r.LastSeenAt != nil, r.AgentTypes, c.AgentType, c.Login, checking, c.SignInState, c.SignInKind, c.SignInEndsAt, c.SignInReason, c.SignInCheckedAt)
		capacity = append(capacity, state)
	}
	problems := r.Problems
	if problems == nil {
		problems = []string{}
	}
	var refused *gen.RunnerRefusal
	if r.RefusedReason != nil && r.RefusedUntil != nil {
		refused = &gen.RunnerRefusal{Reason: *r.RefusedReason, Until: *r.RefusedUntil}
	}
	var refusedProjects *[]gen.RunnerProjectRefusal
	if len(projects) > 0 {
		refusedProjects = &projects
	}
	var notReady *gen.RunnerNotReady
	if r.NotReadyCause != nil && r.NotReadyReason != nil && r.NotReadySince != nil {
		notReady = &gen.RunnerNotReady{Cause: gen.RunnerNotReadyCause(*r.NotReadyCause), Reason: *r.NotReadyReason, Since: *r.NotReadySince}
	}
	var box *gen.RunnerBoundary
	if r.BoundaryState != nil {
		box = &gen.RunnerBoundary{State: gen.RunnerBoundaryState(*r.BoundaryState), Reason: r.BoundaryReason}
	}
	var platform *gen.RunnerPlatform
	if r.Platform != nil {
		platform = new(gen.RunnerPlatform(*r.Platform))
	}
	return gen.Runner{
		Boundary: box, Platform: platform,
		Hours: hoursToAPI(r.Hours), OutsideHoursUntil: r.OutsideHoursUntil,
		Id: r.ID, Name: r.Name, Enabled: r.Enabled, ReadAccess: r.ReadAccess, Priority: int(r.Priority),
		Connected: connected, LiveRuns: int(work.LiveRuns), LiveChecks: int(work.LiveChecks), LastSeenAt: r.LastSeenAt, Version: r.Version,
		AgentTypes: &types, Capacity: capacity, Problems: problems, Refused: refused, RefusedProjects: refusedProjects, NotReady: notReady, Metrics: metrics,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// capacities loads the capacity rows of runners, grouped by runner.
func capacities(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]sqlcgen.RunnerCapacity, error) {
	rows, err := q.ListRunnerCapacities(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list runner capacities: %w", err)
	}
	out := make(map[uuid.UUID][]sqlcgen.RunnerCapacity)
	for _, r := range rows {
		out[r.RunnerID] = append(out[r.RunnerID], sqlcgen.RunnerCapacity{
			RunnerID: r.RunnerID, AgentType: r.AgentType, Slots: r.Slots, Account: r.Account, Login: r.Login,
			SignInState: r.SignInState, SignInKind: r.SignInKind, SignInEndsAt: r.SignInEndsAt, SignInReason: r.SignInReason, SignInCheckedAt: r.SignInCheckedAt,
		})
	}
	return out, nil
}

// refusedProjects loads the projects runners get no run of now, grouped by runner.
func refusedProjects(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]gen.RunnerProjectRefusal, error) {
	rows, err := q.ListRunnerRefusedProjects(ctx, sqlcgen.ListRunnerRefusedProjectsParams{RunnerIds: ids, Now: time.Now()})
	if err != nil {
		return nil, fmt.Errorf("list refused projects: %w", err)
	}
	out := make(map[uuid.UUID][]gen.RunnerProjectRefusal)
	for _, r := range rows {
		out[r.RunnerID] = append(out[r.RunnerID], gen.RunnerProjectRefusal{ProjectId: r.ProjectID, ProjectName: r.ProjectName, Reason: r.Reason, Until: r.RefusedUntil})
	}
	return out, nil
}

// liveWork counts the work runners have left, by runner.
func liveWork(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID]sqlcgen.CountLiveWorkByRunnerRow, error) {
	rows, err := q.CountLiveWorkByRunner(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("count the live work of runners: %w", err)
	}
	out := make(map[uuid.UUID]sqlcgen.CountLiveWorkByRunnerRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// hoursToAPI reads stored hours. Stored hours that cannot be read are shown as none.
func hoursToAPI(raw json.RawMessage) *gen.RunnerHours {
	var out *gen.RunnerHours
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// hoursWrite is what a write says about the hours of a runner.
type hoursWrite struct {
	// keep is true for a write that leaves the hours out.
	keep bool
	// hours are the new ones, nil to remove them.
	hours *runnerhours.Hours
}

// setHours writes the hours of a runner and until when it is outside them, so that the answer is
// right at once. A write that keeps the hours computes the time again from the stored ones.
func (h *Handlers) setHours(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, w hoursWrite) error {
	stored, err := q.GetRunnerHours(ctx, id)
	if err != nil {
		return fmt.Errorf("get the hours of the runner: %w", err)
	}
	next := w.hours
	if w.keep {
		if next, err = runnerhours.Parse(stored); err != nil {
			return err
		}
	}
	if len(stored) == 0 && next == nil {
		return nil
	}
	params := sqlcgen.SetRunnerHoursParams{ID: id, ReadHours: stored, Now: h.now()}
	if next != nil {
		if params.Hours, err = json.Marshal(next); err != nil {
			return fmt.Errorf("encode the hours: %w", err)
		}
		params.OutsideHoursUntil = next.ClosedUntil(params.Now)
	}
	if _, err := q.SetRunnerHours(ctx, params); err != nil {
		return fmt.Errorf("set the hours of the runner: %w", err)
	}
	return nil
}

// validate checks what the schema cannot: one capacity per account, a known time zone and no
// weekday twice in a window. It returns what the write says about the hours.
func validate(body *gen.RunnerWrite) (hoursWrite, error) {
	var fields []gen.FieldError
	out := hoursWrite{keep: len(body.Hours) == 0}
	if !out.keep {
		if err := json.Unmarshal(body.Hours, &out.hours); err != nil {
			fields = append(fields, problem.Field("hours", gen.InvalidFormat))
		} else if out.hours != nil {
			fields = append(fields, out.hours.Validate("hours")...)
		}
	}
	seen := map[string]bool{}
	for i, c := range body.Capacity {
		key := string(c.AgentType)
		if c.Account != nil {
			key += "/" + *c.Account
		}
		if seen[key] {
			fields = append(fields, problem.Field(fmt.Sprintf("capacity[%d].agent_type", i), gen.NotUnique))
		}
		seen[key] = true
	}
	if len(fields) > 0 {
		return hoursWrite{}, problem.Invalid(fields...)
	}
	return out, nil
}

// writeCapacities stores the capacities of a runner. A capacity keeps its account and its login:
// accounts are put on and replaced on the Providers page, not here. An entry that names no account
// stands for the only account of its program. The capacity of the default login stays with its
// account only when that has a row of the family of its program. A new capacity, and one without
// such an account, takes the only account of the family of its program, and has no account when
// there is none or several. No account is made here. A new capacity with 0 slots is off and is left
// out, unless storeOff asks for it. The caller holds the lock of the provider accounts.
func writeCapacities(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, list []gen.RunnerCapacity, storeOff bool) error {
	existing, err := q.ListRunnerCapacities(ctx, []uuid.UUID{id})
	if err != nil {
		return fmt.Errorf("list runner capacities: %w", err)
	}
	have := map[string][]sqlcgen.ListRunnerCapacitiesRow{}
	for _, e := range existing {
		have[e.AgentType] = append(have[e.AgentType], e)
	}
	types := make([]string, 0, len(list))
	slots := make([]int32, 0, len(list))
	// An empty account is stored as none.
	accounts := make([]string, 0, len(list))
	logins := make([]string, 0, len(list))
	keep := make([]string, 0, len(list))
	// The capacities of a default login that change their account.
	var changed []sqlcgen.SetDefaultCapacityAccountParams
	var fields []gen.FieldError
	for i, c := range list {
		agentType := string(c.AgentType)
		rows := have[agentType]
		var stored *sqlcgen.ListRunnerCapacitiesRow
		switch {
		case c.Account != nil:
			j := slices.IndexFunc(rows, func(r sqlcgen.ListRunnerCapacitiesRow) bool { return r.Account != nil && *r.Account == *c.Account })
			if j < 0 {
				fields = append(fields, problem.FieldWithDetail(fmt.Sprintf("capacity[%d].account", i), gen.InvalidFormat,
					fmt.Sprintf("The runner has no account %s for %s. Put it on the runner first.", *c.Account, agentType)))
				continue
			}
			stored = &rows[j]
		case len(rows) == 1:
			stored = &rows[0]
		case len(rows) > 1:
			names := make([]string, 0, len(rows))
			for _, r := range rows {
				if r.Account != nil {
					names = append(names, *r.Account)
				}
			}
			fields = append(fields, problem.FieldWithDetail(fmt.Sprintf("capacity[%d].account", i), gen.Required,
				fmt.Sprintf("The runner has several accounts for %s: %s. Name one.", agentType, strings.Join(names, ", "))))
			continue
		}
		if stored == nil && c.Slots == 0 && !storeOff {
			continue
		}
		account, login := "", ""
		if stored != nil {
			login = stored.Login
			if stored.Account != nil {
				family, err := q.GetProviderAccountFamily(ctx, *stored.Account)
				if err != nil && !db.IsNoRows(err) {
					return fmt.Errorf("get provider account: %w", err)
				}
				if login != "" || (err == nil && provider.Fits(agentType, family)) {
					account = *stored.Account
				}
			}
		}
		if account == "" {
			if account, err = onlyAccount(ctx, q, agentType); err != nil {
				return err
			}
		}
		if stored != nil && login == "" && deref(stored.Account) != account {
			changed = append(changed, sqlcgen.SetDefaultCapacityAccountParams{RunnerID: id, AgentType: agentType, Account: account})
		}
		// Two entries can name one capacity in two ways: by its account and by leaving it out.
		if slices.Contains(keep, agentType+"/"+account) {
			fields = append(fields, problem.FieldWithDetail(fmt.Sprintf("capacity[%d].agent_type", i), gen.NotUnique,
				fmt.Sprintf("Another entry names the same account of %s already.", agentType)))
			continue
		}
		types = append(types, agentType)
		slots = append(slots, int32(c.Slots)) //nolint:gosec // The schema limits slots to 50.
		accounts = append(accounts, account)
		logins = append(logins, login)
		keep = append(keep, agentType+"/"+account)
	}
	if len(fields) > 0 {
		return &problem.Error{Code: gen.ValidationFailed, Status: http.StatusUnprocessableEntity, Title: "The accounts of the capacities do not fit the runner", Fields: fields}
	}
	// A capacity that stays is updated in place, so it keeps the sign-in state the runner reported.
	for _, p := range changed {
		if err := q.SetDefaultCapacityAccount(ctx, p); err != nil {
			return fmt.Errorf("set capacity account: %w", err)
		}
	}
	if err := q.DeleteRunnerCapacities(ctx, sqlcgen.DeleteRunnerCapacitiesParams{RunnerID: id, Keep: keep}); err != nil {
		return fmt.Errorf("delete runner capacities: %w", err)
	}
	if err := q.InsertRunnerCapacities(ctx, sqlcgen.InsertRunnerCapacitiesParams{RunnerID: id, AgentTypes: types, Slots: slots, Accounts: accounts, Logins: logins}); err != nil {
		return fmt.Errorf("insert runner capacities: %w", err)
	}
	return nil
}

func int32Of(n *int) *int32 {
	if n == nil {
		return nil
	}
	v := int32(*n) //nolint:gosec // The schema limits the runner priority to -100 to 100.
	return &v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// AddCapacities adds the capacities of the agent types the runner has none of, each with the
// account writeCapacities would give it. A capacity that exists is not touched.
func AddCapacities(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, list []gen.RunnerCapacity) error {
	existing, err := q.ListRunnerCapacities(ctx, []uuid.UUID{id})
	if err != nil {
		return fmt.Errorf("list runner capacities: %w", err)
	}
	have := make(map[string]bool, len(existing))
	for _, e := range existing {
		have[e.AgentType] = true
	}
	var types, accounts []string
	var slots []int32
	for _, c := range list {
		agentType := string(c.AgentType)
		if have[agentType] {
			continue
		}
		account, err := onlyAccount(ctx, q, agentType)
		if err != nil {
			return err
		}
		types = append(types, agentType)
		accounts = append(accounts, account)
		slots = append(slots, int32(c.Slots)) //nolint:gosec // The schema limits slots to 50.
	}
	if len(types) == 0 {
		return nil
	}
	if err := q.InsertRunnerCapacities(ctx, sqlcgen.InsertRunnerCapacitiesParams{RunnerID: id, AgentTypes: types, Slots: slots, Accounts: accounts, Logins: make([]string, len(types))}); err != nil {
		return fmt.Errorf("insert runner capacities: %w", err)
	}
	return nil
}

// AddAccounts puts the accounts a list names on a runner, each with the slots of the list. The first
// one of a program takes its default login, every further one a login directory of its own. An
// account the runner has is not touched. The caller holds the lock of the provider accounts.
func AddAccounts(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, list []gen.RunnerCapacity) error {
	existing, err := q.ListRunnerCapacities(ctx, []uuid.UUID{id})
	if err != nil {
		return fmt.Errorf("list runner capacities: %w", err)
	}
	have := map[string]bool{}
	for _, e := range existing {
		have[e.AgentType] = true
		have[e.AgentType+"/"+deref(e.Account)] = true
	}
	p := sqlcgen.InsertRunnerCapacitiesParams{RunnerID: id}
	for _, c := range list {
		agentType, account := string(c.AgentType), deref(c.Account)
		if account == "" || have[agentType+"/"+account] {
			continue
		}
		login := ""
		if have[agentType] {
			if login, err = q.GetProviderAccountLogin(ctx, account); err != nil {
				return fmt.Errorf("get the login of a provider account: %w", err)
			}
		}
		have[agentType], have[agentType+"/"+account] = true, true
		p.AgentTypes, p.Slots = append(p.AgentTypes, agentType), append(p.Slots, int32(c.Slots)) //nolint:gosec // The schema limits slots to 50.
		p.Accounts, p.Logins = append(p.Accounts, account), append(p.Logins, login)
	}
	if len(p.Accounts) == 0 {
		return nil
	}
	if err := q.InsertRunnerCapacities(ctx, p); err != nil {
		return fmt.Errorf("insert runner capacities: %w", err)
	}
	return nil
}

// onlyAccount returns the account of the family of a program when there is exactly one, else "".
func onlyAccount(ctx context.Context, q *sqlcgen.Queries, agentType string) (string, error) {
	names, err := q.ListAccountNamesOfFamily(ctx, provider.DefaultFamily(agentType))
	if err != nil {
		return "", fmt.Errorf("list the accounts of %s: %w", agentType, err)
	}
	if len(names) != 1 {
		return "", nil
	}
	return names[0], nil
}

// noStore marks an answer that carries a token: no cache may keep it.
func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

// createdWithToken is the answer of a created runner. It is not cached.
type createdWithToken struct {
	gen.CreateRunner201JSONResponse
}

func (r createdWithToken) VisitCreateRunnerResponse(w http.ResponseWriter) error {
	noStore(w)
	return r.CreateRunner201JSONResponse.VisitCreateRunnerResponse(w)
}

// rotatedWithToken is the answer of a rotated token. It is not cached.
type rotatedWithToken struct {
	gen.RotateRunnerToken200JSONResponse
}

func (r rotatedWithToken) VisitRotateRunnerTokenResponse(w http.ResponseWriter) error {
	noStore(w)
	return r.RotateRunnerToken200JSONResponse.VisitRotateRunnerTokenResponse(w)
}

// Slots is the number of slots of one capacity a runner has.
type Slots struct {
	AgentType gen.AgentType `json:"agent_type"`
	Account   *string       `json:"account"`
	Slots     int           `json:"slots"`
}

// ChangeIn pauses or resumes a runner and sets slots inside the transaction of
// q. It adds and removes no capacity and gives none an account, unlike a
// replace. The caller runs Changed after the commit.
func ChangeIn(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, enabled *bool, slots []Slots) error {
	if enabled != nil {
		if _, err := q.SetRunnerEnabled(ctx, sqlcgen.SetRunnerEnabledParams{ID: id, Enabled: *enabled}); db.IsNoRows(err) {
			return problem.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("enable or disable runner: %w", err)
		}
	}
	for _, c := range slots {
		n, err := q.SetRunnerSlots(ctx, sqlcgen.SetRunnerSlotsParams{
			RunnerID: id, AgentType: string(c.AgentType), Account: c.Account,
			Slots: int32(c.Slots), //nolint:gosec // The schema limits slots to 50.
		})
		if err != nil {
			return fmt.Errorf("set the slots: %w", err)
		}
		if n == 0 {
			return problem.ErrNotFound
		}
	}
	return nil
}

// Changed publishes the change of a runner after the commit.
func (h *Handlers) Changed(id uuid.UUID) {
	h.bus.Publish(events.Event{Kind: events.KindRunner, ID: id})
}

// Read loads one runner with its capacities through the view without the hash.
func (h *Handlers) Read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Runner, error) {
	row, err := q.GetRunner(ctx, id)
	if db.IsNoRows(err) {
		return gen.Runner{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Runner{}, fmt.Errorf("get runner: %w", err)
	}
	caps, err := capacities(ctx, q, []uuid.UUID{id})
	if err != nil {
		return gen.Runner{}, err
	}
	work, err := liveWork(ctx, q, []uuid.UUID{id})
	if err != nil {
		return gen.Runner{}, err
	}
	refused, err := refusedProjects(ctx, q, []uuid.UUID{id})
	if err != nil {
		return gen.Runner{}, err
	}
	return toAPI(row, caps[id], h.connected()[id], h.metrics(id), h.checking(id), work[id], refused[id]), nil
}

// ListRunners returns a page of runners ordered by name.
func (h *Handlers) ListRunners(ctx context.Context, req gen.ListRunnersRequestObject) (gen.ListRunnersResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	q := sqlcgen.New(h.pool)
	rows, err := q.ListRunners(ctx, sqlcgen.ListRunnersParams{AfterName: name, AfterID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.RunnersPublic) page.Cursor { return page.Cursor{Name: r.Name, ID: r.ID} })
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	caps, err := capacities(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	work, err := liveWork(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	refused, err := refusedProjects(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	items := make([]gen.Runner, 0, len(rows))
	live := h.connected()
	for _, r := range rows {
		var m *gen.RunnerMetrics
		if live[r.ID] {
			m = h.metrics(r.ID)
		}
		items = append(items, toAPI(r, caps[r.ID], live[r.ID], m, h.checking(r.ID), work[r.ID], refused[r.ID]))
	}
	return gen.ListRunners200JSONResponse{Items: items, NextCursor: next}, nil
}

// RegisterParams is what a new runner needs.
type RegisterParams struct {
	Name       string
	Enabled    bool
	ReadAccess bool
	// Priority is the runner priority. Nil is 0.
	Priority *int
	Capacity []gen.RunnerCapacity
	// StoreOff stores a capacity with 0 slots too. The setup of a host
	// sets it: the person chose the program and signs in to it before raising the slots.
	StoreOff bool
	// NewToken makes a token and its hash. It defaults to token.Generate.
	NewToken func() (string, []byte, error)
}

// Register makes a runner with its capacities and returns its ID and its token,
// which is not stored in clear. Call it inside a transaction.
func Register(ctx context.Context, q *sqlcgen.Queries, p RegisterParams) (uuid.UUID, string, error) {
	newToken := p.NewToken
	if newToken == nil {
		newToken = token.Generate
	}
	tok, hash, err := newToken()
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("make runner token: %w", err)
	}
	// Before the runner row is written: AttachProviderAccount takes this lock first and then the row.
	if err := q.LockProviderAccounts(ctx); err != nil {
		return uuid.Nil, "", fmt.Errorf("lock provider accounts: %w", err)
	}
	id, err := q.CreateRunner(ctx, sqlcgen.CreateRunnerParams{
		Name: p.Name, Enabled: p.Enabled, ReadAccess: p.ReadAccess, TokenHash: hash, Priority: int32Of(p.Priority),
	})
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("create runner: %w", err)
	}
	if err := writeCapacities(ctx, q, id, p.Capacity, p.StoreOff); err != nil {
		return uuid.Nil, "", err
	}
	return id, tok, nil
}

// RotateToken replaces the token of a runner and returns the new one. The old
// token stops working. It returns problem.ErrNotFound for an unknown runner.
func RotateToken(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, newToken func() (string, []byte, error)) (string, error) {
	if newToken == nil {
		newToken = token.Generate
	}
	tok, hash, err := newToken()
	if err != nil {
		return "", fmt.Errorf("make runner token: %w", err)
	}
	if _, err := q.SetRunnerTokenHash(ctx, sqlcgen.SetRunnerTokenHashParams{ID: id, TokenHash: hash}); db.IsNoRows(err) {
		return "", problem.ErrNotFound
	} else if err != nil {
		return "", fmt.Errorf("set runner token: %w", err)
	}
	return tok, nil
}

// CreateRunner registers a runner and returns its token once.
func (h *Handlers) CreateRunner(ctx context.Context, req gen.CreateRunnerRequestObject) (gen.CreateRunnerResponseObject, error) {
	hours, err := validate(req.Body)
	if err != nil {
		return nil, err
	}
	var out gen.Runner
	var tok string
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		id, t, err := Register(ctx, q, RegisterParams{
			Name: req.Body.Name, Enabled: req.Body.Enabled, ReadAccess: req.Body.ReadAccess,
			Priority: req.Body.Priority, Capacity: req.Body.Capacity, NewToken: h.newToken,
		})
		if err != nil {
			return err
		}
		tok = t
		// A new runner that leaves the hours out has none.
		if hours.hours != nil {
			if err := h.setHours(ctx, q, id, hours); err != nil {
				return err
			}
		}
		out, err = h.Read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner, ID: out.Id})
	return createdWithToken{gen.CreateRunner201JSONResponse{Runner: out, Token: tok}}, nil
}

// GetRunner returns one runner.
func (h *Handlers) GetRunner(ctx context.Context, req gen.GetRunnerRequestObject) (gen.GetRunnerResponseObject, error) {
	out, err := h.Read(ctx, sqlcgen.New(h.pool), req.RunnerId)
	if err != nil {
		return nil, err
	}
	return gen.GetRunner200JSONResponse(out), nil
}

// ReplaceRunner changes name, capacity and enabled.
func (h *Handlers) ReplaceRunner(ctx context.Context, req gen.ReplaceRunnerRequestObject) (gen.ReplaceRunnerResponseObject, error) {
	hours, err := validate(req.Body)
	if err != nil {
		return nil, err
	}
	var out gen.Runner
	var gained bool
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		// First, so that no family changes under the check, and before the runner row, as in AttachProviderAccount.
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		id, err := q.UpdateRunner(ctx, sqlcgen.UpdateRunnerParams{
			ID: req.RunnerId, Name: req.Body.Name, Enabled: req.Body.Enabled, ReadAccess: req.Body.ReadAccess,
			Priority: int32Of(req.Body.Priority),
		})
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("update runner: %w", err)
		}
		if err := h.setHours(ctx, q, id, hours); err != nil {
			return err
		}
		before, err := q.ListRunnerCapacities(ctx, []uuid.UUID{id})
		if err != nil {
			return fmt.Errorf("list runner capacities: %w", err)
		}
		if err := writeCapacities(ctx, q, id, req.Body.Capacity, false); err != nil {
			return err
		}
		out, err = h.Read(ctx, q, id)
		if err != nil {
			return err
		}
		had := make([]sqlcgen.RunnerCapacity, 0, len(before))
		for _, c := range before {
			had = append(had, sqlcgen.RunnerCapacity{AgentType: c.AgentType, Account: c.Account})
		}
		gained = gainedAccount(had, out.Capacity)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// After the commit, so that the answer of the runner finds the capacity.
	if gained {
		h.askSignIn(&out)
	}
	if hub, ok := h.hub.(accountSyncer); ok {
		hub.SyncAccounts(ctx, out.Id)
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner, ID: out.Id})
	return gen.ReplaceRunner200JSONResponse(out), nil
}

// RotateRunnerToken replaces the token. The old one stops working.
func (h *Handlers) RotateRunnerToken(ctx context.Context, req gen.RotateRunnerTokenRequestObject) (gen.RotateRunnerTokenResponseObject, error) {
	tok, hash, err := h.newToken()
	if err != nil {
		return nil, fmt.Errorf("make runner token: %w", err)
	}
	q := sqlcgen.New(h.pool)
	id, err := q.SetRunnerTokenHash(ctx, sqlcgen.SetRunnerTokenHashParams{ID: req.RunnerId, TokenHash: hash})
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set runner token: %w", err)
	}
	out, err := h.Read(ctx, q, id)
	if err != nil {
		return nil, err
	}
	// The runner connects again with the new token and is refused with the old one.
	if h.hub != nil {
		h.hub.Drop(id)
	}
	h.bus.Publish(events.Event{Kind: events.KindRunner, ID: out.Id})
	return rotatedWithToken{gen.RotateRunnerToken200JSONResponse{Runner: out, Token: tok}}, nil
}

// DeleteRunner deletes a runner and ends its connection.
func (h *Handlers) DeleteRunner(ctx context.Context, req gen.DeleteRunnerRequestObject) (gen.DeleteRunnerResponseObject, error) {
	discard := req.Params.DiscardUnpushed != nil && *req.Params.DiscardUnpushed
	if err := h.deleter.DeleteRunner(ctx, req.RunnerId, discard); err != nil {
		return nil, err
	}
	if h.hub != nil {
		h.hub.Drop(req.RunnerId)
	}
	return gen.DeleteRunner204Response{}, nil
}

// AccountOf returns the account that a program would sign in with: the named one, or the only one of
// its family. When there is none, sentence says why.
func AccountOf(ctx context.Context, q *sqlcgen.Queries, agentType string, named *string) (account, sentence string, err error) {
	if named == nil {
		if account, err = onlyAccount(ctx, q, agentType); err != nil {
			return "", "", err
		}
		if account == "" {
			return "", "There is not exactly one account for " + agentType + ", so name one.", nil
		}
		return account, "", nil
	}
	family, err := q.GetProviderAccountFamily(ctx, *named)
	switch {
	case db.IsNoRows(err):
		return "", "There is no account " + *named + ".", nil
	case err != nil:
		return "", "", fmt.Errorf("get provider account: %w", err)
	case !provider.Fits(agentType, family):
		return "", "The account " + *named + " is not one for " + agentType + ".", nil
	}
	return *named, "", nil
}

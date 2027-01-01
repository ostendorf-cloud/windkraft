// SPDX-License-Identifier: Elastic-2.0

package rentals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
)

// unprocessable is a request that has the right form and cannot be met.
func unprocessable(title string, fields ...gen.FieldError) error {
	return &problem.Error{Code: gen.ValidationFailed, Status: http.StatusUnprocessableEntity, Title: title, Fields: fields}
}

// readOffer prices a server type and turns what the cloud does not sell into a refusal.
func (s *Service) readOffer(ctx context.Context, serverType, location string) (offer, error) {
	o, err := s.cloud.offer(ctx, serverType, location)
	if errors.Is(err, errNoOffer) {
		_, sentence, _ := strings.Cut(err.Error(), ": ")
		return o, unprocessable("Hetzner does not offer this server", problem.FieldWithDetail("server_type", gen.InvalidFormat, sentence+"."))
	}
	if err != nil {
		return o, s.cloudProblem(ctx, err)
	}
	return o, nil
}

func (s *Service) cloudProblem(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.logger.WarnContext(ctx, "call the Hetzner Cloud", slog.Any("error", err))
	return problem.Conflict(cloudSentence(err))
}

// GetRentalOffer prices a rental.
func (s *Service) GetRentalOffer(ctx context.Context, req gen.GetRentalOfferRequestObject) (gen.GetRentalOfferResponseObject, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	o, err := s.readOffer(ctx, req.Params.ServerType, req.Params.Location)
	if err != nil {
		return nil, err
	}
	return gen.GetRentalOffer200JSONResponse{
		ServerType: o.serverType, Location: o.location, Hours: req.Params.Hours, Cores: o.cores, MemoryGb: o.memoryGB, Currency: o.currency,
		ServerPriceHourly: amount(o.serverHourly), ServerPriceMonthly: amount(o.serverMonthly),
		Ipv4PriceHourly: amount(o.ipv4Hourly), Ipv4PriceMonthly: amount(o.ipv4Monthly),
		HighestCost: amount(o.highest(req.Params.Hours)),
	}, nil
}

func amount(r *big.Rat) float64 {
	f, _ := r.Float64()
	return roundAmount(f)
}

func roundAmount(f float64) float64 { return math.Round(f*1e6) / 1e6 }

// ListRentals returns a page of rentals, the newest first.
func (s *Service) ListRentals(ctx context.Context, req gen.ListRentalsRequestObject) (gen.ListRentalsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListRentalsParams{PageSize: page.Fetch(size)}
	if req.Params.State != nil {
		state := string(*req.Params.State)
		p.State = &state
	}
	if _, id := cursor.After(); id != uuid.Nil {
		p.BeforeID = &id
	}
	q := sqlcgen.New(s.pool)
	list, err := q.ListRentals(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list rentals: %w", err)
	}
	list, next := page.Cut(list, size, func(r sqlcgen.ListRentalsRow) page.Cursor { return page.Cursor{ID: r.ID} })
	rows := make([]sqlcgen.GetRentalRow, len(list))
	for i, r := range list {
		rows[i] = sqlcgen.GetRentalRow(r)
	}
	items, err := s.rentals(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	return gen.ListRentals200JSONResponse{Items: items, NextCursor: next}, nil
}

// GetRental returns one rental.
func (s *Service) GetRental(ctx context.Context, req gen.GetRentalRequestObject) (gen.GetRentalResponseObject, error) {
	out, err := s.read(ctx, sqlcgen.New(s.pool), req.RentalId)
	if err != nil {
		return nil, err
	}
	return gen.GetRental200JSONResponse(out), nil
}

func get(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.GetRentalRow, error) {
	row, err := q.GetRental(ctx, id)
	if db.IsNoRows(err) {
		return row, problem.ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("get rental: %w", err)
	}
	return row, nil
}

func (s *Service) read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Rental, error) {
	row, err := get(ctx, q, id)
	if err != nil {
		return gen.Rental{}, err
	}
	out, err := s.rentals(ctx, q, []sqlcgen.GetRentalRow{row})
	if err != nil {
		return gen.Rental{}, err
	}
	return out[0], nil
}

// rentals adds the running tasks to the rows. One query reads them for all rows.
func (s *Service) rentals(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.GetRentalRow) ([]gen.Rental, error) {
	var runnerIDs []uuid.UUID
	for _, r := range rows {
		if r.RunnerID != nil {
			runnerIDs = append(runnerIDs, *r.RunnerID)
		}
	}
	running := map[uuid.UUID][]gen.RentalTask{}
	if len(runnerIDs) > 0 {
		tasks, err := q.ListRunningTasksOfRunners(ctx, runnerIDs)
		if err != nil {
			return nil, fmt.Errorf("list the running tasks of rentals: %w", err)
		}
		for _, t := range tasks {
			running[t.RunnerID] = append(running[t.RunnerID], gen.RentalTask{Id: t.ID, Number: int(t.Number), Title: t.Title})
		}
	}
	out := make([]gen.Rental, 0, len(rows))
	for _, row := range rows {
		r, err := s.rental(row)
		if err != nil {
			return nil, err
		}
		if row.RunnerID != nil && running[*row.RunnerID] != nil {
			r.RunningTasks = running[*row.RunnerID]
		}
		out = append(out, r)
	}
	return out, nil
}

// rental turns a row into a rental without running tasks.
func (s *Service) rental(row sqlcgen.GetRentalRow) (gen.Rental, error) {
	out := gen.Rental{
		Id: row.ID, Name: row.Name, State: gen.RentalState(row.State), HostId: row.HostID, RunnerId: row.RunnerID,
		ServerType: row.ServerType, Location: row.Location, Hours: int(row.Hours), Priority: int(row.Priority),
		Slots: []gen.RunnerCapacity{}, CreatedAt: row.CreatedAt, EndsAt: row.EndsAt, ServerCreatedAt: row.ServerCreatedAt, EndedAt: row.EndedAt,
		PriceHourly: roundAmount(row.PriceHourly), Currency: row.Currency, Cost: cost(row, s.now()),
		RunningTasks: []gen.RentalTask{}, WaitingFor: row.WaitingFor,
	}
	if err := json.Unmarshal(row.Slots, &out.Slots); err != nil {
		return gen.Rental{}, fmt.Errorf("read the slots of a rental: %w", err)
	}
	if address := s.engine.RunnersURL(); address != "" {
		out.RunnersUrl = &address
	}
	return out, nil
}

// cost is what the server cost until now: Hetzner rounds a started hour up and
// stops at the price of a month.
func cost(r sqlcgen.GetRentalRow, now time.Time) float64 {
	if r.ServerCreatedAt == nil {
		return 0
	}
	until := now
	if r.ServerDeletedAt != nil {
		until = *r.ServerDeletedAt
	}
	hours := max(math.Ceil(until.Sub(*r.ServerCreatedAt).Hours()), 1)
	return roundAmount(min(hours*r.PriceHourly, r.PriceMonthly))
}

// CreateRental makes the rental and its host. It buys nothing.
func (s *Service) CreateRental(ctx context.Context, req gen.CreateRentalRequestObject) (gen.CreateRentalResponseObject, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	// What would stop the set-up after the purchase stops it here.
	if err := s.hosts.CheckRentable(); err != nil {
		return nil, err
	}
	body := *req.Body
	slots, err := s.slots(ctx, body.Slots)
	if err != nil {
		return nil, err
	}
	o, err := s.readOffer(ctx, body.ServerType, body.Location)
	if err != nil {
		return nil, err
	}
	hostID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("make host id: %w", err)
	}
	var createdBy *uuid.UUID
	if u, ok := auth.UserFrom(ctx); ok && u.ID != uuid.Nil {
		createdBy = &u.ID
	}
	var out gen.Rental
	err = db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if err := q.CreateHost(ctx, sqlcgen.CreateHostParams{ID: hostID, Name: body.Name}); err != nil {
			return nameTaken(err, "create the host of a rental")
		}
		id, err := q.CreateRental(ctx, sqlcgen.CreateRentalParams{
			Name: body.Name, ServerType: o.serverType, Location: o.location,
			Hours: int32(body.Hours), Priority: int32(body.Priority), //nolint:gosec // The schema limits both.
			Slots: slots, HostID: hostID, CreatedBy: createdBy,
			PriceHourly: o.hourly().FloatString(10), PriceMonthly: o.monthly().FloatString(10), Currency: o.currency, CreatedAt: s.now().UTC(),
		})
		if err != nil {
			return nameTaken(err, "create the rental")
		}
		out, err = s.read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.changed(&hostID)
	return gen.CreateRental201JSONResponse(out), nil
}

func nameTaken(err error, what string) error {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" && strings.Contains(pg.ConstraintName, "name") {
		return problem.Invalid(problem.Field("name", gen.NotUnique))
	}
	return fmt.Errorf("%s: %w", what, err)
}

// setUpTypes are the programs the set-up of a host installs.
var setUpTypes = []gen.AgentType{gen.Claude, gen.Codex, gen.Antigravity}

// slots checks the accounts and writes each one down, so that the slots mean the
// same after somebody adds another account.
func (s *Service) slots(ctx context.Context, list []gen.RunnerCapacity) ([]byte, error) {
	q := sqlcgen.New(s.pool)
	seen := map[string]bool{}
	out := make([]gen.RunnerCapacity, 0, len(list))
	var fields []gen.FieldError
	for i, c := range list {
		field := fmt.Sprintf("slots[%d]", i)
		if c.Slots < 1 {
			fields = append(fields, problem.FieldWithDetail(field+".slots", gen.InvalidFormat, "An account needs at least one slot."))
			continue
		}
		if !slices.Contains(setUpTypes, c.AgentType) {
			fields = append(fields, problem.FieldWithDetail(field+".agent_type", gen.InvalidFormat, "The set-up of a host does not install this program. Use claude, codex or antigravity."))
			continue
		}
		account, sentence, err := runners.AccountOf(ctx, q, string(c.AgentType), c.Account)
		if err != nil {
			return nil, err
		}
		if sentence != "" {
			fields = append(fields, problem.FieldWithDetail(field+".account", gen.InvalidFormat, sentence))
			continue
		}
		key := string(c.AgentType) + "/" + account
		if seen[key] {
			fields = append(fields, problem.FieldWithDetail(field+".account", gen.NotUnique, "Another entry names the same account."))
			continue
		}
		if seen[string(c.AgentType)] && !provider.SeveralAccounts(string(c.AgentType)) {
			fields = append(fields, problem.FieldWithDetail(field+".account", gen.InvalidFormat, "A runner holds one account for this program."))
			continue
		}
		seen[key], seen[string(c.AgentType)] = true, true
		out = append(out, gen.RunnerCapacity{AgentType: c.AgentType, Account: &account, Slots: c.Slots})
	}
	if len(fields) > 0 {
		return nil, unprocessable("The slots do not fit the accounts", fields...)
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the slots: %w", err)
	}
	return data, nil
}

// ConfirmRentalProject proves that the token of this server sees what the person
// creates, and starts the clock of the rental.
func (s *Service) ConfirmRentalProject(ctx context.Context, req gen.ConfirmRentalProjectRequestObject) (gen.ConfirmRentalProjectResponseObject, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	q := sqlcgen.New(s.pool)
	row, err := get(ctx, q, req.RentalId)
	if err != nil {
		return nil, err
	}
	answer := func() (gen.ConfirmRentalProjectResponseObject, error) {
		out, err := s.read(ctx, q, req.RentalId)
		if err != nil {
			return nil, err
		}
		return gen.ConfirmRentalProject200JSONResponse(out), nil
	}
	id := req.Body.FirewallId
	if row.State == string(gen.RentalActive) && row.FirewallID != nil && *row.FirewallID == id {
		return answer()
	}
	if row.State != string(gen.RentalPreparing) {
		return nil, problem.Conflict("The rental is not being prepared any more, so do not buy a server for it")
	}
	labels, found, err := s.cloud.firewall(ctx, id)
	if err != nil {
		return nil, s.cloudProblem(ctx, err)
	}
	if !found || labels[Label] != req.RentalId.String() {
		return nil, problem.Conflict("The token of this server does not see the firewall of the rental. " +
			"The hcloud context and WINDKRAFT_HCLOUD_TOKEN must belong to the same Hetzner project, or this server could not delete what you buy")
	}
	n, err := q.ActivateRental(ctx, sqlcgen.ActivateRentalParams{
		ID: req.RentalId, FirewallID: id, EndsAt: s.now().UTC().Add(time.Duration(row.Hours) * time.Hour),
	})
	if err != nil {
		return nil, fmt.Errorf("activate the rental: %w", err)
	}
	if n == 0 {
		return nil, problem.Conflict("The rental is not being prepared any more, so do not buy a server for it")
	}
	s.changed(row.HostID)
	s.Wake()
	return answer()
}

// StopRental starts the end of a rental, or makes the server try it again at once.
func (s *Service) StopRental(ctx context.Context, req gen.StopRentalRequestObject) (gen.StopRentalResponseObject, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	stopRuns := req.Body != nil && req.Body.StopRuns != nil && *req.Body.StopRuns
	q := sqlcgen.New(s.pool)
	if _, err := q.EndRental(ctx, sqlcgen.EndRentalParams{ID: req.RentalId, StopRuns: stopRuns}); err != nil {
		return nil, fmt.Errorf("end the rental: %w", err)
	}
	out, err := s.read(ctx, q, req.RentalId)
	if err != nil {
		return nil, err
	}
	if out.State != gen.RentalEnded {
		s.mu.Lock()
		s.again[req.RentalId] = true
		s.mu.Unlock()
		s.changed(out.HostId)
		s.Wake()
	}
	return gen.StopRental200JSONResponse(out), nil
}

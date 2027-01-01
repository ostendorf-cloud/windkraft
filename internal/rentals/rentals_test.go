// SPDX-License-Identifier: Elastic-2.0

package rentals_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/rentals"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

// clock is the time of a test.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// stopHub notes which runs are asked to stop.
type stopHub struct {
	engine.Hub
	stopped []uuid.UUID
}

func (h *stopHub) StopRun(_ context.Context, _, run uuid.UUID) error {
	h.stopped = append(h.stopped, run)
	return nil
}

type alarms struct {
	mu   sync.Mutex
	list []engine.Alert
}

func (a *alarms) Alert(_ context.Context, one engine.Alert) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.list = append(a.list, one)
}

func (a *alarms) statuses() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, one := range a.list {
		if one.Event != engine.AlertRentalKept {
			out = append(out, one.Event)
			continue
		}
		out = append(out, one.Status+" "+one.Reason)
	}
	return out
}

// machines stands in for the hosts: the strict removal of a connected machine ends with failure, or
// takes the runner away when that is empty.
type machines struct {
	e        *env
	offline  bool
	failStep string
	failText string
	removals int
	paused   int
	dropped  []uuid.UUID
	refuse   error
}

func (m *machines) CheckRentable() error        { return m.refuse }
func (m *machines) Connected(uuid.UUID) bool    { return !m.offline }
func (m *machines) DropRentalHost(id uuid.UUID) { m.dropped = append(m.dropped, id) }

func (m *machines) PauseRentalRunner(ctx context.Context, host uuid.UUID) error {
	m.paused++
	_, err := m.e.pool.Exec(ctx, `UPDATE runners SET enabled = false WHERE id = (SELECT runner_id FROM hosts WHERE id = $1)`, host)
	return err
}

func (m *machines) DeleteRentalRunner(ctx context.Context, host uuid.UUID, saved bool) error {
	_, err := m.e.engine.DeleteHostRunner(ctx, host, saved)
	return err
}

func (m *machines) StartRentalRemoval(ctx context.Context, host uuid.UUID) (gen.HostOperation, error) {
	m.removals++
	state, steps := "succeeded", []gen.HostStep{}
	if m.failStep != "" {
		state, steps = "failed", []gen.HostStep{{Key: "guard", State: gen.HostStepStateSucceeded}, {Key: m.failStep, State: gen.HostStepStateFailed, Message: m.failText}}
	} else if _, err := m.e.engine.DeleteHostRunner(ctx, host, true); err != nil {
		return gen.HostOperation{}, err
	}
	data, err := json.Marshal(steps)
	if err != nil {
		return gen.HostOperation{}, err
	}
	_, err = m.e.pool.Exec(ctx, `INSERT INTO host_operations (host_id, kind, state, steps, started_at, ended_at) VALUES ($1, 'remove', $2, $3, $4, $4)`, host, state, data, m.e.clock.now())
	return gen.HostOperation{}, err
}

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	clock  *clock
	hub    *stopHub
	alarms *alarms
	engine *engine.Service
	hosts  *machines
	cloud  *hetznertest.Cloud
	*rentals.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	e := &env{
		t: t, pool: pool, clock: &clock{at: time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)},
		hub: &stopHub{}, alarms: &alarms{}, cloud: hetznertest.New(t),
	}
	notifier := notify.New(notify.Options{Pool: pool, Now: e.clock.now})
	t.Cleanup(func() { notifier.Close(context.Background()) })
	e.engine = engine.NewService(engine.Options{
		Pool: pool, Bus: events.NewMemory(), Hub: e.hub, Now: e.clock.now, Alert: e.alarms, Notify: notifier,
	})
	e.hosts = &machines{e: e}
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('claude-a', 'anthropic')`)
	e.restart()
	return e
}

// restart builds the service again, as a restart of the server does.
func (e *env) restart() {
	e.Service = rentals.New(rentals.Options{Pool: e.pool, Engine: e.engine, Hosts: e.hosts, Token: hetznertest.Token, Endpoint: e.cloud.URL})
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (e *env) count(sql string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), sql).Scan(&n); err != nil {
		e.t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

func (e *env) pass() {
	e.t.Helper()
	if err := e.Pass(e.t.Context()); err != nil {
		e.t.Fatalf("Pass: %v", err)
	}
}

func (e *env) get(id uuid.UUID) gen.Rental {
	e.t.Helper()
	res, err := e.GetRental(e.t.Context(), gen.GetRentalRequestObject{RentalId: id})
	if err != nil {
		e.t.Fatal(err)
	}
	return gen.Rental(res.(gen.GetRental200JSONResponse))
}

func (e *env) stop(id uuid.UUID, runs bool) {
	e.t.Helper()
	if _, err := e.StopRental(e.t.Context(), gen.StopRentalRequestObject{RentalId: id, Body: &gen.StopRentalJSONRequestBody{StopRuns: &runs}}); err != nil {
		e.t.Fatal(err)
	}
}

// notices lists the messages about rentals, the oldest first.
func (e *env) notices() []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT reason FROM notifications WHERE kind = 'rental' AND title = 'burst' ORDER BY created_at, id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var reason string
		if err := rows.Scan(&reason); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, reason)
	}
	return out
}

func prepare(t *testing.T, e *env) gen.Rental {
	t.Helper()
	res, err := e.CreateRental(t.Context(), gen.CreateRentalRequestObject{Body: &gen.RentalCreate{
		Name: "burst", ServerType: "cpx62", Location: "fsn1", Hours: 4, Priority: -10, Slots: []gen.RunnerCapacity{{AgentType: gen.Claude, Slots: 4}},
	}})
	if err != nil {
		t.Fatalf("CreateRental: %v", err)
	}
	return gen.Rental(res.(gen.CreateRental201JSONResponse))
}

// rented is a rental whose project is confirmed, with its firewall and server.
type rented struct {
	*env
	id, host, runner uuid.UUID
	firewall, server int64
}

// confirm creates the firewall of a rental and confirms the project.
func (e *env) confirm(r gen.Rental) int64 {
	e.t.Helper()
	firewall := e.cloud.Add(hetznertest.Firewalls, r.Id.String())
	if _, err := e.ConfirmRentalProject(e.t.Context(), gen.ConfirmRentalProjectRequestObject{RentalId: r.Id, Body: &gen.RentalProjectConfirm{FirewallId: firewall}}); err != nil {
		e.t.Fatalf("ConfirmRentalProject: %v", err)
	}
	return firewall
}

func rent(t *testing.T) *rented {
	t.Helper()
	e := newEnv(t)
	r := prepare(t, e)
	firewall := e.confirm(r)
	e.clock.add(time.Minute)
	out := &rented{env: e, id: r.Id, host: *r.HostId, firewall: firewall, server: e.cloud.AddServer(r.Id.String(), firewall, e.clock.now())}
	return out
}

// register gives a host its runner.
func (e *env) register(host uuid.UUID, name string) uuid.UUID {
	e.t.Helper()
	var runner uuid.UUID
	err := db.InTx(e.t.Context(), e.pool, func(q *sqlcgen.Queries) error {
		id, _, err := runners.Register(e.t.Context(), q, runners.RegisterParams{Name: name, Enabled: true, ReadAccess: true})
		if err != nil {
			return err
		}
		runner = id
		return q.SetHostRunner(e.t.Context(), sqlcgen.SetHostRunnerParams{ID: host, RunnerID: &id})
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return runner
}

// work registers the runner of the host and gives it a task whose last run ended in a state.
func (r *rented) work(runState string) *rented {
	r.t.Helper()
	r.runner = r.register(r.host, "burst")
	r.exec(`INSERT INTO workflows (name) VALUES ('flow')`)
	r.exec(`INSERT INTO workflow_revisions (workflow_id, number, document) SELECT id, 1,
		'{"shape":3,"rules":"","steps":[{"key":"build","name":"Build","type":"queue","outcomes":[{"key":"go","to":"next"}]}]}' FROM workflows WHERE name = 'flow'`)
	r.exec(`UPDATE workflows w SET revision_id = r.id FROM workflow_revisions r WHERE r.workflow_id = w.id AND w.name = 'flow'`)
	r.exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow'`)
	r.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by, runner_id) SELECT id, 'Add a check', 'active', 'build', 'waiting', 'agent', $1 FROM projects`, r.runner)
	r.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model) SELECT id, 'build', 'Build', $1, 'claude', 'opus' FROM tasks`, r.runner)
	r.exec(`INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, $1::text, now(), CASE WHEN $1::text = 'running' THEN NULL ELSE now() END FROM sessions`, runState)
	return r
}

// ended checks that the rental ended and nothing of it is left.
func (r *rented) ended() {
	r.t.Helper()
	got := r.get(r.id)
	if got.State != gen.RentalEnded || got.EndedAt == nil || got.WaitingFor != nil || got.HostId != nil {
		waits := "nothing"
		if got.WaitingFor != nil {
			waits = *got.WaitingFor
		}
		r.t.Fatalf("the rental is %s and waits for %s: %+v", got.State, waits, got)
	}
	if left := r.cloud.Left(); len(left) != 0 {
		r.t.Errorf("the project still holds %v", left)
	}
	if n := r.count(`SELECT count(*) FROM hosts`); n != 0 {
		r.t.Errorf("%d hosts are left", n)
	}
	if n := r.count(`SELECT count(*) FROM runners WHERE deleted_at IS NULL`); n != 0 {
		r.t.Errorf("%d runners are left", n)
	}
}

func (r *rented) keepsServer() {
	r.t.Helper()
	if !slices.Contains(r.cloud.Left(), "servers/"+strconv.FormatInt(r.server, 10)) {
		r.t.Fatal("the server was deleted")
	}
	if got := r.get(r.id).State; got != gen.RentalEnding {
		r.t.Fatalf("state = %s, want ending", got)
	}
}

func TestARentalEndsAtItsTimeAndLeavesNothing(t *testing.T) {
	t.Parallel()
	r := rent(t).work("succeeded")
	id := r.id.String()
	r.cloud.Attach(hetznertest.Volumes, r.server)
	r.cloud.Attach(hetznertest.PrimaryIPs, r.server)
	r.cloud.Add(hetznertest.Volumes, id)
	r.cloud.Add(hetznertest.SSHKeys, id)
	other := uuid.NewString()
	foreign := []string{}
	for _, kind := range []string{hetznertest.Servers, hetznertest.Volumes, hetznertest.PrimaryIPs, hetznertest.SSHKeys, hetznertest.Firewalls} {
		for _, label := range []string{"", other} {
			foreign = append(foreign, kind+"/"+strconv.FormatInt(r.cloud.Add(kind, label), 10))
		}
	}
	slices.Sort(foreign)

	r.pass()
	got := r.get(r.id)
	if got.State != gen.RentalActive || got.ServerCreatedAt == nil || got.Cost != 0.1 || r.hosts.removals != 0 {
		t.Fatalf("while it runs: %+v, removals %d", got, r.hosts.removals)
	}
	r.clock.add(4 * time.Hour)
	r.pass() // starts the removal
	r.keepsServer()
	r.pass()
	if diff := cmp.Diff(foreign, r.cloud.Left()); diff != "" {
		t.Errorf("what belongs to others (-want +got):\n%s", diff)
	}
	if got := r.get(r.id); got.State != gen.RentalEnded || got.Cost != 0.4 {
		t.Errorf("state %s, cost %v", got.State, got.Cost)
	}
	deletes := slices.DeleteFunc(r.cloud.Calls(), func(c string) bool { return !strings.HasPrefix(c, "DELETE") })
	if first, last := deletes[0], deletes[len(deletes)-1]; !strings.HasPrefix(first, "DELETE /servers/") || !strings.HasPrefix(last, "DELETE /firewalls/") {
		t.Errorf("order of the deletions = %v", deletes)
	}
	if diff := cmp.Diff([]string{"ended"}, r.notices()); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
	if got := r.alarms.statuses(); len(got) != 0 {
		t.Errorf("alarms = %v", got)
	}
	if !slices.Equal(r.hosts.dropped, []uuid.UUID{r.host}) {
		t.Errorf("dropped = %v", r.hosts.dropped)
	}
}

func TestStopWaitsForTheRunsUnlessAskedToStopThem(t *testing.T) {
	t.Parallel()
	r := rent(t).work("running")
	r.stop(r.id, false)
	r.pass()
	r.keepsServer()
	got := r.get(r.id)
	if got.WaitingFor == nil || !strings.Contains(*got.WaitingFor, "1 live run") || len(got.RunningTasks) != 1 || got.RunningTasks[0].Title != "Add a check" {
		t.Errorf("rental = %+v", got)
	}
	if len(r.hub.stopped) != 0 || r.hosts.paused == 0 || r.hosts.removals != 0 {
		t.Errorf("stopped %v, paused %d, removals %d", r.hub.stopped, r.hosts.paused, r.hosts.removals)
	}
	r.stop(r.id, true)
	r.pass()
	if len(r.hub.stopped) != 1 {
		t.Errorf("stopped = %v", r.hub.stopped)
	}
	r.exec(`UPDATE runs SET state = 'stopped', ended_at = now()`)
	r.pass()
	r.pass()
	r.ended()
	// Waiting for a run is normal, so nobody hears of it.
	if diff := cmp.Diff([]string{"ended"}, r.notices()); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

func TestTheEndWaitsForChecksAndOperations(t *testing.T) {
	t.Parallel()
	r := rent(t).work("succeeded")
	r.exec(`UPDATE tasks SET step_status = 'checking'`)
	r.stop(r.id, true)
	r.pass()
	r.keepsServer()
	r.exec(`UPDATE tasks SET step_status = 'waiting'`)
	r.exec(`INSERT INTO host_operations (host_id, kind, steps) VALUES ($1, 'setup', '[]')`, r.host)
	r.pass()
	r.keepsServer()
	if r.hosts.removals != 0 {
		t.Errorf("removals = %d", r.hosts.removals)
	}
	r.exec(`UPDATE host_operations SET state = 'failed', ended_at = now()`)
	r.pass()
	r.pass()
	r.ended()
}

func TestTheEndGoesOnAfterARestartAtAnyPoint(t *testing.T) {
	t.Parallel()
	// Each round lets one call more of the cloud pass before the server restarts.
	for after := range 16 {
		t.Run(strconv.Itoa(after), func(t *testing.T) {
			t.Parallel()
			r := rent(t).work("succeeded")
			r.cloud.Attach(hetznertest.Volumes, r.server)
			r.cloud.Attach(hetznertest.PrimaryIPs, r.server)
			r.cloud.Add(hetznertest.SSHKeys, r.id.String())
			r.stop(r.id, false)
			r.pass()
			r.restart()
			calls := 0
			ctx, cancel := context.WithCancel(t.Context())
			r.cloud.Fail(func(string, string) int {
				if calls++; calls > after {
					cancel()
					return http.StatusServiceUnavailable
				}
				return 0
			})
			_ = r.Pass(ctx)
			cancel()
			r.cloud.Fail(nil)
			r.restart()
			r.pass()
			r.pass()
			r.ended()
		})
	}
}

func TestAServerThatNobodyReportedIsFoundAndDeleted(t *testing.T) {
	t.Parallel()
	// The command line tool bought the server and died. No machine ever connected.
	r := rent(t)
	r.hosts.offline = true
	r.clock.add(4 * time.Hour)
	r.pass()
	r.ended()
	if r.hosts.removals != 0 {
		t.Errorf("removals = %d", r.hosts.removals)
	}
}

func TestAPurchaseThatLandsDuringTheEndIsDeleted(t *testing.T) {
	t.Parallel()
	r := rent(t)
	late := false
	r.cloud.BeforeDelete(func(kind string, _ int64) {
		if kind == hetznertest.Firewalls && !late {
			late = true
			r.cloud.AddServer(r.id.String(), r.firewall, r.clock.now())
		}
	})
	r.stop(r.id, false)
	r.pass()
	r.keepsState(gen.RentalEnding)
	r.clock.add(10 * time.Minute)
	r.pass()
	r.ended()
}

func (r *rented) keepsState(want gen.RentalState) {
	r.t.Helper()
	if got := r.get(r.id).State; got != want {
		r.t.Fatalf("state = %s, want %s", got, want)
	}
}

func TestTheEndWaitsUntilHetznerDeletedTheServer(t *testing.T) {
	t.Parallel()
	r := rent(t)
	volume := r.cloud.Attach(hetznertest.Volumes, r.server)
	r.cloud.SlowServers(3)
	r.stop(r.id, false)
	r.pass()
	r.keepsState(gen.RentalEnding)
	if !slices.Contains(r.cloud.Left(), "volumes/"+strconv.FormatInt(volume, 10)) {
		t.Error("the volume was deleted before its server was gone")
	}
	r.cloud.SlowServers(0)
	r.pass()
	r.ended()
}

func TestARentalThatIsNotConfirmedEndsAfterAnHourWithoutAMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := prepare(t, e).Id
	// The firewall was created, and then the tool stopped.
	e.cloud.Add(hetznertest.Firewalls, id.String())
	e.clock.add(59 * time.Minute)
	e.pass()
	if got := e.get(id).State; got != gen.RentalPreparing {
		t.Fatalf("state = %s", got)
	}
	e.clock.add(time.Minute)
	e.pass()
	if got := e.get(id); got.State != gen.RentalEnded || got.Cost != 0 || len(e.cloud.Left()) != 0 {
		t.Errorf("rental = %+v, left %v", got, e.cloud.Left())
	}
	if got := e.notices(); len(got) != 0 {
		t.Errorf("messages = %v", got)
	}
}

func TestATokenOfAnotherProjectNeverEndsARental(t *testing.T) {
	t.Parallel()
	r := rent(t).work("succeeded")
	r.pass()
	r.stop(r.id, false)
	r.cloud.Hide(true)
	for range 20 {
		r.clock.add(10 * time.Minute)
		r.pass()
	}
	r.keepsServer()
	if got := *r.get(r.id).WaitingFor; !strings.Contains(got, "does not see the project") {
		t.Errorf("waiting for %q", got)
	}
	if diff := cmp.Diff([]string{"cleanup_failed"}, r.notices()); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
	r.cloud.Hide(false)
	r.stop(r.id, false)
	r.pass()
	r.ended()
	if diff := cmp.Diff([]string{"firing cleanup_failed", "resolved cleanup_failed"}, r.alarms.statuses()); diff != "" {
		t.Errorf("alarms (-want +got):\n%s", diff)
	}
}

func TestAnUnreachableMachineThatHadWorkIsNeverDeleted(t *testing.T) {
	t.Parallel()
	r := rent(t).work("failed")
	r.pass()
	r.hosts.offline = true
	r.stop(r.id, true)
	r.pass()
	if got := r.notices(); len(got) != 0 {
		t.Fatalf("a short break of the connection gave the messages %v", got)
	}
	r.clock.add(10 * time.Minute)
	r.pass()
	for range 3 {
		r.clock.add(24 * time.Hour)
		r.pass()
		r.pass()
	}
	r.keepsServer()
	if diff := cmp.Diff([]string{"unreachable", "unreachable", "unreachable", "unreachable"}, r.notices()); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
	// Somebody deletes the server in the console: then no work is left to keep.
	r.cloud.Drop(hetznertest.Servers, r.server)
	r.pass()
	r.ended()
	if n := r.count(`SELECT count(*) FROM tasks WHERE attention_reason = 'runner_lost'`); n != 1 {
		t.Errorf("%d tasks say that commits may be lost", n)
	}
}

func TestUnsavedWorkKeepsTheServerAndIsToldOnceADay(t *testing.T) {
	t.Parallel()
	r := rent(t).work("failed")
	r.hosts.failStep, r.hosts.failText = "unpushed-work", "this host holds work that is not pushed: #1"
	r.stop(r.id, false)
	r.pass()
	r.pass()
	if got := *r.get(r.id).WaitingFor; got != r.hosts.failText {
		t.Errorf("waiting for %q", got)
	}
	// Ten minutes later it looks again, and not before.
	r.clock.add(9 * time.Minute)
	r.pass()
	if r.hosts.removals != 1 {
		t.Errorf("removals after 9 minutes = %d", r.hosts.removals)
	}
	r.clock.add(time.Minute)
	r.pass()
	r.pass()
	if r.hosts.removals != 2 {
		t.Errorf("removals after 10 minutes = %d", r.hosts.removals)
	}
	r.stop(r.id, false)
	r.pass()
	r.pass()
	if r.hosts.removals != 3 {
		t.Errorf("removals after stop = %d", r.hosts.removals)
	}
	r.keepsServer()
	if diff := cmp.Diff([]string{"unsaved_work"}, r.notices()); diff != "" {
		t.Errorf("messages on the first day (-want +got):\n%s", diff)
	}
	r.restart()
	r.clock.add(24 * time.Hour)
	r.pass()
	r.pass()
	if diff := cmp.Diff([]string{"unsaved_work", "unsaved_work"}, r.notices()); diff != "" {
		t.Errorf("messages on the second day (-want +got):\n%s", diff)
	}
	r.hosts.failStep = ""
	r.clock.add(10 * time.Minute)
	r.pass()
	r.pass()
	r.ended()
	if diff := cmp.Diff([]string{"firing unsaved_work", "firing unsaved_work", "resolved unsaved_work"}, r.alarms.statuses()); diff != "" {
		t.Errorf("alarms (-want +got):\n%s", diff)
	}
	// The removal proved that the work is pushed, so the task waits for another runner.
	if n := r.count(`SELECT count(*) FROM tasks WHERE attention_reason IS NULL AND state = 'active' AND runner_id IS NULL`); n != 1 {
		t.Error("the task does not go on by itself")
	}
}

func TestACallOfTheCloudThatFailsIsRepeatedLaterOrAtOnceAfterStop(t *testing.T) {
	t.Parallel()
	r := rent(t)
	r.cloud.Fail(func(method, _ string) int {
		if method == http.MethodDelete {
			return http.StatusInternalServerError
		}
		return 0
	})
	r.stop(r.id, false)
	r.pass()
	r.keepsServer()
	if got := *r.get(r.id).WaitingFor; !strings.Contains(got, "could not be deleted") || strings.Contains(got, hetznertest.Token) {
		t.Errorf("waiting for %q", got)
	}
	r.cloud.Fail(nil)
	r.clock.add(9 * time.Minute)
	r.pass()
	r.keepsServer()
	r.stop(r.id, false)
	r.pass()
	r.ended()
	if diff := cmp.Diff([]string{"cleanup_failed", "ended"}, r.notices()); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

func TestAStuckRentalDoesNotHoldUpAnother(t *testing.T) {
	t.Parallel()
	r := rent(t).work("failed")
	r.hosts.failStep = "unpushed-work"
	r.stop(r.id, false)
	r.exec(`UPDATE rentals SET name = 'stuck'`)
	r.exec(`UPDATE hosts SET name = 'stuck'`)
	second := prepare(t, r.env)
	r.confirm(second)
	r.stop(second.Id, false)
	r.pass()
	if got := r.get(second.Id).State; got != gen.RentalEnded {
		t.Errorf("the second rental is %s", got)
	}
	r.keepsServer()
}

func TestConfirmNeedsTheFirewallOfTheRental(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := prepare(t, e)
	confirm := func(id int64) error {
		_, err := e.ConfirmRentalProject(t.Context(), gen.ConfirmRentalProjectRequestObject{RentalId: r.Id, Body: &gen.RentalProjectConfirm{FirewallId: id}})
		return err
	}
	for name, id := range map[string]int64{"unknown": 99, "of another rental": e.cloud.Add(hetznertest.Firewalls, uuid.NewString()), "without a label": e.cloud.Add(hetznertest.Firewalls, "")} {
		p, ok := errors.AsType[*problem.Error](confirm(id))
		if !ok || p.Code != gen.Conflict || !strings.Contains(p.Detail, "same Hetzner project") {
			t.Errorf("%s: %v", name, p)
		}
	}
	if got := e.get(r.Id).State; got != gen.RentalPreparing {
		t.Fatalf("state = %s", got)
	}
	e.confirm(r)
	got := e.get(r.Id)
	if got.State != gen.RentalActive || got.EndsAt == nil || !got.EndsAt.Equal(e.clock.now().Add(4*time.Hour)) {
		t.Errorf("rental = %+v", got)
	}
	e.stop(r.Id, false)
	if p, ok := errors.AsType[*problem.Error](confirm(e.cloud.Add(hetznertest.Firewalls, r.Id.String()))); !ok || p.Code != gen.Conflict {
		t.Errorf("confirm after stop = %v", p)
	}
}

// queries counts what a pool sends to the database.
type queries struct{ n atomic.Int64 }

func (c *queries) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *queries) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestTheListReadsAllRentalsWithTwoQueries(t *testing.T) {
	t.Parallel()
	first := rent(t).work("running")
	// The second rental has a task of its own that runs, the third one has no runner yet.
	hosts := map[string]uuid.UUID{}
	for _, name := range []string{"second", "third"} {
		res, err := first.CreateRental(t.Context(), gen.CreateRentalRequestObject{Body: &gen.RentalCreate{
			Name: name, ServerType: "cpx62", Location: "fsn1", Hours: 4, Priority: -10, Slots: []gen.RunnerCapacity{{AgentType: gen.Claude, Slots: 4}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		hosts[name] = *res.(gen.CreateRental201JSONResponse).HostId
	}
	second := first.register(hosts["second"], "second")
	first.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by, runner_id)
		SELECT id, 'Write a guide', 'active', 'build', 'running', 'agent', $1 FROM projects`, second)
	first.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model)
		SELECT id, 'build', 'Build', runner_id, 'claude', 'opus' FROM tasks WHERE title = 'Write a guide'`)
	first.exec(`INSERT INTO runs (session_id, attempt, state, started_at) SELECT s.id, 1, 'running', now() FROM sessions s JOIN tasks t ON t.id = s.task_id WHERE t.title = 'Write a guide'`)

	counter := &queries{}
	config := first.pool.Config()
	config.ConnConfig.Tracer = counter
	traced, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	service := rentals.New(rentals.Options{Pool: traced, Engine: first.engine, Hosts: first.hosts, Token: hetznertest.Token, Endpoint: first.cloud.URL})
	res, err := service.ListRentals(t.Context(), gen.ListRentalsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	all := res.(gen.ListRentals200JSONResponse).Items
	got := map[string][]string{}
	for _, r := range all {
		got[r.Name] = []string{}
		for _, task := range r.RunningTasks {
			got[r.Name] = append(got[r.Name], task.Title)
		}
		if diff := cmp.Diff(first.get(r.Id), r); diff != "" {
			t.Errorf("%s in the list differs from the rental alone (-alone +list):\n%s", r.Name, diff)
		}
	}
	if diff := cmp.Diff(map[string][]string{"burst": {"Add a check"}, "second": {"Write a guide"}, "third": {}}, got); diff != "" {
		t.Errorf("running tasks (-want +got):\n%s", diff)
	}
	if n := counter.n.Load(); n != 2 {
		t.Errorf("the list of %d rentals took %d queries, want 2", len(all), n)
	}
}

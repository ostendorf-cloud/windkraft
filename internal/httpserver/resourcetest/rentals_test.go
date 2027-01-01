// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

// rentalEnv is a server with hosts and the token of a Hetzner project.
type rentalEnv struct {
	*commandEnv
	cloud *hetznertest.Cloud
}

func newRentalEnv(t *testing.T) *rentalEnv {
	t.Helper()
	cloud := hetznertest.New(t)
	e := newCommandEnvOn(t, dbtest.NewMigrated(t), httpserver.WithRentals(hetznertest.Token, cloud.URL, nil))
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('work', 'anthropic')`)
	return &rentalEnv{commandEnv: e, cloud: cloud}
}

func rentalBody(name string) map[string]any {
	return map[string]any{
		"name": name, "server_type": "cpx62", "location": "fsn1", "hours": 4, "priority": -10,
		"slots": []map[string]any{{"agent_type": "claude", "account": "work", "slots": 4}},
	}
}

func rentalPath(id uuid.UUID) string { return "/rentals/" + id.String() }

func (e *rentalEnv) rental(id uuid.UUID) gen.Rental {
	e.t.Helper()
	return decode[gen.Rental](e.t, e.do(http.MethodGet, rentalPath(id), nil), http.StatusOK)
}

// rent makes a rental whose project is confirmed, with its server.
func (e *rentalEnv) rent(name string) (rental gen.Rental, server int64) {
	e.t.Helper()
	body := rentalBody(name)
	body["slots"] = []map[string]any{{"agent_type": "claude", "account": "work", "slots": 4}, {"agent_type": "claude", "account": "work-2", "slots": 1}}
	made := decode[gen.Rental](e.t, e.do(http.MethodPost, "/rentals", body), http.StatusCreated)
	firewall := e.cloud.Add(hetznertest.Firewalls, made.Id.String())
	rental = decode[gen.Rental](e.t, e.do(http.MethodPost, rentalPath(made.Id)+"/confirm-project", map[string]any{"firewall_id": firewall}), http.StatusOK)
	return rental, e.cloud.AddServer(made.Id.String(), firewall, time.Now())
}

// pass lets the worker look at the rentals until one waits for something else or ended.
func (e *rentalEnv) passUntil(id uuid.UUID, what string, ok func(gen.Rental) bool) gen.Rental {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if err := e.api.Rentals().Pass(e.t.Context()); err != nil {
			e.t.Fatalf("Pass: %v", err)
		}
		r := e.rental(id)
		if ok(r) {
			return r
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the rental is never %s: %+v, waiting for %q\n%s", what, r, deref(r.WaitingFor), e.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRentalsWithoutAToken(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('work', 'anthropic')`)
	for _, rec := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/rental-offers?server_type=cpx62&location=fsn1&hours=4", nil},
		{http.MethodPost, "/rentals", rentalBody("burst")},
	} {
		p := expectProblem(t, e.do(rec.method, rec.path, rec.body), http.StatusConflict, gen.Conflict)
		if !strings.Contains(deref(p.Detail), "WINDKRAFT_HCLOUD_TOKEN") {
			t.Errorf("%s %s: %q", rec.method, rec.path, deref(p.Detail))
		}
	}
	if list := decode[gen.RentalList](t, e.do(http.MethodGet, "/rentals", nil), http.StatusOK); len(list.Items) != 0 {
		t.Errorf("rentals = %+v", list)
	}
}

func TestARentalIsCheckedBeforeAnythingIsBought(t *testing.T) {
	t.Parallel()
	e := newRentalEnv(t)
	offer := decode[gen.RentalOffer](t, e.do(http.MethodGet, "/rental-offers?server_type=cpx62&location=fsn1&hours=4", nil), http.StatusOK)
	if offer.Cores != 16 || offer.ServerPriceHourly != 0.099 || offer.Ipv4PriceHourly != 0.001 || offer.HighestCost != 0.4 || offer.Currency != "EUR" {
		t.Errorf("offer = %+v", offer)
	}
	for _, place := range []string{"server_type=cpx62&location=hel1", "server_type=cpx62&location=moon", "server_type=none&location=fsn1"} {
		expectProblem(t, e.do(http.MethodGet, "/rental-offers?hours=4&"+place, nil), http.StatusUnprocessableEntity, gen.ValidationFailed)
	}

	e.addHost("taken")
	with := func(key string, value any) map[string]any {
		b := maps.Clone(rentalBody("burst"))
		b[key] = value
		return b
	}
	slots := func(program string, account any) []map[string]any {
		entry := map[string]any{"agent_type": program, "slots": 2}
		if account != nil {
			entry["account"] = account
		}
		return []map[string]any{entry}
	}
	for name, tt := range map[string]struct {
		body   map[string]any
		status int
		field  string
		code   gen.FieldErrorCode
	}{
		"name of a host":     {with("name", "taken"), http.StatusBadRequest, "name", gen.NotUnique},
		"too long":           {with("hours", 49), http.StatusBadRequest, "hours", gen.InvalidFormat},
		"unknown type":       {with("server_type", "none"), http.StatusUnprocessableEntity, "server_type", gen.InvalidFormat},
		"unknown account":    {with("slots", slots("claude", "nobody")), http.StatusUnprocessableEntity, "slots[0].account", gen.InvalidFormat},
		"program without an": {with("slots", slots("codex", nil)), http.StatusUnprocessableEntity, "slots[0].account", gen.InvalidFormat},
		"not installed":      {with("slots", slots("opencode", "work")), http.StatusUnprocessableEntity, "slots[0].agent_type", gen.InvalidFormat},
		"account twice":      {with("slots", append(slots("claude", nil), slots("claude", "work")...)), http.StatusUnprocessableEntity, "slots[1].account", gen.NotUnique},
	} {
		t.Run(name, func(t *testing.T) {
			p := expectProblem(t, e.do(http.MethodPost, "/rentals", tt.body), tt.status, gen.ValidationFailed)
			if name != "too long" {
				expectField(t, p, tt.field, tt.code)
			}
		})
	}
	if n := e.count(`SELECT count(*) FROM rentals`) + e.count(`SELECT count(*) FROM hosts WHERE name = 'burst'`); n != 0 {
		t.Errorf("%d rows are left of refused rentals", n)
	}

	first := decode[gen.Rental](t, e.do(http.MethodPost, "/rentals", rentalBody("burst")), http.StatusCreated)
	if first.State != gen.RentalPreparing || first.HostId == nil || len(first.Slots) != 1 || deref(first.Slots[0].Account) != "work" || first.PriceHourly != 0.1 {
		t.Errorf("rental = %+v", first)
	}
	expectField(t, expectProblem(t, e.do(http.MethodPost, "/rentals", rentalBody("burst")), http.StatusBadRequest, gen.ValidationFailed), "name", gen.NotUnique)
	second := decode[gen.Rental](t, e.do(http.MethodPost, "/rentals", rentalBody("other")), http.StatusCreated)
	expectProblem(t, e.do(http.MethodGet, rentalPath(uuid.New()), nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodPost, rentalPath(uuid.New())+"/stop", nil), http.StatusNotFound, gen.NotFound)

	page := decode[gen.RentalList](t, e.do(http.MethodGet, "/rentals?limit=1", nil), http.StatusOK)
	if len(page.Items) != 1 || page.Items[0].Id != second.Id || page.NextCursor == nil {
		t.Fatalf("first page = %+v", page)
	}
	page = decode[gen.RentalList](t, e.do(http.MethodGet, "/rentals?limit=1&cursor="+*page.NextCursor, nil), http.StatusOK)
	if len(page.Items) != 1 || page.Items[0].Id != first.Id || page.NextCursor != nil {
		t.Errorf("second page = %+v", page)
	}
	e.do(http.MethodPost, rentalPath(first.Id)+"/stop", nil)
	e.passUntil(first.Id, "ended", func(r gen.Rental) bool { return r.State == gen.RentalEnded })
	page = decode[gen.RentalList](t, e.do(http.MethodGet, "/rentals?state=ended", nil), http.StatusOK)
	if len(page.Items) != 1 || page.Items[0].Id != first.Id {
		t.Errorf("ended = %+v", page)
	}
	// The name is free again.
	decode[gen.Rental](t, e.do(http.MethodPost, "/rentals", rentalBody("burst")), http.StatusCreated)
}

func TestTheCommandOfAHostCanBeShort(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	path := "/hosts/" + e.addHost("pc").Id.String() + "/command"
	before := time.Now()
	c := decode[gen.HostCommand](t, e.do(http.MethodPost, path, map[string]any{"expires_in_seconds": 600}), http.StatusCreated)
	if left := c.ExpiresAt.Sub(before); left > 11*time.Minute || left < 9*time.Minute {
		t.Errorf("the command is valid for %s", left)
	}
	if c.Token == "" || !strings.HasSuffix(c.Command, "--token "+c.Token) {
		t.Errorf("token %q, command %q", c.Token, c.Command)
	}
	for _, seconds := range []int{59, 3601} {
		expectProblem(t, e.do(http.MethodPost, path, map[string]any{"expires_in_seconds": seconds}), http.StatusBadRequest, gen.ValidationFailed)
	}
}

func TestARentedHostBelongsToItsRental(t *testing.T) {
	t.Parallel()
	e := newRentalEnv(t)
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('work-2', 'anthropic'), ('gpt', 'openai')`)
	rental, server := e.rent("burst")
	hostID := *rental.HostId
	machine := setuptest.New()
	e.connectHost(hostID, machine)
	if done := e.startSetup(hostID, setupBody()); done.State != "succeeded" {
		logSteps(t, done)
		t.Fatal("the setup failed")
	}

	// The runner runs nothing until somebody signed in, and other runners go first.
	runnerID := e.rental(rental.Id).RunnerId
	if runnerID == nil {
		t.Fatal("the rental names no runner")
	}
	runner := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runnerID.String(), nil), http.StatusOK)
	if runner.Priority != -10 || !runner.Enabled || len(runner.Capacity) != 4 {
		t.Errorf("runner = %+v", runner)
	}
	for _, c := range runner.Capacity {
		if c.Slots != 0 {
			t.Errorf("%s has %d slots before its sign-in", c.AgentType, c.Slots)
		}
	}

	var accounts string
	if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(concat_ws(':', agent_type, account, login), ' ' ORDER BY agent_type, account) FROM runner_capacities`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	// The accounts of the rental, each with its login, and the other programs of the form.
	if want := "antigravity: claude:work: claude:work-2:work-2 codex:gpt:"; accounts != want {
		t.Errorf("accounts = %q, want %q", accounts, want)
	}

	stop := "windkraft rentals stop burst"
	for what, rec := range map[string]string{
		"delete": deref(expectProblem(t, e.do(http.MethodDelete, "/hosts/"+hostID.String(), nil), http.StatusConflict, gen.Conflict).Detail),
		"remove": deref(expectProblem(t, e.startOperation(hostID, "remove"), http.StatusConflict, gen.Conflict).Detail),
	} {
		if !strings.Contains(rec, stop) {
			t.Errorf("%s: %q does not name %q", what, rec, stop)
		}
	}

	// Work that is not pushed keeps the server, and the runner stays registered.
	task := e.task(e.project("shop", e.workflow("flow", "build").Id).Id, "active", "build")
	e.exec(`UPDATE tasks SET runner_id = $1, step_status = 'waiting' WHERE id = $2`, *runnerID, task)
	e.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model) VALUES ($1, 'build', 'Build', $2, 'work', 'claude', 'opus')`, task, *runnerID)
	e.exec(`INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, 'failed', now(), now() FROM sessions`)
	machine.WorkSaved = hoststest.Answer{Out: `{"task":"` + task.String() + `","state":"unsaved","reason":"2 commits are not pushed"}`}
	decode[gen.Rental](t, e.do(http.MethodPost, rentalPath(rental.Id)+"/stop", nil), http.StatusOK)
	kept := e.passUntil(rental.Id, "kept", func(r gen.Rental) bool {
		return r.WaitingFor != nil && strings.Contains(*r.WaitingFor, "not pushed")
	})
	if kept.State != gen.RentalEnding || !slices.Contains(e.cloud.Left(), "servers/"+strconv.FormatInt(server, 10)) {
		t.Fatalf("rental = %+v, left %v", kept, e.cloud.Left())
	}
	runner = decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runnerID.String(), nil), http.StatusOK)
	if runner.Enabled {
		t.Error("the runner still takes work")
	}
	p := expectProblem(t, e.do(http.MethodPost, "/hosts/"+hostID.String()+"/operations", map[string]any{"kind": "setup", "setup": setupBody()}), http.StatusConflict, gen.Conflict)
	if !strings.Contains(deref(p.Detail), "rental of this host ends") {
		t.Errorf("setup = %q", deref(p.Detail))
	}

	// Somebody pushes it.
	machine.WorkSaved = hoststest.Answer{Out: `{"task":"` + task.String() + `","state":"saved"}`}
	decode[gen.Rental](t, e.do(http.MethodPost, rentalPath(rental.Id)+"/stop", nil), http.StatusOK)
	e.passUntil(rental.Id, "ended", func(r gen.Rental) bool { return r.State == gen.RentalEnded })
	if left := e.cloud.Left(); len(left) != 0 {
		t.Errorf("the project still holds %v", left)
	}
	if n := e.count(`SELECT count(*) FROM hosts`); n != 0 {
		t.Errorf("%d hosts are left", n)
	}
	if n := e.count(`SELECT count(*) FROM tasks WHERE attention_reason IS NULL AND runner_id IS NULL`); n != 1 || e.taskWithCode(task, "runner_lost") {
		t.Error("the task does not simply wait for another runner")
	}
}

// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// setupHost adds a host whose machine, a fake Debian host, is connected.
func setupHost(t *testing.T, e *commandEnv) (uuid.UUID, *setuptest.Host) {
	t.Helper()
	fake := setuptest.New()
	return e.connect("vm", fake), fake
}

//nolint:gosec // The logins are canaries the test looks for, not credentials.
func setupBody() map[string]any {
	return map[string]any{
		"runner_name": "Build Host", "allowed_repositories": []string{"acme/shop"},
		"agents":   map[string]any{"codex": true, "antigravity": true},
		"git_name": "Canary Person", "git_email": "canary-person@example.com",
		"gh_token":   "ghp_CANARY_HANDLER_TOKEN_31",
		"claude_env": "ANTHROPIC_CANARY=handler-canary-value-42",
		"mise_env":   "GITHUB_TOKEN=handler-mise-canary-88",
	}
}

var handlerCanaries = []string{"Canary Person", "canary-person@example.com", "ghp_CANARY_HANDLER_TOKEN_31", "handler-canary-value-42", "handler-mise-canary-88"}

func (e *env) startSetup(hostID uuid.UUID, body map[string]any) gen.HostOperation {
	e.t.Helper()
	op := decode[gen.HostOperation](e.t, e.do(http.MethodPost, "/hosts/"+hostID.String()+"/operations", map[string]any{"kind": "setup", "setup": body}), http.StatusAccepted)
	return e.waitOperation(hostID, op.Id)
}

func TestHostSetupKeepsNoLogin(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, fake := setupHost(t, e)

	done := e.startSetup(hostID, setupBody())
	if done.State != "succeeded" {
		for _, s := range done.Steps {
			t.Logf("%s %s %s", s.Key, s.State, s.Message)
		}
		t.Fatal("the setup failed")
	}
	if done.SignIn == nil || len(*done.SignIn) != 3 {
		t.Errorf("sign_in = %+v", done.SignIn)
	}

	// The runner exists once, the host points to it, and each chosen program has one slot.
	var runnerID *uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT runner_id FROM hosts WHERE id = $1`, hostID).Scan(&runnerID); err != nil || runnerID == nil {
		t.Fatalf("hosts.runner_id = %v, %v", runnerID, err)
	}
	slots := map[string]int{}
	rows, err := e.pool.Query(t.Context(), `SELECT agent_type, slots FROM runner_capacities WHERE runner_id = $1`, *runnerID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		slots[typ] = n
	}
	rows.Close()
	// Without any account no program has one, and the setup makes none.
	var accounts string
	if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(concat_ws(' ', c.agent_type, c.account, a.family), ', ' ORDER BY c.agent_type)
		FROM runner_capacities c LEFT JOIN provider_accounts a ON a.name = c.account WHERE c.runner_id = $1`, *runnerID).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if want := "antigravity, claude, codex"; accounts != want {
		t.Errorf("accounts = %q, want %q", accounts, want)
	}
	if n := e.count("SELECT count(*) FROM provider_accounts"); n != 0 {
		t.Errorf("provider accounts = %d, want none made", n)
	}
	if slots["claude"] != 1 || slots["codex"] != 1 || slots["antigravity"] != 1 || len(slots) != 3 {
		t.Errorf("slots = %v", slots)
	}

	// No login reached the database, the answers or the log.
	var stored string
	if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(steps::text, ' ') FROM host_operations`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	answers := e.do(http.MethodGet, "/hosts/"+hostID.String(), nil).Body.String() + e.do(http.MethodGet, "/hosts/"+hostID.String()+"/operations/"+done.Id.String(), nil).Body.String()
	for _, c := range handlerCanaries {
		for where, text := range map[string]string{"host_operations": stored, "answers": answers, "log": e.logs.String()} {
			if strings.Contains(text, c) {
				t.Errorf("%q is in %s", c, where)
			}
		}
	}
	var tokenBefore []byte
	if err := e.pool.QueryRow(t.Context(), `SELECT token_hash FROM runners WHERE id = $1`, *runnerID).Scan(&tokenBefore); err != nil {
		t.Fatal(err)
	}

	// A repeat on a host that lost its token file reuses the runner and rotates the token.
	delete(fake.Files, "/etc/windkraft-runner/token")
	if again := e.startSetup(hostID, setupBody()); again.State != "succeeded" {
		t.Fatalf("repeat = %+v", again)
	}
	var count int
	var tokenAfter []byte
	var sameRunner bool
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM runners), (SELECT token_hash FROM runners WHERE id = $1), (SELECT runner_id = $1 FROM hosts WHERE id = $2)`, *runnerID, hostID).Scan(&count, &tokenAfter, &sameRunner); err != nil {
		t.Fatal(err)
	}
	if count != 1 || !sameRunner || string(tokenAfter) == string(tokenBefore) {
		t.Errorf("runners = %d, same = %v, rotated = %v", count, sameRunner, string(tokenAfter) != string(tokenBefore))
	}
}

func TestHostSetupRefusesWhatIsWrong(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, _ := setupHost(t, e)
	path := "/hosts/" + hostID.String() + "/operations"

	for _, form := range []map[string]any{{}, {"add_agent": "codex", "agents": map[string]any{}}, {"add_agent": "codex", "codex_slots": 2}, {"add_agent": "opencode"}} {
		if rec := e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": form}); rec.Code != http.StatusBadRequest {
			t.Errorf("invalid form = %d", rec.Code)
		}
	}
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": map[string]any{"add_agent": "codex"}}), http.StatusConflict, gen.Conflict)
	// A setup without a form, and a check with one.
	expectField(t, expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup"}), http.StatusBadRequest, gen.ValidationFailed), "setup", gen.Required)
	expectField(t, expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "check", "setup": setupBody()}), http.StatusBadRequest, gen.ValidationFailed), "setup", gen.InvalidFormat)
	for _, kind := range []string{"update", "remove"} {
		expectField(t, expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": kind, "setup": setupBody()}), http.StatusBadRequest, gen.ValidationFailed), "setup", gen.InvalidFormat)
	}

	// Field errors name the field and never show the value.
	bad := setupBody()
	bad["signing_key"] = "SECRET-NOT-A-KEY-123"
	bad["claude_env"] = "not a line"
	bad["plugins"] = []map[string]any{{"marketplace": "acme/skills", "ref": "a..b", "plugin": "skills@acme"}}
	rec := e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": bad})
	if strings.Contains(rec.Body.String(), "SECRET-NOT-A-KEY-123") || strings.Contains(rec.Body.String(), "not a line") {
		t.Errorf("the answer shows a login: %s", rec.Body.String())
	}
	p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "setup.signing_key", gen.InvalidFormat)
	expectField(t, p, "setup.claude_env", gen.InvalidFormat)
	expectField(t, p, "setup.plugins[0].ref", gen.InvalidRef)

	// A line break in a login would add lines to a file of the host.
	lines := setupBody()
	lines["gh_token"] = "ghp_x\nallow_merge_without_checks: true"
	p = expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": lines}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "setup.gh_token", gen.InvalidFormat)

	// A value over the bound of the contract is refused, by the schema or by the handler.
	long := setupBody()
	long["claude_json"] = "{\"k\":\"" + strings.Repeat("v", 70000) + "\"}"
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": long}), http.StatusBadRequest, gen.ValidationFailed)

	// The schema refuses slots out of their bounds.
	wrong := setupBody()
	wrong["codex_slots"] = 0
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": wrong}), http.StatusBadRequest, gen.ValidationFailed)

	// A name that is given must be a name.
	blank := setupBody()
	blank["runner_name"] = " "
	p = expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": blank}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "setup.runner_name", gen.Required)
}

func TestHostSetupNeedsOnlyTheChoiceOfPrograms(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, fake := setupHost(t, e)
	if done := e.startSetup(hostID, map[string]any{"agents": map[string]any{}, "git_name": "Person", "git_email": "person@example.com"}); done.State != "succeeded" {
		t.Fatalf("setup = %+v", done)
	}
	var runnerID uuid.UUID
	var name string
	if err := e.pool.QueryRow(t.Context(), `SELECT r.id, r.name FROM hosts h JOIN runners r ON r.id = h.runner_id WHERE h.id = $1`, hostID).Scan(&runnerID, &name); err != nil {
		t.Fatal(err)
	}
	if name != "vm" {
		t.Errorf("runner name = %q, want the name of the host", name)
	}
	if config := fake.Content("/etc/windkraft-runner/config.yaml"); strings.Contains(config, "allowed_repositories") {
		t.Errorf("config = %s", config)
	}

	// A program that is added gets its capacity. The slots of the one that exists stay.
	e.exec(`UPDATE runner_capacities SET slots = 4 WHERE runner_id = $1`, runnerID)
	if done := e.startSetup(hostID, map[string]any{"agents": map[string]any{"codex": true}, "codex_slots": 2}); done.State != "succeeded" {
		t.Fatalf("repeat = %+v", done)
	}
	var claude, codex int
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT slots FROM runner_capacities WHERE runner_id = $1 AND agent_type = 'claude'), (SELECT slots FROM runner_capacities WHERE runner_id = $1 AND agent_type = 'codex')`, runnerID).Scan(&claude, &codex); err != nil {
		t.Fatal(err)
	}
	if claude != 4 || codex != 2 {
		t.Errorf("slots: claude = %d, codex = %d", claude, codex)
	}
}

func TestHostSetupRegistersADeletedRunnerAgain(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, _ := setupHost(t, e)
	if done := e.startSetup(hostID, setupBody()); done.State != "succeeded" {
		t.Fatalf("setup = %+v", done)
	}
	var first uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT runner_id FROM hosts WHERE id = $1`, hostID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	// The runner is deleted: hosts.runner_id becomes NULL, the token file stays on the host.
	e.exec(`DELETE FROM runners WHERE id = $1`, first)
	if done := e.startSetup(hostID, setupBody()); done.State != "succeeded" {
		t.Fatalf("repeat = %+v", done)
	}
	var second *uuid.UUID
	var count int
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT runner_id FROM hosts WHERE id = $1), (SELECT count(*) FROM runners)`, hostID).Scan(&second, &count); err != nil {
		t.Fatal(err)
	}
	if second == nil || *second == first || count != 1 {
		t.Errorf("runner = %v (was %v), runners = %d", second, first, count)
	}
}

// setUpHost makes a host with a succeeded setup, and so with a runner.
func setUpHost(t *testing.T, e *commandEnv) (uuid.UUID, uuid.UUID, *setuptest.Host) {
	t.Helper()
	hostID, fake := setupHost(t, e)
	if done := e.startSetup(hostID, setupBody()); done.State != "succeeded" {
		t.Fatalf("setup = %+v", done)
	}
	var runnerID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT runner_id FROM hosts WHERE id = $1`, hostID).Scan(&runnerID); err != nil {
		t.Fatal(err)
	}
	return hostID, runnerID, fake
}

// liveRun puts a run that is running on the runner.
func (e *env) liveRun(runnerID uuid.UUID) {
	e.t.Helper()
	w := e.workflow("flow-live", "build")
	task := e.task(e.project("live", w.Id).Id, "active", "build")
	e.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
	        VALUES ($1, 'build', 'Build', $2, 'claude-live', 'claude', 'sonnet')`, task, runnerID)
	e.exec(`INSERT INTO runs (session_id, attempt, state, started_at) SELECT id, 1, 'running', now() FROM sessions WHERE runner_id = $1`, runnerID)
}

func (e *env) startOperation(hostID uuid.UUID, kind string) *httptest.ResponseRecorder {
	return e.do(http.MethodPost, "/hosts/"+hostID.String()+"/operations", map[string]any{"kind": kind})
}

func TestUpdateAndRemoveNeedASucceededSetup(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, _ := setupHost(t, e)
	for _, kind := range []string{"update", "remove"} {
		// A host that no setup of this server succeeded on, with no runner.
		p := expectProblem(t, e.startOperation(hostID, kind), http.StatusConflict, gen.Conflict)
		if !strings.Contains(deref(p.Detail), "was not set up from Windkraft") {
			t.Errorf("%s: %+v", kind, p)
		}
		// A runner_id alone is not enough: Ansible or a person may have set the host up.
		runner := e.runner("ansible-" + kind)
		e.exec(`UPDATE hosts SET runner_id = $2 WHERE id = $1`, hostID, runner)
		expectProblem(t, e.startOperation(hostID, kind), http.StatusConflict, gen.Conflict)
		// A setup that failed does not count either.
		e.exec(`INSERT INTO host_operations (host_id, kind, state, steps, ended_at) VALUES ($1, 'setup', 'failed', '[]', now())`, hostID)
	}
	if n := e.count(`SELECT count(*) FROM host_operations WHERE kind IN ('update', 'remove')`); n != 0 {
		t.Errorf("%d operations were created", n)
	}
}

func TestRemoveRefusesWhileARunIsActive(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, runnerID, fake := setUpHost(t, e)
	e.liveRun(runnerID)
	before := len(fake.Applied())
	p := expectProblem(t, e.startOperation(hostID, "remove"), http.StatusConflict, gen.Conflict)
	if !strings.Contains(deref(p.Detail), "A run is active on the runner of this host. Pause the runner on the Runners page, wait until its runs have ended, then remove it.") {
		t.Errorf("the refusal does not say what to do: %+v", p)
	}
	if len(fake.Applied()) != before || e.count(`SELECT count(*) FROM host_operations WHERE kind = 'remove'`) != 0 {
		t.Error("the refusal changed something")
	}
}

func TestRemoveAndUpdateOfASetUpHost(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, runnerID, fake := setUpHost(t, e)

	// An update runs on the host: the runner is disabled while it runs and enabled at the end.
	up := decode[gen.HostOperation](t, e.startOperation(hostID, "update"), http.StatusAccepted)
	if done := e.waitOperation(hostID, up.Id); done.State != "succeeded" {
		for _, s := range done.Steps {
			t.Logf("%s %s %s", s.Key, s.State, s.Message)
		}
		t.Fatal("the update failed")
	}
	var enabled bool
	if err := e.pool.QueryRow(t.Context(), `SELECT enabled FROM runners WHERE id = $1`, runnerID).Scan(&enabled); err != nil || !enabled {
		t.Fatalf("enabled = %v, %v", enabled, err)
	}

	// The record of a runner that a host holds cannot be deleted by itself.
	p := expectProblem(t, e.do(http.MethodDelete, "/runners/"+runnerID.String(), nil), http.StatusConflict, gen.InvalidState)
	if !strings.Contains(deref(p.Detail), "Remove runner") {
		t.Errorf("the refusal does not say what to do: %+v", p)
	}

	// A remove deletes the runner: another token, the host forgets it, the row stays for the history.
	var tokenBefore []byte
	if err := e.pool.QueryRow(t.Context(), `SELECT token_hash FROM runners WHERE id = $1`, runnerID).Scan(&tokenBefore); err != nil {
		t.Fatal(err)
	}
	rm := decode[gen.HostOperation](t, e.startOperation(hostID, "remove"), http.StatusAccepted)
	if done := e.waitOperation(hostID, rm.Id); done.State != "succeeded" {
		for _, s := range done.Steps {
			t.Logf("%s %s %s", s.Key, s.State, s.Message)
		}
		t.Fatal("the remove failed")
	}
	var tokenAfter []byte
	var hostRunner *uuid.UUID
	var deleted bool
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT deleted_at IS NOT NULL FROM runners WHERE id = $1), (SELECT token_hash FROM runners WHERE id = $1), (SELECT runner_id FROM hosts WHERE id = $2)`, runnerID, hostID).Scan(&deleted, &tokenAfter, &hostRunner); err != nil {
		t.Fatal(err)
	}
	if !deleted || hostRunner != nil || bytes.Equal(tokenBefore, tokenAfter) {
		t.Errorf("deleted = %v, host runner = %v, token changed = %v", deleted, hostRunner, !bytes.Equal(tokenBefore, tokenAfter))
	}
	expectProblem(t, e.do(http.MethodGet, "/runners/"+runnerID.String(), nil), http.StatusNotFound, gen.NotFound)
	// A second remove finds nothing to delete.
	again2 := decode[gen.HostOperation](t, e.startOperation(hostID, "remove"), http.StatusAccepted)
	done := e.waitOperation(hostID, again2.Id)
	if done.State != "succeeded" || !slices.ContainsFunc(done.Steps, func(s gen.HostStep) bool {
		return s.Key == "registration" && strings.Contains(s.Message, "already done")
	}) {
		t.Errorf("second remove = %+v", done)
	}
	if fake.UserExists {
		t.Error("the user is still on the host")
	}
	// The host record stays, and a later setup makes a new runner.
	if again := e.startSetup(hostID, setupBody()); again.State != "succeeded" {
		t.Fatalf("setup again = %+v", again)
	}
	var second uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT runner_id FROM hosts WHERE id = $1`, hostID).Scan(&second); err != nil || second == runnerID {
		t.Errorf("runner = %v, was %v, %v", second, runnerID, err)
	}
}

type dropRecorder struct {
	mu      sync.Mutex
	dropped []uuid.UUID
	// connected are the runners it lists as connected.
	connected []uuid.UUID
}

func (d *dropRecorder) Connected() []engine.ConnectedRunner {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []engine.ConnectedRunner
	for _, id := range d.connected {
		out = append(out, engine.ConnectedRunner{ID: id})
	}
	return out
}

func (d *dropRecorder) Drop(id uuid.UUID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropped = append(d.dropped, id)
}

func TestRegistrarControlsTheRunnerOfAHost(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hub := &dropRecorder{}
	hostID, runnerID, _ := setUpHost(t, e)
	// After the set-up, which waits for the runner to connect.
	e.api.Hosts().SetHub(hub)
	reg := e.api.Hosts().Registrar()
	ctx := t.Context()

	// Without a runner nothing changes.
	bare := e.connect("bare", setuptest.New())
	if was, err := reg.SetEnabled(ctx, bare, false); err != nil || was {
		t.Errorf("SetEnabled without a runner = %v, %v", was, err)
	}
	if n, err := reg.LiveRuns(ctx, bare); err != nil || n != 0 {
		t.Errorf("LiveRuns without a runner = %d, %v", n, err)
	}
	if err := reg.CutOff(ctx, bare); err != nil || len(hub.dropped) != 0 {
		t.Errorf("CutOff without a runner = %v, dropped %v", err, hub.dropped)
	}

	// A disconnected runner still has its identity.
	connection := func(of uuid.UUID, want hosts.RunnerConnection) {
		t.Helper()
		if of == hostID {
			want.RunnerID = runnerID
		}
		if got, err := reg.Connection(ctx, of); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Connection = %+v, %v, want %+v", got, err, want)
		}
	}
	connection(bare, hosts.RunnerConnection{})
	connection(hostID, hosts.RunnerConnection{})
	hub.connected = []uuid.UUID{runnerID}
	connection(hostID, hosts.RunnerConnection{Connected: true})
	e.exec(`UPDATE runners SET not_ready_cause = 'disk', not_ready_reason = 'the disk is full', not_ready_since = now() WHERE id = $1`, runnerID)
	connection(hostID, hosts.RunnerConnection{Connected: true, NotReady: "the disk is full"})
	e.exec(`UPDATE runners SET not_ready_cause = NULL, not_ready_reason = NULL, not_ready_since = NULL WHERE id = $1`, runnerID)

	e.exec(`UPDATE runners SET outside_hours_until = now() + interval '1 hour' WHERE id = $1`, runnerID)
	connection(hostID, hosts.RunnerConnection{Connected: true, OutsideHours: true})
	e.exec(`UPDATE runners SET outside_hours_until = NULL WHERE id = $1`, runnerID)

	// SetEnabled returns what the runner was.
	if on, err := reg.Enabled(ctx, hostID); err != nil || !on {
		t.Errorf("Enabled = %v, %v", on, err)
	}
	if was, err := reg.SetEnabled(ctx, hostID, false); err != nil || !was {
		t.Errorf("SetEnabled(false) was %v, %v", was, err)
	}
	if was, err := reg.SetEnabled(ctx, hostID, false); err != nil || was {
		t.Errorf("SetEnabled(false) again was %v, %v", was, err)
	}
	if was, err := reg.SetEnabled(ctx, hostID, true); err != nil || was {
		t.Errorf("SetEnabled(true) was %v, %v", was, err)
	}

	// LiveRuns counts the runs that run.
	e.liveRun(runnerID)
	if n, err := reg.LiveRuns(ctx, hostID); err != nil || n != 1 {
		t.Errorf("LiveRuns = %d, %v", n, err)
	}

	// RunnerOwnsToken: the hash of the runner, and no other.
	var hash []byte
	if err := e.pool.QueryRow(ctx, `SELECT token_hash FROM runners WHERE id = $1`, runnerID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if ok, err := reg.RunnerOwnsToken(ctx, hostID, hash); err != nil || !ok {
		t.Errorf("RunnerOwnsToken = %v, %v", ok, err)
	}
	other := e.runner("other")
	var otherHash []byte
	if err := e.pool.QueryRow(ctx, `SELECT token_hash FROM runners WHERE id = $1`, other).Scan(&otherHash); err != nil {
		t.Fatal(err)
	}
	if ok, err := reg.RunnerOwnsToken(ctx, hostID, otherHash); err != nil || ok {
		t.Errorf("RunnerOwnsToken of another runner = %v, %v", ok, err)
	}
	if ok, err := reg.RunnerOwnsToken(ctx, hostID, bytes.Repeat([]byte{1}, 32)); err != nil || ok {
		t.Errorf("RunnerOwnsToken of no runner = %v, %v", ok, err)
	}

	// A live run is no case of a remove, which waits for it: the delete refuses it too.
	if err := reg.CutOff(ctx, hostID); !isInvalidState(err) || len(hub.dropped) != 0 {
		t.Errorf("CutOff with a live run = %v", err)
	}
	e.exec(`UPDATE runs SET state = 'succeeded', ended_at = now()`)

	// CutOff: deleted, another token, dropped, forgotten by the host, the row kept.
	if err := reg.CutOff(ctx, hostID); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	var after []byte
	var hostRunner *uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT enabled FROM runners WHERE id = $1), (SELECT token_hash FROM runners WHERE id = $1), (SELECT runner_id FROM hosts WHERE id = $2)`, runnerID, hostID).Scan(&enabled, &after, &hostRunner); err != nil {
		t.Fatal(err)
	}
	if enabled || hostRunner != nil || bytes.Equal(hash, after) || len(after) == 0 {
		t.Errorf("enabled = %v, host runner = %v, token changed = %v", enabled, hostRunner, !bytes.Equal(hash, after))
	}
	if len(hub.dropped) != 1 || hub.dropped[0] != runnerID {
		t.Errorf("dropped = %v", hub.dropped)
	}
	if ok, err := reg.RunnerOwnsToken(ctx, hostID, hash); err != nil || ok {
		t.Errorf("the old token still belongs to the host: %v, %v", ok, err)
	}
	if has, err := reg.HasRunner(ctx, hostID); err != nil || has {
		t.Errorf("HasRunner = %v, %v", has, err)
	}
	// Again: nothing to cut, nothing dropped.
	if err := reg.CutOff(ctx, hostID); err != nil || len(hub.dropped) != 1 {
		t.Errorf("CutOff again = %v, dropped %v", err, hub.dropped)
	}
	if n := e.count(`SELECT count(*) FROM runners WHERE id = $1`, runnerID); n != 1 {
		t.Errorf("the runner row is gone")
	}
}

func TestRegistrarReadsTaskNumbers(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	w := e.workflow("flow-numbers", "build")
	task := e.task(e.project("numbers", w.Id).Id, "active", "build")
	got, err := e.api.Hosts().Registrar().TaskNumbers(t.Context(), []uuid.UUID{task, uuid.New()})
	if err != nil || len(got) != 1 || got[task] == 0 {
		t.Errorf("TaskNumbers = %v, %v", got, err)
	}
}

// The server stops while an update has disabled the runner: the operation says so when it starts again.
func TestARestartDuringAnUpdateLeavesTheNote(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, _ := setupHost(t, e)
	steps := `[{"key":"connect","state":"succeeded"},{"key":"drain","state":"succeeded"},{"key":"packages","state":"running"},{"key":"enable","state":"pending"}]`
	e.exec(`INSERT INTO host_operations (host_id, kind, state, steps) VALUES ($1, 'update', 'running', $2::jsonb)`, hostID, steps)
	// A remove has no runner to enable again.
	other := e.connect("other", setuptest.New())
	e.exec(`INSERT INTO host_operations (host_id, kind, state, steps) VALUES ($1, 'remove', 'running', $2::jsonb)`, other, steps)
	if err := e.api.Hosts().Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	var msg, removeMsg string
	if err := e.pool.QueryRow(t.Context(), `SELECT steps->2->>'message' FROM host_operations WHERE host_id = $1`, hostID).Scan(&msg); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT steps->2->>'message' FROM host_operations WHERE host_id = $1`, other).Scan(&removeMsg); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(msg, hosts.RunnerStaysDisabled) {
		t.Errorf("the message of the interrupted update = %q", msg)
	}
	if strings.Contains(removeMsg, "disabled") {
		t.Errorf("the message of the interrupted remove = %q", removeMsg)
	}
}

func isInvalidState(err error) bool {
	var pe *problem.Error
	return errors.As(err, &pe) && pe.Code == gen.InvalidState
}

func TestRemoveRefusesTheOnlyRunnerOfAProject(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	hostID, runnerID, fake := setUpHost(t, e)
	project := e.project("shop", e.workflow("flow", "build").Id)
	e.exec(`INSERT INTO project_runners (project_id, runner_id) VALUES ($1, $2)`, project.Id, runnerID)
	before := len(fake.Applied())
	p := expectProblem(t, e.startOperation(hostID, "remove"), http.StatusConflict, gen.InvalidState)
	if !strings.Contains(deref(p.Detail), "shop") {
		t.Errorf("the refusal does not name the project: %+v", p)
	}
	if len(fake.Applied()) != before || e.count(`SELECT count(*) FROM host_operations WHERE kind = 'remove'`) != 0 {
		t.Error("the refusal changed something")
	}
}

// A program with exactly one account gets it at the setup.
func TestHostSetupGivesAProgramItsOnlyAccount(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("work", "anthropic", "subscription", 20)), http.StatusCreated)
	hostID, _ := setupHost(t, e)
	if done := e.startSetup(hostID, setupBody()); done.State != "succeeded" {
		t.Fatalf("the setup failed: %+v", done.Steps)
	}
	if n := e.count("SELECT count(*) FROM runner_capacities WHERE agent_type = 'claude' AND account = 'work'"); n != 1 {
		t.Errorf("Claude Code capacities on the account = %d, want 1", n)
	}
	if n := e.count("SELECT count(*) FROM provider_accounts"); n != 1 {
		t.Errorf("provider accounts = %d, want 1", n)
	}
}

func TestHostAddsProgramThroughService(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	id, machine := setupHost(t, e)
	body := setupBody()
	body["agents"] = map[string]any{"claude": true}
	if op := e.startSetup(id, body); op.State != "succeeded" {
		t.Fatalf("setup: %+v", op.Steps)
	}
	e.api.Hosts().SetHub(e.hub)
	reg := e.api.Hosts().Registrar()
	for _, retry := range []bool{false, true} {
		if retry {
			if _, err := reg.SetEnabled(t.Context(), id, false); err != nil {
				t.Fatal(err)
			}
		}
		before := len(machine.History())
		op := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+id.String()+"/operations", map[string]any{"kind": "setup", "setup": map[string]string{"add_agent": "codex"}}), http.StatusAccepted)
		e.until(id, "restarting", func(h gen.Host) bool {
			if slices.Contains(machine.History()[before:], "systemctl restart windkraft-runner.service") {
				return true
			}
			if h.LastOperation != nil && h.LastOperation.Id == op.Id && h.LastOperation.State != "running" {
				t.Fatalf("before restart: %+v", h.LastOperation.Steps)
			}
			return false
		})
		if enabled, err := reg.Enabled(t.Context(), id); err != nil || enabled {
			t.Fatalf("during restart: %v, %v", enabled, err)
		}
		p := e.dial(strings.TrimSpace(machine.Content("/etc/windkraft-runner/token")))
		programs := []gen.AgentType{gen.Claude}
		if retry {
			programs = append(programs, gen.Codex)
		}
		p.send(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "1.2.3", AgentTypes: programs})
		if _, err := p.read(); err != nil {
			t.Fatal(err)
		}
		done := e.waitOperation(id, op.Id)
		_ = p.ws.CloseNow()
		if retry && done.State != "succeeded" || !retry && (done.State != "failed" || !strings.Contains(done.Steps[len(done.Steps)-1].Message, "did not report codex")) {
			t.Fatalf("retry %v: %+v", retry, done.Steps)
		}
		if enabled, err := reg.Enabled(t.Context(), id); err != nil || enabled == retry {
			t.Fatalf("after restart: %v, %v", enabled, err)
		}
	}
}

// addingService connects as the service of a host, starts the installation of Codex and brings it
// to the step that pauses the runner.
func (e *commandEnv) addingService(id uuid.UUID, token string) (*peer, gen.HostOperation, uuid.UUID) {
	e.t.Helper()
	p := e.dial(token)
	p.send(hostwire.HostHello{Type: wire.TypeHello, Role: hostwire.RoleHost, Version: "1.2.3", AddAgent: true})
	next[*hostwire.Welcome](p)
	e.until(id, "connected", func(h gen.Host) bool { return h.Connected })
	started := decode[gen.HostOperation](e.t, e.do(http.MethodPost, "/hosts/"+id.String()+"/operations", map[string]any{"kind": "setup", "setup": map[string]string{"add_agent": "codex"}}), http.StatusAccepted)
	op := next[*hostwire.HostOperation](p)
	p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op.ID, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateSucceeded}, {Key: "agents", State: gen.HostStepStateRunning}}})
	return p, started, op.ID
}

func (p *peer) setEnabled(op uuid.UUID, call int, on bool) {
	p.t.Helper()
	p.send(hostwire.HostCall{Type: hostwire.TypeHostCall, ID: op, Call: call, Method: hostwire.CallSetEnabled, Params: json.RawMessage(fmt.Sprintf(`{"enabled":%t}`, on))})
	if r := next[*hostwire.HostReply](p); r.Error != "" {
		p.t.Fatal(r.Error)
	}
}

// After the drain only the machine knows that the operation paused the runner. When it cannot
// resume the runner, the step says that it stays paused, and the installation can start again.
func TestAnInterruptedInstallationSaysTheRunnerStaysPaused(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		// stop is what ends the operation: the connection, the context of the operation, which a
		// time limit ends too, or the whole server.
		stop string
		// paused is set when a person had paused the runner, resumed when the machine resumed it in time.
		paused, resumed bool
	}{
		"connection":                 {stop: "connection"},
		"connection after resume":    {stop: "connection", resumed: true},
		"connection, paused before":  {stop: "connection", paused: true},
		"context":                    {stop: "context"},
		"server":                     {stop: "server"},
		"server after resume":        {stop: "server", resumed: true},
		"server, paused by a person": {stop: "server", paused: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			url := dbtest.NewMigrated(t)
			e := newCommandEnvOn(t, url)
			created, token := e.commandHost()
			id := created.Id
			e.exec(`UPDATE hosts SET runner_id = $1 WHERE id = $2`, e.runner("linked"), id)
			e.exec(`INSERT INTO host_operations (host_id, kind, state, steps, ended_at) VALUES ($1, 'setup', 'succeeded', '[]', now())`, id)
			if tc.paused {
				if _, err := e.api.Hosts().Registrar().SetEnabled(t.Context(), id, false); err != nil {
					t.Fatal(err)
				}
			}
			p, started, op := e.addingService(id, token)
			p.setEnabled(op, 1, false)
			if tc.resumed {
				p.setEnabled(op, 2, true)
			}
			message := "The connection to the machine was lost."
			switch tc.stop {
			case "connection":
				_ = p.ws.CloseNow()
			case "context":
				message = "did not end in time or the server stopped"
				e.api.Hosts().Close()
			case "server":
				message = "The server stopped during this step."
				steps, err := json.Marshal(e.host(id).LastOperation.Steps)
				if err != nil {
					t.Fatal(err)
				}
				e.api.Hosts().Close()
				// A server that was killed leaves the row as it was.
				e.exec(`UPDATE host_operations SET state = 'running', ended_at = NULL, steps = $2::jsonb WHERE id = $1`, started.Id, string(steps))
			}
			if tc.stop != "connection" {
				// The next server on the same database. Each one adds its own user.
				e.exec(`UPDATE users SET github_id = 2, github_login = 'before'`)
				e = newCommandEnvOn(t, url)
				if err := e.api.Hosts().Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			done := e.waitOperation(id, started.Id)
			step := done.Steps[len(done.Steps)-1]
			if done.State != gen.HostOperationStateFailed || step.Key != "agents" || !strings.Contains(step.Message, message) || strings.HasSuffix(step.Message, hosts.RunnerStaysDisabled) == tc.resumed {
				logSteps(t, done)
				t.Fatalf("operation = %s", done.State)
			}
			reg := e.api.Hosts().Registrar()
			if on, err := reg.Enabled(t.Context(), id); err != nil || on != tc.resumed {
				t.Fatalf("enabled = %v, %v", on, err)
			}

			// Again, after the person followed the note. Who keeps the runner paused finds it paused.
			if !tc.paused {
				if _, err := reg.SetEnabled(t.Context(), id, true); err != nil {
					t.Fatal(err)
				}
			}
			e.until(id, "gone", func(h gen.Host) bool { return !h.Connected })
			p, started, op = e.addingService(id, token)
			p.setEnabled(op, 1, false)
			if !tc.paused {
				p.setEnabled(op, 2, true)
			}
			p.send(hostwire.HostSteps{Type: hostwire.TypeHostSteps, ID: op, Steps: []gen.HostStep{{Key: "os", State: gen.HostStepStateSucceeded}, {Key: "agents", State: gen.HostStepStateSucceeded}}})
			p.send(hostwire.HostFinished{Type: hostwire.TypeHostFinished, ID: op, OK: true})
			if done := e.waitOperation(id, started.Id); done.State != gen.HostOperationStateSucceeded {
				logSteps(t, done)
				t.Fatalf("retry = %s", done.State)
			}
			if on, err := reg.Enabled(t.Context(), id); err != nil || on == tc.paused {
				t.Fatalf("after the retry: enabled = %v, %v", on, err)
			}
		})
	}
}

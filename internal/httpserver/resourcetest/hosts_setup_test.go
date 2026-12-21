// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
)

// setupHost makes a host entry that points to a fake Debian host, with its host key pinned.
func setupHost(t *testing.T, e *env, version string) (uuid.UUID, *setuptest.Host) {
	t.Helper()
	s, err := setup.New(setup.Options{Version: version, ServerURL: "https://windkraft.example.com", Registrar: e.api.Hosts().Registrar()})
	if err != nil {
		t.Fatal(err)
	}
	e.api.Hosts().SetSetup(s)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("vm", "127.0.0.1", 22)), http.StatusCreated)
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(created.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	fake := setuptest.New()
	vm := hoststest.Start(t, pub, nil)
	vm.Handle(fake.Answer)
	upd := map[string]any{"name": "vm", "address": vm.Addr, "port": vm.Port, "login_user": "root"}
	decode[gen.Host](t, e.do(http.MethodPut, "/hosts/"+created.Id.String(), upd), http.StatusOK)
	e.exec(`UPDATE hosts SET host_key = $2 WHERE id = $1`, created.Id, vm.HostKeyLine())
	return created.Id, fake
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
	e := newHostsEnv(t)
	hostID, fake := setupHost(t, e, "0.7.1")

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

	// The runner exists once, the host points to it, and Codex and Antigravity have no slots yet.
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
	if slots["claude"] != 1 || slots["codex"] != 0 || slots["antigravity"] != 0 || len(slots) != 3 {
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
	e := newHostsEnv(t)
	hostID, _ := setupHost(t, e, "0.7.1")
	path := "/hosts/" + hostID.String() + "/operations"

	// A setup without a form, and a check with one.
	expectField(t, expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup"}), http.StatusBadRequest, gen.ValidationFailed), "setup", gen.Required)
	expectField(t, expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "check", "setup": setupBody()}), http.StatusBadRequest, gen.ValidationFailed), "setup", gen.InvalidFormat)
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "update"}), http.StatusBadRequest, gen.ValidationFailed)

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

	// The schema refuses an empty list of repositories before the handler runs.
	none := setupBody()
	none["allowed_repositories"] = []string{}
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup", "setup": none}), http.StatusBadRequest, gen.ValidationFailed)
}

func TestHostSetupRegistersADeletedRunnerAgain(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	hostID, _ := setupHost(t, e, "0.7.1")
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

// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func newHostsEnv(t *testing.T) *env {
	t.Helper()
	key := bytes.Repeat([]byte{9}, 32)
	return newEnvOptions(t, nil, nil, nil, nil, httpserver.WithHostsKey(key))
}

// addHost adds a host that waits for its command.
func (e *env) addHost(name string) gen.Host {
	e.t.Helper()
	return decode[gen.Host](e.t, e.do(http.MethodPost, "/hosts", map[string]any{"name": name}), http.StatusCreated)
}

func (e *env) waitOperation(hostID, opID uuid.UUID) gen.HostOperation {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		op := decode[gen.HostOperation](e.t, e.do(http.MethodGet, "/hosts/"+hostID.String()+"/operations/"+opID.String(), nil), http.StatusOK)
		if op.State != "running" {
			return op
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the operation does not end: %+v", op)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHostsAreOffWithoutAMasterKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := expectProblem(t, e.do(http.MethodGet, "/hosts", nil), http.StatusConflict, gen.Conflict)
	if !strings.Contains(deref(p.Detail), "WINDKRAFT_HOSTS_SECRET") {
		t.Errorf("detail = %q", deref(p.Detail))
	}
	expectProblem(t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "a"}), http.StatusConflict, gen.Conflict)
}

func TestHostLifecycle(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)

	created := e.addHost("build")
	id := created.Id.String()

	// A field that an earlier release took for SSH is refused, and an answer holds none of them.
	for field, value := range map[string]any{"connection": "ssh", "address": "a.example.com", "port": 22, "login_user": "admin", "key_source": "generate", "private_key": "x"} {
		p := expectProblem(t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "old", field: value}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, field, gen.InvalidFormat)
	}
	e.addHost("old")
	for _, path := range []string{"/hosts", "/hosts/" + id} {
		body := e.do(http.MethodGet, path, nil).Body.String()
		for _, bad := range []string{"connection", "address", `"port"`, "login_user", "public_key", "host_key", "private"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s shows %q: %s", path, bad, body)
			}
		}
	}

	p := expectProblem(t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "build"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "name", gen.NotUnique)
	p = expectProblem(t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "  "}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "name", gen.InvalidFormat)

	list := decode[gen.HostList](t, e.do(http.MethodGet, "/hosts", nil), http.StatusOK)
	if len(list.Items) != 2 || list.Items[0].Name != "build" || list.Items[1].Name != "old" {
		t.Errorf("list = %+v", list.Items)
	}

	got := decode[gen.Host](t, e.do(http.MethodPut, "/hosts/"+id, map[string]any{"name": " build-2 "}), http.StatusOK)
	if got.Name != "build-2" {
		t.Errorf("renamed = %+v", got)
	}
	p = expectProblem(t, e.do(http.MethodPut, "/hosts/"+id, map[string]any{"name": "old"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "name", gen.NotUnique)
	expectProblem(t, e.do(http.MethodPut, "/hosts/"+uuid.NewString(), map[string]any{"name": "x"}), http.StatusNotFound, gen.NotFound)

	// The routes of the host key are gone, and so is the move.
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		if rec := e.do(method, "/hosts/"+id+"/host-key", map[string]any{"fingerprint": "SHA256:x"}); rec.Code != http.StatusNotFound {
			t.Errorf("%s host-key = %d", method, rec.Code)
		}
	}
	expectProblem(t, e.do(http.MethodPost, "/hosts/"+id+"/operations", map[string]any{"kind": "move"}), http.StatusBadRequest, gen.ValidationFailed)

	if rec := e.do(http.MethodDelete, "/hosts/"+id, nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
	expectProblem(t, e.do(http.MethodGet, "/hosts/"+id, nil), http.StatusNotFound, gen.NotFound)
}

// A host shows the platform of its runner, and none without a runner or without a report.
func TestAHostShowsThePlatformOfItsRunner(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	ids := map[string]string{}
	for _, name := range []string{"reported", "silent", "bare"} {
		ids[name] = e.addHost(name).Id.String()
	}
	for name, platform := range map[string]any{"reported": "kubernetes", "silent": nil} {
		runner := uuid.New()
		e.exec(`INSERT INTO runners (id, name, enabled, token_hash, platform) VALUES ($1, $2, true, sha256($2::text::bytea), $3)`, runner, name, platform)
		e.exec(`UPDATE hosts SET runner_id = $1 WHERE id = $2`, runner, ids[name])
	}
	for name, want := range map[string]string{"reported": `"platform":"kubernetes"`, "silent": `"platform":null`, "bare": `"platform":null`} {
		if body := e.do(http.MethodGet, "/hosts/"+ids[name], nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s lacks %s: %s", name, want, body)
		}
	}
	list := decode[gen.HostList](t, e.do(http.MethodGet, "/hosts", nil), http.StatusOK)
	for _, h := range list.Items {
		if got := h.Platform; (h.Name == "reported") != (got != nil && *got == gen.RunnerPlatformKubernetes) {
			t.Errorf("list: platform of %s = %v", h.Name, got)
		}
	}
}

func TestHostOneOperationAtATime(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	id := e.connect("busy", setuptest.New())
	path := "/hosts/" + id.String() + "/operations"
	e.exec(`INSERT INTO host_operations (host_id, kind) VALUES ($1, 'check')`, id)
	p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "check"}), http.StatusConflict, gen.Conflict)
	if !strings.Contains(deref(p.Detail), "already running") {
		t.Errorf("detail = %q", deref(p.Detail))
	}
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"kind": "setup"}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/hosts/"+uuid.NewString()+"/operations", map[string]any{"kind": "check"}), http.StatusNotFound, gen.NotFound)
}

func TestRestartFailsTheRunningOperation(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	created := e.addHost("cut")
	steps := `[{"key":"connect","state":"succeeded","message":"ok"},{"key":"privileges","state":"running","message":""},{"key":"os","state":"pending","message":""}]`
	var opID uuid.UUID
	if err := e.pool.QueryRow(t.Context(),
		`INSERT INTO host_operations (host_id, kind, steps) VALUES ($1, 'check', $2) RETURNING id`, created.Id, steps).Scan(&opID); err != nil {
		t.Fatal(err)
	}
	sub := e.bus.Subscribe(t.Context())

	if err := hosts.NewHandlers(e.pool, e.bus, nil, bytes.Repeat([]byte{9}, 32)).Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	op := decode[gen.HostOperation](t, e.do(http.MethodGet, "/hosts/"+created.Id.String()+"/operations/"+opID.String(), nil), http.StatusOK)
	if op.State != "failed" || op.EndedAt == nil || len(op.Steps) != 3 {
		t.Fatalf("operation = %+v", op)
	}
	want := []gen.HostStepState{"succeeded", "failed", "skipped"}
	for i, s := range op.Steps {
		if s.State != want[i] {
			t.Errorf("step %s is %s, want %s", s.Key, s.State, want[i])
		}
	}
	if ev := recv(t, sub, "host event"); ev.Kind != "host" || ev.ID != created.Id {
		t.Errorf("event = %+v", ev)
	}
	// The host can run a new operation.
	e.exec(`INSERT INTO host_operations (host_id, kind) VALUES ($1, 'check')`, created.Id)
}

// The clock of the database can step back, so the operation written second can
// have the earlier started_at and the lower id. Operations from before the
// upgrade have no write order, and their times decide.
func TestTheLastOperationOfAHostIgnoresTheClock(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                string
		firstOld, secondOld bool
		wantLast            gen.HostOperationKind
	}{
		{name: "the clock stepped back", wantLast: "logins"},
		{name: "the clock stepped back after the upgrade", firstOld: true, wantLast: "logins"},
		{name: "both are from before the upgrade", firstOld: true, secondOld: true, wantLast: "setup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newHostsEnv(t)
			host := e.addHost("build")

			insert := func(kind, age string, old bool) {
				e.exec(`INSERT INTO host_operations (id, host_id, kind, state, steps, started_at, ended_at)
					VALUES (uuidv7($3::text::interval), $1, $2, 'succeeded', '[]', now() + $3::text::interval, now())`, host.Id, kind, age)
				// 0 is what the upgrade leaves on the rows it finds.
				if old {
					e.exec(`UPDATE host_operations SET write_order = 0 WHERE host_id = $1 AND kind = $2`, host.Id, kind)
				}
			}
			insert("setup", "0", tc.firstOld)
			insert("logins", "-1 hour", tc.secondOld)

			got := decode[gen.Host](t, e.do(http.MethodGet, "/hosts/"+host.Id.String(), nil), http.StatusOK)
			if got.LastOperation == nil || got.LastOperation.Kind != tc.wantLast {
				t.Errorf("last operation = %+v, want %s", got.LastOperation, tc.wantLast)
			}
		})
	}
}

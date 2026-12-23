// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func newHostsEnv(t *testing.T) *env {
	t.Helper()
	key := bytes.Repeat([]byte{9}, 32)
	return newEnvOptions(t, nil, nil, nil, nil, httpserver.WithHostsKey(key))
}

func hostBody(name, address string, port int) map[string]any {
	return map[string]any{"name": name, "address": address, "port": port, "login_user": "admin", "key_source": "generate"}
}

func goodHostAnswers() map[string]hoststest.Answer {
	return map[string]hoststest.Answer{
		"sudo -n true":        {},
		"cat /etc/os-release": {Out: "PRETTY_NAME=\"Debian GNU/Linux 13\"\nID=debian\nVERSION_ID=\"13\"\n"},
		"uname -m":            {Out: "aarch64\n"},
		"cat /proc/1/comm":    {Out: "systemd\n"},
		"df -Pk /var/lib":     {Out: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1 1 20971520 5% /\n"},
	}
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
	if !strings.Contains(p.Title, "WINDKRAFT_HOSTS_SECRET") {
		t.Errorf("title = %q", p.Title)
	}
	expectProblem(t, e.do(http.MethodPost, "/hosts", hostBody("a", "a.example.com", 22)), http.StatusConflict, gen.Conflict)
}

func TestHostLifecycleAndKeys(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)

	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("build", "build.example.com", 2222)), http.StatusCreated)
	if *created.Port != 2222 || *created.LoginUser != "admin" || !strings.HasPrefix(*created.PublicKey, "ssh-ed25519 ") || created.HostKeyFingerprint != nil {
		t.Errorf("host = %+v", created)
	}
	id := created.Id.String()

	// The private key never leaves: not in an answer, and not as plain text in the row.
	for _, path := range []string{"/hosts", "/hosts/" + id} {
		body := e.do(http.MethodGet, path, nil).Body.String()
		for _, bad := range []string{"PRIVATE", "private", "ciphertext"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s shows %q: %s", path, bad, body)
			}
		}
	}
	var stored []byte
	if err := e.pool.QueryRow(t.Context(), "SELECT private_key_ciphertext FROM hosts WHERE id = $1", created.Id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("OPENSSH")) || bytes.Contains(stored, []byte("ed25519")) {
		t.Error("the stored key is not encrypted")
	}

	// The same name twice, a bad address and a bad user are refused.
	p := expectProblem(t, e.do(http.MethodPost, "/hosts", hostBody("build", "other.example.com", 22)), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "name", gen.NotUnique)
	bad := hostBody("x", "not a host!", 22)
	bad["login_user"] = "Admin User"
	p = expectProblem(t, e.do(http.MethodPost, "/hosts", bad), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "address", gen.InvalidFormat)
	expectProblem(t, e.do(http.MethodPost, "/hosts", hostBody("y", "y.example.com", 70000)), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "login_user", gen.InvalidFormat)

	// A pasted key must not have a passphrase.
	private, public, err := hosts.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	paste := hostBody("pasted", "pasted.example.com", 22)
	paste["key_source"], paste["private_key"] = "paste", string(private)
	pasted := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", paste), http.StatusCreated)
	if *pasted.PublicKey != public {
		t.Errorf("public key = %q, want %q", *pasted.PublicKey, public)
	}
	paste["name"], paste["private_key"] = "broken", "garbage"
	expectField(t, expectProblem(t, e.do(http.MethodPost, "/hosts", paste), http.StatusBadRequest, gen.ValidationFailed), "private_key", gen.InvalidFormat)
	missing := hostBody("missing", "m.example.com", 22)
	missing["key_source"] = "paste"
	expectField(t, expectProblem(t, e.do(http.MethodPost, "/hosts", missing), http.StatusBadRequest, gen.ValidationFailed), "private_key", gen.Required)

	list := decode[gen.HostList](t, e.do(http.MethodGet, "/hosts", nil), http.StatusOK)
	if len(list.Items) != 2 || list.Items[0].Name != "build" || list.Items[1].Name != "pasted" {
		t.Errorf("list = %+v", list.Items)
	}

	// An update keeps the key unless a new one is sent.
	upd := map[string]any{"name": "build-2", "address": "build2.example.com", "port": 22, "login_user": "root"}
	got := decode[gen.Host](t, e.do(http.MethodPut, "/hosts/"+id, upd), http.StatusOK)
	if got.Name != "build-2" || *got.LoginUser != "root" || *got.PublicKey != *created.PublicKey {
		t.Errorf("updated = %+v", got)
	}
	upd["key_source"] = "generate"
	got = decode[gen.Host](t, e.do(http.MethodPut, "/hosts/"+id, upd), http.StatusOK)
	if *got.PublicKey == *created.PublicKey {
		t.Error("a new key was not made")
	}
	expectProblem(t, e.do(http.MethodPut, "/hosts/"+uuid.NewString(), upd), http.StatusNotFound, gen.NotFound)

	if rec := e.do(http.MethodDelete, "/hosts/"+id, nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
	expectProblem(t, e.do(http.MethodGet, "/hosts/"+id, nil), http.StatusNotFound, gen.NotFound)
	if strings.Contains(e.logs.String(), "PRIVATE") {
		t.Error("a key is in the log")
	}
}

func TestHostCheckPinsTheHostKey(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	sub := e.bus.Subscribe(t.Context())

	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("vm", "127.0.0.1", 22)), http.StatusCreated)
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*created.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	vm := hoststest.Start(t, pub, goodHostAnswers())
	upd := map[string]any{"name": "vm", "address": vm.Addr, "port": vm.Port, "login_user": "admin"}
	decode[gen.Host](t, e.do(http.MethodPut, "/hosts/"+created.Id.String(), upd), http.StatusOK)
	base := "/hosts/" + created.Id.String()

	// The first check stops at the host key and shows its fingerprint.
	op := decode[gen.HostOperation](t, e.do(http.MethodPost, base+"/operations", map[string]any{"kind": "check"}), http.StatusAccepted)
	if op.State != "running" || len(op.Steps) != 6 || op.StartedBy == nil || *op.StartedBy != e.user.ID {
		t.Errorf("started = %+v", op)
	}
	done := e.waitOperation(created.Id, op.Id)
	if done.State != "failed" || done.Steps[0].State != "failed" || done.Steps[1].State != "skipped" {
		t.Fatalf("first check = %+v", done)
	}
	host := decode[gen.Host](t, e.do(http.MethodGet, base, nil), http.StatusOK)
	if host.PendingHostKeyFingerprint == nil || host.HostKeyFingerprint != nil || host.LastOperation == nil || host.LastOperation.Id != op.Id {
		t.Fatalf("host = %+v", host)
	}
	fp := *host.PendingHostKeyFingerprint
	if !strings.Contains(done.Steps[0].Message, fp) {
		t.Errorf("message %q lacks %s", done.Steps[0].Message, fp)
	}
	sawHostEvent := false
	for len(sub) > 0 {
		if ev := <-sub; ev.Kind == "host" && ev.ID == created.Id {
			sawHostEvent = true
		}
	}
	if !sawHostEvent {
		t.Error("no host event")
	}

	// A wrong fingerprint does not pin.
	expectProblem(t, e.do(http.MethodPost, base+"/host-key", map[string]any{"fingerprint": "SHA256:wrong"}), http.StatusConflict, gen.Conflict)
	pinned := decode[gen.Host](t, e.do(http.MethodPost, base+"/host-key", map[string]any{"fingerprint": fp}), http.StatusOK)
	if pinned.HostKeyFingerprint == nil || *pinned.HostKeyFingerprint != fp || pinned.PendingHostKeyFingerprint != nil {
		t.Errorf("pinned = %+v", pinned)
	}
	expectProblem(t, e.do(http.MethodPost, base+"/host-key", map[string]any{"fingerprint": fp}), http.StatusConflict, gen.InvalidState)

	// Now the whole check passes.
	op = decode[gen.HostOperation](t, e.do(http.MethodPost, base+"/operations", map[string]any{"kind": "check"}), http.StatusAccepted)
	done = e.waitOperation(created.Id, op.Id)
	if done.State != "succeeded" {
		t.Fatalf("second check = %+v", done)
	}
	for _, s := range done.Steps {
		if s.State != "succeeded" {
			t.Errorf("step %s is %s: %s", s.Key, s.State, s.Message)
		}
	}

	// A pinned key that is not the one the host shows is refused, and nothing runs on the host.
	before := len(vm.Commands())
	e.exec(`UPDATE hosts SET host_key = $2 WHERE id = $1`, created.Id, strings.TrimSpace(string(hoststest.MarshalKey(hoststest.NewSigner(t)))))
	op = decode[gen.HostOperation](t, e.do(http.MethodPost, base+"/operations", map[string]any{"kind": "check"}), http.StatusAccepted)
	done = e.waitOperation(created.Id, op.Id)
	if done.State != "failed" || !strings.Contains(done.Steps[0].Message, "changed") || len(vm.Commands()) != before {
		t.Fatalf("changed key = %+v (commands %d, was %d)", done, len(vm.Commands()), before)
	}

	// A new address forgets the pin.
	upd["port"] = vm.Port + 1
	moved := decode[gen.Host](t, e.do(http.MethodPut, base, upd), http.StatusOK)
	if moved.HostKeyFingerprint != nil {
		t.Error("a new port kept the pin")
	}
	e.exec(`UPDATE hosts SET pending_host_key = host_key WHERE id = $1`, created.Id)
	forgot := decode[gen.Host](t, e.do(http.MethodDelete, base+"/host-key", nil), http.StatusOK)
	if forgot.HostKeyFingerprint != nil || forgot.PendingHostKeyFingerprint != nil {
		t.Errorf("forgotten = %+v", forgot)
	}
}

func TestHostOneOperationAtATime(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("busy", "127.0.0.1", 22)), http.StatusCreated)
	e.exec(`INSERT INTO host_operations (host_id, kind) VALUES ($1, 'check')`, created.Id)
	p := expectProblem(t, e.do(http.MethodPost, "/hosts/"+created.Id.String()+"/operations", map[string]any{"kind": "check"}), http.StatusConflict, gen.Conflict)
	if !strings.Contains(p.Title, "already running") {
		t.Errorf("title = %q", p.Title)
	}
	expectProblem(t, e.do(http.MethodPost, "/hosts/"+created.Id.String()+"/operations", map[string]any{"kind": "setup"}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/hosts/"+uuid.NewString()+"/operations", map[string]any{"kind": "check"}), http.StatusNotFound, gen.NotFound)
}

func TestRestartFailsTheRunningOperation(t *testing.T) {
	t.Parallel()
	e := newHostsEnv(t)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("cut", "127.0.0.1", 22)), http.StatusCreated)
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
			host := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("build", "build.example.com", 22)), http.StatusCreated)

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

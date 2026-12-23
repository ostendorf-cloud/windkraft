// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func init() {
	// Set before any test runs, so the tests that wait on an operation poll fast and nothing races.
	hostPoll = 2 * time.Millisecond
}

const (
	privateKeyText = "-----BEGIN OPENSSH PRIVATE KEY-----\nTHE-PRIVATE-KEY-BODY\n-----END OPENSSH PRIVATE KEY-----\n"
	publicKeyText  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPublic windkraft"
)

var (
	buildHostID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1")
	otherHostID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f2")
	operationID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f3")
)

// hostsAPI is a stateful fake of the host operations.
type hostsAPI struct {
	mu    sync.Mutex
	hosts []gen.Host
	// conflict makes every host request answer 409, as a server without a master key does.
	conflict bool
	// polls is the steps of the operation for each read; the last one repeats. final is the state after the last.
	polls  [][]gen.HostStep
	final  gen.HostOperationState
	signIn []gen.HostSignIn
	reads  int
	// pendingAfter is set on the host when the operation ends.
	pendingAfter string
	// bodies maps "METHOD path" to the last body.
	bodies map[string]string
	f      *fakeServer
}

func fakeHost(id uuid.UUID, name string) gen.Host {
	fp, address, port, user, key := "SHA256:pinnedfingerprint", "build.example.com", 2222, "admin", publicKeyText
	return gen.Host{
		Id: id, Name: name, Connection: gen.HostConnectionSsh, Address: &address, Port: &port, LoginUser: &user, PublicKey: &key, HostKeyFingerprint: &fp,
		CreatedAt: checkedOld, UpdatedAt: checkedOld,
	}
}

func newHostsAPI(t *testing.T) (*hostsAPI, map[string]string) {
	t.Helper()
	api := &hostsAPI{hosts: []gen.Host{fakeHost(buildHostID, "build-01"), fakeHost(otherHostID, "build-02")}, bodies: map[string]string{}, final: gen.HostOperationStateSucceeded}
	f, srv := newFake(t)
	api.f = f
	f.answer = api.answer
	return api, envFor(srv)
}

func (h *hostsAPI) body(key string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bodies[key]
}

func (h *hostsAPI) operation() gen.HostOperation {
	i := min(h.reads, len(h.polls)-1)
	state := gen.HostOperationStateRunning
	if h.reads >= len(h.polls) {
		state = h.final
	}
	op := gen.HostOperation{Id: operationID, HostId: buildHostID, Kind: gen.HostOperationKindCheck, State: state, StartedAt: checkedOld, Steps: []gen.HostStep{}}
	if len(h.polls) > 0 {
		op.Steps = h.polls[i]
	}
	if state == gen.HostOperationStateSucceeded && len(h.signIn) > 0 {
		op.SignIn = &h.signIn
	}
	return op
}

func (h *hostsAPI) answer(w http.ResponseWriter, req *http.Request) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := req.URL.Path
	if !strings.HasPrefix(p, "/v1/hosts") {
		return false
	}
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if h.conflict {
		writeProblem(w, http.StatusConflict, gen.Conflict, "Hosts are off: set WINDKRAFT_HOSTS_SECRET")
		return true
	}
	h.bodies[req.Method+" "+p] = h.f.lastBody()
	rest := strings.TrimPrefix(strings.TrimPrefix(p, "/v1/hosts"), "/")
	idText, action, _ := strings.Cut(rest, "/")
	if action == "command" && req.Method == http.MethodPost {
		reply(201, gen.HostCommand{Command: "curl -fsSL https://w.example.com/v1/host-install | sudo sh -s -- --token wke_example", ExpiresAt: checkedOld})
		return true
	}
	if idText == "" {
		switch req.Method {
		case http.MethodGet:
			reply(200, gen.HostList{Items: h.hosts})
		case http.MethodPost:
			var in gen.HostCreate
			_ = json.Unmarshal([]byte(h.f.lastBody()), &in)
			created := fakeHost(uuid.New(), in.Name)
			created.Address, created.LoginUser, created.HostKeyFingerprint = in.Address, in.LoginUser, nil
			if in.Port != nil {
				created.Port = in.Port
			}
			if in.Connection != nil && *in.Connection == gen.HostConnectionCommand {
				created.Connection, created.Port, created.PublicKey = gen.HostConnectionCommand, nil, nil
			}
			reply(201, created)
		}
		return true
	}
	var host *gen.Host
	for i := range h.hosts {
		if h.hosts[i].Id.String() == idText {
			host = &h.hosts[i]
		}
	}
	if host == nil {
		writeProblem(w, 404, gen.NotFound, "not found")
		return true
	}
	switch {
	case action == "" && req.Method == http.MethodGet:
		reply(200, *host)
	case action == "" && req.Method == http.MethodPut:
		var in gen.HostUpdate
		_ = json.Unmarshal([]byte(h.f.lastBody()), &in)
		host.Name, host.Address, host.LoginUser = in.Name, in.Address, in.LoginUser
		if in.Port != nil {
			host.Port = in.Port
		}
		reply(200, *host)
	case action == "" && req.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case action == "host-key" && req.Method == http.MethodPost:
		var in gen.HostKeyConfirm
		_ = json.Unmarshal([]byte(h.f.lastBody()), &in)
		host.HostKeyFingerprint, host.PendingHostKeyFingerprint = &in.Fingerprint, nil
		reply(200, *host)
	case action == "host-key" && req.Method == http.MethodDelete:
		host.HostKeyFingerprint, host.PendingHostKeyFingerprint = nil, nil
		reply(200, *host)
	case action == "operations" && req.Method == http.MethodPost:
		h.reads = 0
		var in gen.HostOperationStart
		_ = json.Unmarshal([]byte(h.f.lastBody()), &in)
		op := h.operation()
		op.Kind, op.State = in.Kind, gen.HostOperationStateRunning
		op.Steps = []gen.HostStep{}
		reply(202, op)
	case strings.HasPrefix(action, "operations/") && req.Method == http.MethodGet:
		if strings.TrimPrefix(action, "operations/") != operationID.String() {
			writeProblem(w, 404, gen.NotFound, "not found")
			return true
		}
		op := h.operation()
		h.reads++
		if op.State != gen.HostOperationStateRunning && h.pendingAfter != "" {
			host.PendingHostKeyFingerprint, host.HostKeyFingerprint = &h.pendingAfter, nil
		}
		reply(200, op)
	default:
		return false
	}
	return true
}

func step(key string, state gen.HostStepState, msg string) gen.HostStep {
	return gen.HostStep{Key: key, State: state, Message: msg}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHostsListKeepsALongNameInItsRow(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.hosts[0].Name = longName
	pending := "SHA256:waiting"
	api.hosts[1].HostKeyFingerprint, api.hosts[1].PendingHostKeyFingerprint = nil, &pending
	runnerRef := runnerID
	api.hosts[0].RunnerId = &runnerRef
	ended := checkedOld.Add(time.Minute)
	api.hosts[0].LastOperation = &gen.HostOperation{Kind: gen.HostOperationKindCheck, State: gen.HostOperationStateSucceeded, StartedAt: checkedOld, EndedAt: &ended}
	res := run(t, env, "", "hosts", "list")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	lines := strings.Split(strings.TrimRight(res.out, "\n"), "\n")
	if len(lines) != 3 || strings.ContainsRune(res.out, 0x1b) {
		t.Fatalf("a row broke or an escape got through:\n%q", res.out)
	}
	for _, want := range []string{"HOST KEY", "RUNNER", "LAST OPERATION"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("header lacks %s: %s", want, lines[0])
		}
	}
	for _, want := range []string{buildHostID.String(), "that-goes-on-and-on", "build.example.com:2222", "admin", "pinned SHA256:pinnedfingerprint", runnerRef.String(), "check succeeded 2026-12-21T09:01:00Z"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("row 1 lacks %q: %s", want, lines[1])
		}
	}
	if !strings.Contains(lines[2], "waits for confirmation SHA256:waiting") || !strings.Contains(lines[2], " -") {
		t.Errorf("row 2: %s", lines[2])
	}
	api.hosts[1].PendingHostKeyFingerprint = nil
	if res := run(t, env, "", "hosts", "list"); !strings.Contains(res.out, "none") {
		t.Errorf("a host without a key does not say none: %s", res.out)
	}
	var got []gen.Host
	if res := run(t, env, "", "hosts", "list", "-o", "json"); json.Unmarshal([]byte(res.out), &got) != nil || len(got) != 2 {
		t.Errorf("json = %s", res.out)
	}
}

func TestHostsShowHasThePublicKeyAndTheSteps(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.hosts[0].LastOperation = &gen.HostOperation{
		Kind: gen.HostOperationKindCheck, State: gen.HostOperationStateFailed, StartedAt: checkedOld,
		Steps: []gen.HostStep{step("connect", gen.HostStepStateSucceeded, "connected"), step("os", gen.HostStepStateFailed, "Debian 11\nis too old")},
	}
	res := run(t, env, "", "hosts", "show", "build-01")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{publicKeyText, "connect", "succeeded", "Debian 11 is too old", "pinned SHA256:pinnedfingerprint", "STEP"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if res := run(t, env, "", "hosts", "show", "nobody"); res.code != 1 || !strings.Contains(res.errOut, `no host named "nobody"`) {
		t.Errorf("unknown host: %d %s", res.code, res.errOut)
	}
	var got gen.Host
	if res := run(t, env, "", "hosts", "show", buildHostID.String(), "-o", "json"); json.Unmarshal([]byte(res.out), &got) != nil || got.Id != buildHostID {
		t.Errorf("json = %s", res.out)
	}
}

func TestHostsCreateWithAKeyFileNeverPrintsTheKey(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	keyFile := writeFile(t, "key", privateKeyText)
	args := []string{"hosts", "create", "--name", "new", "--address", "10.0.0.7", "--user", "root", "--private-key-file", keyFile}
	res := run(t, env, "", args...)
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var sent gen.HostCreate
	if err := json.Unmarshal([]byte(api.body("POST /v1/hosts")), &sent); err != nil || *sent.KeySource != gen.Paste || sent.PrivateKey == nil || *sent.PrivateKey != privateKeyText {
		t.Fatalf("body = %s, %v", api.body("POST /v1/hosts"), err)
	}
	if sent.Port == nil || *sent.Port != 22 || sent.Name != "new" || *sent.LoginUser != "root" {
		t.Errorf("body = %+v", sent)
	}
	asJSON := run(t, env, "", append(args, "-o", "json")...)
	// A 409 and a bad file print no key either.
	api.mu.Lock()
	api.conflict = true
	api.mu.Unlock()
	refused := run(t, env, "", args...)
	for name, r := range map[string]result{"text": res, "json": asJSON, "conflict": refused} {
		if strings.Contains(r.out+r.errOut, "THE-PRIVATE-KEY-BODY") {
			t.Errorf("%s: the private key was printed:\n%s%s", name, r.out, r.errOut)
		}
	}
	if refused.code != 1 || !strings.Contains(refused.errOut, "WINDKRAFT_HOSTS_SECRET") {
		t.Errorf("409: %d %q", refused.code, refused.errOut)
	}
	var h gen.Host
	if json.Unmarshal([]byte(asJSON.out), &h) != nil || h.Name != "new" {
		t.Errorf("json = %s", asJSON.out)
	}
}

func TestHostsCreateGenerateKeyPrintsThePublicKey(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	res := run(t, env, "", "hosts", "create", "--name", "new", "--address", "10.0.0.7", "--port", "2200", "--user", "admin", "--generate-key")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{publicKeyText, "authorized_keys", "hosts operation"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	var sent map[string]any
	_ = json.Unmarshal([]byte(api.body("POST /v1/hosts")), &sent)
	if sent["key_source"] != "generate" || sent["port"] != float64(2200) {
		t.Errorf("body = %v", sent)
	}
	if _, ok := sent["private_key"]; ok {
		t.Errorf("a generated key sends a private key: %v", sent)
	}
}

func TestHostsCreateRefusesWrongFlags(t *testing.T) {
	t.Parallel()
	_, env := newHostsAPI(t)
	key := writeFile(t, "key", privateKeyText)
	base := []string{"hosts", "create", "--name", "n", "--address", "a", "--user", "u"}
	for name, args := range map[string][]string{
		"no key source": base,
		"both":          append(append([]string{}, base...), "--generate-key", "--private-key-file", key),
		"no name":       {"hosts", "create", "--address", "a", "--user", "u", "--generate-key"},
		"bad port":      append(append([]string{}, base...), "--generate-key", "--port", "70000"),
		"empty file":    append(append([]string{}, base...), "--private-key-file", writeFile(t, "empty", "\n")),
		"missing file":  append(append([]string{}, base...), "--private-key-file", filepath.Join(t.TempDir(), "none")),
	} {
		if res := run(t, env, "", args...); res.code != 2 {
			t.Errorf("%s: code %d, %s", name, res.code, res.errOut)
		}
	}
}

func TestHostsListAndShowACommandHost(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	seen, serviceVersion := checkedOld, "1.2.3"
	api.hosts = []gen.Host{
		{Id: buildHostID, Name: longName, Connection: gen.HostConnectionCommand, Connected: true, LastSeenAt: &seen, ServiceVersion: &serviceVersion},
		{Id: otherHostID, Name: "waiting", Connection: gen.HostConnectionCommand},
	}
	res := run(t, env, "", "hosts", "list")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	lines := strings.Split(strings.TrimRight(res.out, "\n"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "command, connected") || !strings.Contains(lines[2], "command, waits for the machine") {
		t.Errorf("list = %q", res.out)
	}
	res = run(t, env, "", "hosts", "show", buildHostID.String())
	if res.code != 0 || !strings.Contains(res.out, "1.2.3") || !strings.Contains(res.out, "command, connected") {
		t.Errorf("show: %d %s %s", res.code, res.out, res.errOut)
	}
}

func TestHostsCreateWithCommandPrintsTheCommand(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	res := run(t, env, "", "hosts", "create", "--name", "pc", "--command")
	if res.code != 0 || !strings.Contains(res.out, "sudo sh -s -- --token wke_example") {
		t.Errorf("create: %d %s %s", res.code, res.out, res.errOut)
	}
	if got := api.body("POST /v1/hosts"); got != `{"connection":"command","name":"pc"}` {
		t.Errorf("body = %s", got)
	}
	res = run(t, env, "", "hosts", "command", "build-01")
	if res.code != 0 || !strings.Contains(res.out, "wke_example") {
		t.Errorf("command: %d %s %s", res.code, res.out, res.errOut)
	}
}

func TestHostsCreateWithCommandRefusesTheFlagsOfSSH(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	for _, args := range [][]string{
		{"--address", "a"}, {"--user", "u"}, {"--port", "22"}, {"--generate-key"}, {"--private-key-file", "k"},
	} {
		res := run(t, env, "", append([]string{"hosts", "create", "--name", "pc", "--command"}, args...)...)
		if res.code != 2 {
			t.Errorf("%v: code %d, %s", args, res.code, res.errOut)
		}
	}
	if got := api.body("POST /v1/hosts"); got != "" {
		t.Errorf("a request was sent: %s", got)
	}
}

func TestHostsUpdateSendsTheOldPortAndNoKey(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	res := run(t, env, "", "hosts", "update", "build-01", "--address", "10.0.0.9")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	raw := api.body("PUT /v1/hosts/" + buildHostID.String())
	var sent map[string]any
	_ = json.Unmarshal([]byte(raw), &sent)
	if sent["port"] != float64(2222) || sent["address"] != "10.0.0.9" || sent["name"] != "build-01" || sent["login_user"] != "admin" {
		t.Errorf("body = %s", raw)
	}
	if strings.Contains(raw, "key_source") || strings.Contains(raw, "private_key") {
		t.Errorf("the body carries a key: %s", raw)
	}
	// A key file sets paste and the key, and the key is not printed.
	keyFile := writeFile(t, "key", privateKeyText)
	res = run(t, env, "", "hosts", "update", "build-01", "--private-key-file", keyFile, "--port", "22")
	var withKey gen.HostUpdate
	_ = json.Unmarshal([]byte(api.body("PUT /v1/hosts/"+buildHostID.String())), &withKey)
	if res.code != 0 || withKey.KeySource == nil || *withKey.KeySource != gen.Paste || withKey.PrivateKey == nil || *withKey.PrivateKey != privateKeyText || *withKey.Port != 22 {
		t.Errorf("update with a key: %d %+v %s", res.code, withKey, res.errOut)
	}
	if strings.Contains(res.out+res.errOut, "THE-PRIVATE-KEY-BODY") {
		t.Error("the private key was printed")
	}
	if res := run(t, env, "", "hosts", "update", "build-01"); res.code != 2 {
		t.Errorf("update without a flag: %d", res.code)
	}
}

func TestHostsDeleteConfirmAndForgetKey(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	if res := run(t, env, "", "hosts", "confirm-key", "build-01", "--fingerprint", "SHA256:new"); res.code != 0 || !strings.Contains(res.out, "pinned SHA256:new") {
		t.Errorf("confirm-key: %d %s %s", res.code, res.out, res.errOut)
	}
	if got := api.body("POST /v1/hosts/" + buildHostID.String() + "/host-key"); got != `{"fingerprint":"SHA256:new"}` {
		t.Errorf("confirm body = %s", got)
	}
	if res := run(t, env, "", "hosts", "confirm-key", "build-01"); res.code != 2 {
		t.Errorf("confirm-key without a fingerprint: %d", res.code)
	}
	if res := run(t, env, "", "hosts", "forget-key", "build-01"); res.code != 0 || !strings.Contains(res.out, "host key none") {
		t.Errorf("forget-key: %d %s %s", res.code, res.out, res.errOut)
	}
	if res := run(t, env, "", "hosts", "delete", "build-02"); res.code != 0 || !strings.Contains(res.out, "Deleted host build-02") {
		t.Errorf("delete: %d %s %s", res.code, res.out, res.errOut)
	}
}

func TestHostsOperationCheckWaitPrintsTheStepsAndExitsByState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		final gen.HostOperationState
		code  int
	}{{gen.HostOperationStateSucceeded, 0}, {gen.HostOperationStateFailed, 1}} {
		api, env := newHostsAPI(t)
		api.final = tc.final
		api.polls = [][]gen.HostStep{
			{step("connect", gen.HostStepStateRunning, ""), step("os", gen.HostStepStatePending, "")},
			{step("connect", gen.HostStepStateRunning, "")},
			{step("connect", gen.HostStepStateSucceeded, "connected"), step("os", gen.HostStepStateRunning, "")},
			{step("connect", gen.HostStepStateSucceeded, "connected"), step("os", gen.HostStepStateSucceeded, "Debian 13")},
		}
		res := run(t, env, "", "hosts", "operation", "build-01", "check", "--wait")
		if res.code != tc.code {
			t.Errorf("%s: code %d, want %d: %s", tc.final, res.code, tc.code, res.errOut)
		}
		for _, want := range []string{"Started check " + operationID.String(), "connect running", "connect succeeded connected", "os running", "os succeeded Debian 13"} {
			if !strings.Contains(res.out, want) {
				t.Errorf("%s: output lacks %q:\n%s", tc.final, want, res.out)
			}
		}
		if n := strings.Count(res.out, "connect running"); n != 1 {
			t.Errorf("%s: connect running printed %d times:\n%s", tc.final, n, res.out)
		}
		if tc.code == 1 && !strings.Contains(res.errOut, "check operation failed") {
			t.Errorf("error = %q", res.errOut)
		}
	}
}

func TestHostsOperationCheckHintsAtAWaitingKey(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.final, api.pendingAfter = gen.HostOperationStateFailed, "SHA256:shown"
	api.polls = [][]gen.HostStep{{step("connect", gen.HostStepStateFailed, "the host key SHA256:shown is new")}}
	res := run(t, env, "", "hosts", "operation", "build-01", "check", "--wait")
	want := "hosts confirm-key " + buildHostID.String() + " --fingerprint SHA256:shown"
	if res.code != 1 || !strings.Contains(res.out, want) {
		t.Errorf("code %d, output lacks %q:\n%s", res.code, want, res.out)
	}
}

func TestHostsOperationSetup(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.polls = [][]gen.HostStep{{step("install", gen.HostStepStateSucceeded, "done")}}
	api.signIn = []gen.HostSignIn{{AgentType: gen.Claude, Command: "sudo -u windkraft -H claude auth login"}}
	setup := writeFile(t, "setup.json", `{"runner_name":"build-01","allowed_repositories":["o/r"],"agents":{},"gh_token":"ghp_THE-SETUP-SECRET"}`)

	if res := run(t, env, "", "hosts", "operation", "build-01", "setup"); res.code != 2 || !strings.Contains(res.errOut, "--setup-file") {
		t.Errorf("setup without a file: %d %s", res.code, res.errOut)
	}
	if res := run(t, env, "", "hosts", "operation", "build-01", "check", "--setup-file", setup); res.code != 2 || !strings.Contains(res.errOut, "only for setup") {
		t.Errorf("check with a file: %d %s", res.code, res.errOut)
	}
	if res := run(t, env, "", "hosts", "operation", "build-01", "restart"); res.code != 2 {
		t.Errorf("unknown kind: %d", res.code)
	}
	bad := writeFile(t, "bad.json", `{"runner_name":"x","gh_tokn":"ghp_THE-SETUP-SECRET"}`)
	res := run(t, env, "", "hosts", "operation", "build-01", "setup", "--setup-file", bad)
	if res.code != 2 || !strings.Contains(res.errOut, "gh_tokn") || strings.Contains(res.out+res.errOut, "SECRET") {
		t.Errorf("bad file: %d %s", res.code, res.errOut)
	}
	if n := api.body("POST /v1/hosts/" + buildHostID.String() + "/operations"); n != "" {
		t.Errorf("a refused command sent a request: %s", n)
	}

	res = run(t, env, "", "hosts", "operation", "build-01", "setup", "--setup-file", setup, "--wait")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var sent gen.HostOperationStart
	_ = json.Unmarshal([]byte(api.body("POST /v1/hosts/"+buildHostID.String()+"/operations")), &sent)
	if sent.Kind != gen.HostOperationKindSetup || sent.Setup == nil || sent.Setup.GhToken == nil || *sent.Setup.GhToken != "ghp_THE-SETUP-SECRET" {
		t.Errorf("sent = %+v", sent)
	}
	for _, want := range []string{
		"install succeeded done", "claude: sudo -u windkraft -H claude auth login", "as the user windkraft",
		"windkraft providers list", "windkraft providers add", "windkraft providers attach", "set it in the web app",
	} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if strings.Contains(res.out+res.errOut, "SECRET") {
		t.Error("a secret of the setup file was printed")
	}
}

func TestHostsOperationWithoutWaitPrintsTheIDAndJSON(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	res := run(t, env, "", "hosts", "operation", "build-01", "update")
	if res.code != 0 || !strings.Contains(res.out, "Started update "+operationID.String()) || !strings.Contains(res.out, "hosts operation show "+buildHostID.String()+" "+operationID.String()) {
		t.Errorf("%d %s %s", res.code, res.out, res.errOut)
	}
	var started gen.HostOperationStart
	_ = json.Unmarshal([]byte(api.body("POST /v1/hosts/"+buildHostID.String()+"/operations")), &started)
	if started.Kind != gen.HostOperationKindUpdate || started.Setup != nil {
		t.Errorf("sent = %+v", started)
	}
	api.polls = [][]gen.HostStep{{step("connect", gen.HostStepStateSucceeded, "ok")}}
	res = run(t, env, "", "hosts", "operation", "build-01", "check", "--wait", "-o", "json")
	var op gen.HostOperation
	if err := json.Unmarshal([]byte(res.out), &op); err != nil || op.State != gen.HostOperationStateSucceeded {
		t.Errorf("json = %s, %v", res.out, err)
	}
}

func TestHostsOperationShowCallsThePathWithBothIDs(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.polls = [][]gen.HostStep{{step("connect", gen.HostStepStateSucceeded, "connected")}}
	api.final = gen.HostOperationStateSucceeded
	api.reads = 1
	res := run(t, env, "", "hosts", "operation", "show", "build-01", operationID.String())
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if req := res.out; !strings.Contains(req, "connect") || !strings.Contains(req, "succeeded") {
		t.Errorf("output:\n%s", req)
	}
	if got := api.f.last().URL.Path; got != "/v1/hosts/"+buildHostID.String()+"/operations/"+operationID.String() {
		t.Errorf("path = %s", got)
	}
	if res := run(t, env, "", "hosts", "operation", "show", "build-01", "nope"); res.code != 2 {
		t.Errorf("a wrong operation ID: %d", res.code)
	}
	if res := run(t, env, "", "hosts", "operation", "show", "build-01"); res.code == 0 {
		t.Error("show without an operation ID succeeded")
	}
	var got gen.HostOperation
	if res := run(t, env, "", "hosts", "operation", "show", "build-01", operationID.String(), "-o", "json"); json.Unmarshal([]byte(res.out), &got) != nil || got.Id != operationID {
		t.Errorf("json = %s", res.out)
	}
}

func TestHostsOperationWaitCanceledNamesTheOperation(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.polls = [][]gen.HostStep{{step("connect", gen.HostStepStateRunning, "")}}
	api.final = gen.HostOperationStateRunning
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for api.f.count() < 4 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	code := execute(ctx, []string{"hosts", "operation", "build-01", "check", "--wait"}, strings.NewReader(""), &out, &errOut, lookup)
	if code != 1 || !strings.Contains(errOut.String(), "operation show "+buildHostID.String()+" "+operationID.String()) {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func TestHostsOperationSetupSendsTheSmallestFile(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	setup := writeFile(t, "setup.json", `{"agents":{}}`)
	if res := run(t, env, "", "hosts", "operation", "build-01", "setup", "--setup-file", setup); res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	// Nothing is filled in by the command: the server names the runner and chooses the defaults.
	if got := api.body("POST /v1/hosts/" + buildHostID.String() + "/operations"); !strings.Contains(got, `"setup":{"agents":{}}`) {
		t.Errorf("sent = %s", got)
	}
}

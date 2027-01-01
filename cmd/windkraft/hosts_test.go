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
	// bodies maps "METHOD path" to the last body.
	bodies map[string]string
	f      *fakeServer
}

func fakeHost(id uuid.UUID, name string) gen.Host {
	return gen.Host{Id: id, Name: name, CreatedAt: checkedOld, UpdatedAt: checkedOld}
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
		host.Name = in.Name
		reply(200, *host)
	case action == "" && req.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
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
	seen := checkedOld
	api.hosts[0].Name = longName
	api.hosts[0].Connected, api.hosts[0].LastSeenAt = true, &seen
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
	for _, want := range []string{"CONNECTION", "RUNNER", "LAST OPERATION"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("header lacks %s: %s", want, lines[0])
		}
	}
	for _, gone := range []string{"ADDRESS", "USER", "HOST KEY"} {
		if strings.Contains(lines[0], gone) {
			t.Errorf("header has %s: %s", gone, lines[0])
		}
	}
	for _, want := range []string{buildHostID.String(), "that-goes-on-and-on", " connected", runnerRef.String(), "check succeeded 2026-12-21T09:01:00Z"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("row 1 lacks %q: %s", want, lines[1])
		}
	}
	if !strings.Contains(lines[2], "never connected") || !strings.Contains(lines[2], " -") {
		t.Errorf("row 2: %s", lines[2])
	}
	api.hosts[1].LastSeenAt = &seen
	if res := run(t, env, "", "hosts", "list"); !strings.Contains(res.out, "not connected since 2026-12-21T09:00:00Z") {
		t.Errorf("a host that is gone does not say since when: %s", res.out)
	}
	var got []gen.Host
	if res := run(t, env, "", "hosts", "list", "-o", "json"); json.Unmarshal([]byte(res.out), &got) != nil || len(got) != 2 {
		t.Errorf("json = %s", res.out)
	}
}

func TestHostsShowHasTheConnectionAndTheSteps(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	seen, serviceVersion := checkedOld, "1.2.3"
	api.hosts[0].Connected, api.hosts[0].LastSeenAt, api.hosts[0].ServiceVersion = true, &seen, &serviceVersion
	api.hosts[0].LastOperation = &gen.HostOperation{
		Kind: gen.HostOperationKindCheck, State: gen.HostOperationStateFailed, StartedAt: checkedOld,
		Steps: []gen.HostStep{step("connect", gen.HostStepStateSucceeded, "the machine"), step("os", gen.HostStepStateFailed, "Debian 11\nis too old")},
	}
	res := run(t, env, "", "hosts", "show", "build-01")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{"1.2.3", "connected", "Debian 11 is too old", "STEP"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	for _, gone := range []string{"address", "login user", "host key", "public key"} {
		if strings.Contains(res.out, gone) {
			t.Errorf("output has %q:\n%s", gone, res.out)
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

func TestHostsCreatePrintsTheCommand(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	res := run(t, env, "", "hosts", "create", "--name", "pc")
	if res.code != 0 || !strings.Contains(res.out, "sudo sh -s -- --token wke_example") {
		t.Errorf("create: %d %s %s", res.code, res.out, res.errOut)
	}
	if got := api.body("POST /v1/hosts"); got != `{"name":"pc"}` {
		t.Errorf("body = %s", got)
	}
	res = run(t, env, "", "hosts", "command", "build-01")
	if res.code != 0 || !strings.Contains(res.out, "wke_example") {
		t.Errorf("command: %d %s %s", res.code, res.out, res.errOut)
	}
	if res := run(t, env, "", "hosts", "create"); res.code != 2 {
		t.Errorf("create without a name: %d", res.code)
	}
	api.mu.Lock()
	api.conflict = true
	api.mu.Unlock()
	if res := run(t, env, "", "hosts", "create", "--name", "pc"); res.code != 1 || !strings.Contains(res.errOut, "WINDKRAFT_HOSTS_SECRET") {
		t.Errorf("409: %d %q", res.code, res.errOut)
	}
}

func TestHostsRefuseWhatOnlySSHUsed(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	var args [][]string
	for _, flag := range [][]string{{"--command"}, {"--address", "x"}, {"--user", "u"}, {"--port", "22"}, {"--generate-key"}, {"--private-key-file", "k"}} {
		args = append(args, append([]string{"hosts", "create", "--name", "pc"}, flag...))
	}
	for _, flag := range [][]string{{"--address", "x"}, {"--user", "u"}, {"--port", "22"}, {"--private-key-file", "k"}} {
		args = append(args, append([]string{"hosts", "update", "build-01", "--name", "pc"}, flag...))
	}
	args = append(args,
		[]string{"hosts", "confirm-key", "build-01", "--fingerprint", "SHA256:x"},
		[]string{"hosts", "forget-key", "build-01"},
		[]string{"hosts", "operation", "build-01", "move"},
	)
	for _, a := range args {
		if res := run(t, env, "", a...); res.code != 2 {
			t.Errorf("%v: code %d, %s", a, res.code, res.errOut)
		}
	}
	if n := api.f.count(); n != 0 {
		t.Errorf("a refused command sent %d requests", n)
	}
}

func TestHostsUpdateRenamesAndDeleteRemoves(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	if res := run(t, env, "", "hosts", "update", "build-01", "--name", "build-main"); res.code != 0 || !strings.Contains(res.out, "Updated host build-main") {
		t.Errorf("update: %d %s %s", res.code, res.out, res.errOut)
	}
	if got := api.body("PUT /v1/hosts/" + buildHostID.String()); got != `{"name":"build-main"}` {
		t.Errorf("body = %s", got)
	}
	if res := run(t, env, "", "hosts", "update", "build-02"); res.code != 2 {
		t.Errorf("update without a name: %d", res.code)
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

func TestHostsShowNamesAProgramItsRunnerLacks(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	runner := fakeRunner(workstationRunnerID, "workstation")
	runner.Capacity[1].SignIn = gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: ptr(string(gen.ProgramMissing))}
	api.hosts[0].RunnerId = &runner.Id
	api.f.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/v1/runners/"+runner.Id.String() {
			return api.answer(w, req)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(runner)
		return true
	}
	res := run(t, env, "", "hosts", "show", "build-01")
	if res.code != 0 || !strings.Contains(res.out, "codex") || !strings.Contains(res.out, "program_missing (install the program on the runner)") {
		t.Errorf("code %d: %s\n%s", res.code, res.errOut, res.out)
	}
	var got struct {
		Runner gen.Runner `json:"runner"`
	}
	js := run(t, env, "", "hosts", "show", "build-01", "-o", "json")
	if err := json.Unmarshal([]byte(js.out), &got); err != nil || len(got.Runner.Capacity) != 2 || got.Runner.Capacity[1].SignIn.Reason == nil || *got.Runner.Capacity[1].SignIn.Reason != "program_missing" {
		t.Errorf("json = %s, %v", js.out, err)
	}
}

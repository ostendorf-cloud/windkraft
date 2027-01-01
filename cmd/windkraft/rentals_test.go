// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

func init() { rentalPoll = time.Millisecond }

const (
	enrollToken = "wke_canary-enroll-token" //nolint:gosec // A made-up value of the tests.
	// sshPublicKey is a key made for the tests.
	sshPublicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f person@example.com\n"
)

var (
	rentalID     = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e1")
	rentalHostID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e2")
	rentedRunner = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e3")
)

// renterEnv is the environment of a person with hcloud, ssh and an SSH key.
func renterEnv(t *testing.T, computer *hetznertest.Computer) map[string]string {
	t.Helper()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519.pub"), []byte(sshPublicKey), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"PATH": computer.Bin, "HOME": home}
}

// rentalsAPI is a server with one rental, its host and its runner.
type rentalsAPI struct {
	t        *testing.T
	f        *fakeServer
	computer *hetznertest.Computer
	env      map[string]string

	mu      sync.Mutex
	rental  *gen.Rental
	host    gen.Host
	runner  gen.Runner
	project *hetznertest.Cloud
	// signedIn are the programs somebody signed in.
	signedIn map[gen.AgentType]bool
	// checks counts the sign-in checks, and signInAfter is the one after which everybody is signed in.
	checks, signInAfter int
	setups              []gen.HostSetup
	setupFails          int
	tokens, ends        int
	// lacks is a program the runner does not report until everybody is signed in.
	lacks gen.AgentType
	// waits is what the end of the rental waits for, one text for each read.
	waits []string
}

func newRentalsAPI(t *testing.T) *rentalsAPI {
	t.Helper()
	f, srv := newFake(t)
	project := hetznertest.New(t)
	r := &rentalsAPI{t: t, f: f, project: project, computer: hetznertest.NewComputer(t, project), signedIn: map[gen.AgentType]bool{}, signInAfter: 2}
	r.env = envFor(srv)
	for k, v := range renterEnv(t, r.computer) {
		r.env[k] = v
	}
	r.env["XDG_CONFIG_HOME"] = t.TempDir()
	f.answer = r.answer
	f.runners = []gen.Runner{{Id: uuid.New(), Name: "a", Priority: 3, Capacity: []gen.RunnerCapacityState{}}, {Id: uuid.New(), Name: "b", Priority: -7, Capacity: []gen.RunnerCapacityState{}}}
	r.computer.OnEnroll(r.enroll)
	return r
}

func (r *rentalsAPI) enroll(address, token string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if address != "https://w.example.com/v1/host-install" || token != enrollToken {
		return errors.New("the install script refuses this token")
	}
	r.host.Connected = true
	return nil
}

func (r *rentalsAPI) answer(w http.ResponseWriter, req *http.Request) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	reply := func(status int, v any) bool {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
		return true
	}
	refuse := func(title string) bool {
		writeProblem(w, http.StatusConflict, gen.Conflict, title)
		return true
	}
	read := func(v any) {
		if err := json.Unmarshal([]byte(r.f.lastBody()), v); err != nil {
			r.t.Errorf("%s %s: %v", req.Method, req.URL.Path, err)
		}
	}
	ended := r.rental != nil && r.rental.State == gen.RentalEnded
	switch req.Method + " " + strings.TrimPrefix(req.URL.Path, "/v1") {
	case "GET /rental-offers":
		return reply(200, gen.RentalOffer{
			ServerType: req.URL.Query().Get("server_type"), Location: req.URL.Query().Get("location"), Hours: 4, Cores: 16, MemoryGb: 32, Currency: "EUR",
			ServerPriceHourly: 0.099, Ipv4PriceHourly: 0.001, HighestCost: 0.4,
		})
	case "GET /rentals":
		list := gen.RentalList{Items: []gen.Rental{}}
		if r.rental != nil && ended == (req.URL.Query().Get("state") == "ended") {
			list.Items = append(list.Items, *r.rental)
		}
		return reply(200, list)
	case "POST /rentals":
		var in gen.RentalCreate
		read(&in)
		r.rental = &gen.Rental{
			Id: rentalID, Name: in.Name, State: gen.RentalPreparing, HostId: &rentalHostID, ServerType: in.ServerType, Location: in.Location, Hours: in.Hours,
			Slots: in.Slots, Priority: in.Priority, CreatedAt: checkedOld, PriceHourly: 0.1, Currency: "EUR", RunningTasks: []gen.RentalTask{}, RunnersUrl: new("https://w.example.com/runners"),
		}
		r.host = fakeHost(rentalHostID, in.Name)
		return reply(201, r.rental)
	case "POST /rentals/" + rentalID.String() + "/confirm-project":
		var in gen.RentalProjectConfirm
		read(&in)
		if !slices.Contains(r.project.Left(), hetznertest.Firewalls+"/"+jsonNumber(in.FirewallId)) {
			return refuse("The token of this server does not see the firewall of the rental")
		}
		ends := checkedOld.Add(4 * time.Hour)
		r.rental.State, r.rental.EndsAt = gen.RentalActive, &ends
		return reply(200, r.rental)
	case "GET /rentals/" + rentalID.String():
		if len(r.waits) > 0 {
			r.rental.WaitingFor, r.waits = &r.waits[0], r.waits[1:]
		} else if r.rental.State == gen.RentalEnding {
			r.rental.State, r.rental.WaitingFor, r.rental.EndedAt = gen.RentalEnded, nil, new(checkedOld)
		}
		return reply(200, r.rental)
	case "POST /rentals/" + rentalID.String() + "/stop":
		r.ends++
		r.rental.State = gen.RentalEnding
		return reply(200, r.rental)
	case "GET /hosts/" + rentalHostID.String():
		return reply(200, r.host)
	case "POST /hosts/" + rentalHostID.String() + "/command":
		var in gen.HostCommandCreate
		read(&in)
		if in.ExpiresInSeconds == nil || *in.ExpiresInSeconds != 600 {
			r.t.Errorf("the command is asked for %v seconds", in.ExpiresInSeconds)
		}
		r.tokens++
		return reply(201, gen.HostCommand{Command: "curl -fsSL https://w.example.com/v1/host-install | sudo sh -s -- --token " + enrollToken, Token: enrollToken, ExpiresAt: checkedOld})
	case "POST /hosts/" + rentalHostID.String() + "/operations":
		var in gen.HostOperationStart
		read(&in)
		r.setups = append(r.setups, *in.Setup)
		op := gen.HostOperation{Id: operationID, HostId: rentalHostID, Kind: in.Kind, State: gen.HostOperationStateRunning, StartedAt: checkedOld, Steps: []gen.HostStep{}}
		running := op
		if op.State = gen.HostOperationStateSucceeded; len(r.setups) <= r.setupFails {
			op.State = gen.HostOperationStateFailed
		}
		r.host.LastOperation = &op
		if op.State == gen.HostOperationStateSucceeded {
			r.register()
		}
		return reply(202, running)
	case "GET /hosts/" + rentalHostID.String() + "/operations/" + operationID.String():
		return reply(200, r.host.LastOperation)
	case "GET /runners":
		if r.rental == nil || r.rental.RunnerId == nil {
			return false
		}
		return reply(200, gen.RunnerList{Items: []gen.Runner{r.runner}})
	case "GET /runners/" + rentedRunner.String():
		return reply(200, r.runner)
	case "POST /runners/" + rentedRunner.String() + "/sign-in-check":
		if r.checks++; r.checks == r.signInAfter {
			r.signedIn[gen.Claude], r.signedIn[gen.Codex], r.signedIn[gen.Antigravity] = true, true, true
		}
		r.show()
		w.WriteHeader(http.StatusAccepted)
		return true
	case "PUT /runners/" + rentedRunner.String():
		var in gen.RunnerWrite
		read(&in)
		for i, c := range r.runner.Capacity {
			if in.Capacity[i].Slots > 0 && c.SignIn.State != gen.RunnerSignInStateSignedIn {
				r.t.Errorf("%s got slots before its sign-in", c.AgentType)
			}
			r.runner.Capacity[i].Slots = in.Capacity[i].Slots
		}
		return reply(200, r.runner)
	}
	return false
}

func jsonNumber(n int64) string {
	data, _ := json.Marshal(n)
	return string(data)
}

// register is what the set-up does: a runner with the accounts of the rental and no slots.
func (r *rentalsAPI) register() {
	r.rental.RunnerId = &rentedRunner
	r.runner = gen.Runner{Id: rentedRunner, Name: r.rental.Name, Enabled: true}
	for _, s := range r.rental.Slots {
		command := "windkraft-runner sign-in " + string(s.AgentType)
		r.runner.Capacity = append(r.runner.Capacity, gen.RunnerCapacityState{AgentType: s.AgentType, Account: s.Account, SignInCommand: &command})
	}
	r.show()
}

func (r *rentalsAPI) show() {
	for i, c := range r.runner.Capacity {
		r.runner.Capacity[i].SignIn = gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut}
		if r.signedIn[c.AgentType] {
			r.runner.Capacity[i].SignIn.State = gen.RunnerSignInStateSignedIn
		} else if c.AgentType == r.lacks {
			r.runner.Capacity[i].SignIn = gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: ptr(string(gen.ProgramMissing))}
		}
	}
}

// slots is what the runner takes at once, for each program.
func (r *rentalsAPI) slots() map[gen.AgentType]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[gen.AgentType]int{}
	for _, c := range r.runner.Capacity {
		out[c.AgentType] = c.Slots
	}
	return out
}

func (r *rentalsAPI) get() gen.Rental {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rental == nil {
		return gen.Rental{}
	}
	return *r.rental
}

func (r *rentalsAPI) run(args ...string) result { return run(r.t, r.env, "", args...) }

// answerWith runs the command in a terminal where somebody answers the question.
func (r *rentalsAPI) answerWith(text string, args ...string) result {
	var out, errOut bytes.Buffer
	lookup := func(k string) (string, bool) { v, ok := r.env[k]; return v, ok }
	a := &app{stdin: strings.NewReader(text), stdout: &out, stderr: &errOut, lookup: lookup, terminal: new(true)}
	return result{a.run(r.t.Context(), args), out.String(), errOut.String()}
}

func (r *rentalsAPI) knownHosts() string {
	return filepath.Join(r.env["XDG_CONFIG_HOME"], "windkraft", "rentals", rentalID.String()+".known_hosts")
}

var startArgs = []string{"rentals", "start", "--name", "burst-1", "--location", "fsn1", "--hours", "4", "--slots", "claude=4,codex=2"}

func startWith(more ...string) []string { return append(slices.Clone(startArgs), more...) }

func TestRentalsStartBuysAndSetsUpAServer(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	r.computer.Booting(2)
	got := r.answerWith("y\n", startWith("--hcloud-context", "rentals")...)
	if got.code != 0 {
		t.Fatalf("start = %d\n%s\n%s", got.code, got.out, got.errOut)
	}
	for _, want := range []string{
		"cpx62 in fsn1, 16 cores, 32 GB memory", "0.1000 EUR for each started hour", "0.40 EUR for 4 h", "Each further started hour then costs 0.1000 EUR", "Rent this server? [y/N]",
		"codex: open https://w.example.com/runners", "claude: ssh -t ", "'sudo -u windkraft -i windkraft-runner sign-in claude'",
		"claude is signed in and takes work: 4 slots", "The rental burst-1 is ready",
	} {
		if !strings.Contains(got.out, want) {
			t.Errorf("the output lacks %q:\n%s", want, got.out)
		}
	}
	if strings.Contains(got.out, "Warning") {
		t.Errorf("six slots are not too many:\n%s", got.out)
	}
	if rental := r.get(); rental.Priority != -17 || rental.State != gen.RentalActive {
		t.Errorf("rental = %+v", rental)
	}
	if s := r.slots(); s[gen.Claude] != 4 || s[gen.Codex] != 2 {
		t.Errorf("slots = %v", s)
	}
	if len(r.setups) != 1 || !*r.setups[0].Agents.Claude || !*r.setups[0].Agents.Codex || *r.setups[0].Agents.Antigravity || *r.setups[0].RunnerName != "burst-1" {
		t.Errorf("setups = %+v", r.setups)
	}
	// The context and the label are on every call that makes something.
	label := "windkraft-rental=" + rentalID.String()
	for _, c := range r.computer.Calls() {
		if c.Program == "hcloud" && !strings.HasPrefix(c.Line(), "hcloud --context rentals ") {
			t.Errorf("another context: %s", c.Line())
		}
		if strings.Contains(c.Line(), " create ") && !strings.Contains(c.Line(), label) {
			t.Errorf("no label: %s", c.Line())
		}
	}
	// Its work is done, and a second start with the name is refused.
	if again := r.run(startWith("--yes")...); again.code == 0 || !strings.Contains(again.errOut, "windkraft rentals continue burst-1") {
		t.Errorf("a second start = %d %s", again.code, again.errOut)
	}
	if left := r.project.Left(); len(left) != 3 {
		t.Errorf("the project holds %v", left)
	}
}

// TestRentalsStartLeaksNoSecret looks for the token that adds the machine and for the private host key
// in everything that others can read: arguments, environments, output and files.
func TestRentalsStartLeaksNoSecret(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	got := r.run(startWith("--yes")...)
	if got.code != 0 {
		t.Fatalf("start = %d\n%s", got.code, got.errOut)
	}
	seen := map[string]string{"the output": got.out, "the errors": got.errOut}
	var private string
	tokenCalls := 0
	for i, c := range r.computer.Calls() {
		seen["the arguments of call "+jsonNumber(int64(i))] = c.Line()
		seen["the environment of call "+jsonNumber(int64(i))] = strings.Join(c.Env, "\n")
		if strings.Contains(c.Line(), "server create") {
			_, rest, _ := strings.Cut(c.Stdin, "BEGIN OPENSSH PRIVATE KEY-----\n")
			private, _, _ = strings.Cut(strings.TrimSpace(rest), "\n")
			if strings.Contains(c.Stdin, enrollToken) || strings.Contains(c.Stdin, "wke_") {
				t.Error("the cloud-init data holds the token")
			}
		}
		if strings.Contains(c.Stdin, enrollToken) {
			tokenCalls++
		}
	}
	if private == "" || tokenCalls != 1 {
		t.Fatalf("no private key was found, or %d calls got the token", tokenCalls)
	}
	for _, dir := range []string{r.env["XDG_CONFIG_HOME"], r.env["HOME"]} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path) //nolint:gosec // A file below a folder of this test.
			seen[path] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for where, text := range seen {
		for what, value := range map[string]string{"the token of the host": enrollToken, "the private host key": private, "the root password": "canary-root-password", "the API token": secret} {
			if strings.Contains(text, value) {
				t.Errorf("%s holds %s", where, what)
			}
		}
	}
}

func TestRentalsStartBuysNothingWithoutConsent(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		start func(*rentalsAPI) result
		want  string
	}{
		"no":          {func(r *rentalsAPI) result { return r.answerWith("n\n", startArgs...) }, "nothing was bought"},
		"empty":       {func(r *rentalsAPI) result { return r.answerWith("\n", startArgs...) }, "nothing was bought"},
		"no terminal": {func(r *rentalsAPI) result { return r.run(startArgs...) }, "--yes"},
		"bad name":    {func(r *rentalsAPI) result { return r.run(startWith("--yes", "--name", "Burst 1")...) }, "lowercase"},
		"too long":    {func(r *rentalsAPI) result { return r.run(startWith("--yes", "--hours", "49")...) }, "1 to 48"},
		"no slots":    {func(r *rentalsAPI) result { return r.run(startWith("--yes", "--slots", "antigravity=0")...) }, "slots of antigravity are 0"},
		"no hcloud": {func(r *rentalsAPI) result {
			r.env["PATH"] = r.t.TempDir()
			return r.run(startWith("--yes")...)
		}, "hcloud is not installed"},
		"no key": {func(r *rentalsAPI) result {
			r.env["HOME"] = r.t.TempDir()
			return r.run(startWith("--yes")...)
		}, "ssh-keygen"},
		"a form for one program": {func(r *rentalsAPI) result {
			file := filepath.Join(r.t.TempDir(), "setup.json")
			if err := os.WriteFile(file, []byte(`{"add_agent":"codex"}`), 0o600); err != nil {
				r.t.Fatal(err)
			}
			return r.run(startWith("--yes", "--setup-file", file)...)
		}, "add_agent"},
		"no room below": {func(r *rentalsAPI) result {
			r.f.runners[0].Priority = -95
			return r.run(startWith("--yes")...)
		}, "--priority"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRentalsAPI(t)
			got := c.start(r)
			if got.code == 0 || !strings.Contains(got.errOut, c.want) {
				t.Errorf("start = %d %q, want %q", got.code, got.errOut, c.want)
			}
			if r.get().Name != "" || len(r.computer.Calls()) != 0 {
				t.Errorf("a rental was made, or hcloud was called: %v", r.computer.Calls())
			}
		})
	}
}

func TestRentalsStartInAnotherProjectBuysNothing(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	other := hetznertest.New(t)
	r.computer.Project = other
	got := r.run(startWith("--yes")...)
	if got.code == 0 || !strings.Contains(got.errOut, "nothing was bought") || !strings.Contains(got.errOut, "windkraft rentals stop burst-1") {
		t.Errorf("start = %d %q", got.code, got.errOut)
	}
	if r.computer.Called("server create") || r.computer.Called("ssh-key") {
		t.Error("something was bought in a project that the server cannot clean up")
	}
	if left := other.Left(); len(left) != 0 {
		t.Errorf("the other project still holds %v", left)
	}
}

func TestRentalsStartSendsNothingToAnotherMachine(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	r.computer.After(func(c hetznertest.Call) *hetznertest.Answer {
		if strings.Contains(c.Line(), "server create") {
			r.computer.Replaced()
		}
		return nil
	})
	got := r.run(startWith("--yes")...)
	if got.code == 0 || !strings.Contains(got.errOut, "another host key") || !strings.Contains(got.errOut, "costs money") {
		t.Errorf("start = %d %q", got.code, got.errOut)
	}
	if r.tokens != 0 {
		t.Error("a token was made for a machine that is not ours")
	}
	for _, c := range r.computer.Calls() {
		if c.Program == "ssh" && c.Stdin != "" {
			t.Errorf("the machine got %q", c.Stdin)
		}
	}
}

func TestRentalsStartWarnsAboutTooManySlotsAndKeepsThePriority(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	got := r.run(startWith("--yes", "--slots", "antigravity=1", "--priority", "0", "-o", "json", "--type", "cpx62")...)
	if got.code != 0 || !strings.Contains(got.errOut, "Warning: 7 slots are more than three for each eight cores, which is 6 on this server") {
		t.Errorf("start = %d %q", got.code, got.errOut)
	}
	// The standard output holds only the rental.
	var rental gen.Rental
	if err := json.Unmarshal([]byte(got.out), &rental); err != nil || rental.Id != rentalID {
		t.Errorf("out = %q: %v", got.out, err)
	}
	if p := r.get().Priority; p != 0 {
		t.Errorf("priority = %d", p)
	}
}

// TestRentalsContinueAfterEachInterruption breaks the start off at every step after the purchase, before
// and after the step did its work. The next command finishes the set-up without buying again.
func TestRentalsContinueAfterEachInterruption(t *testing.T) {
	t.Parallel()
	lost := &hetznertest.Answer{Stderr: "client_loop: send disconnect: Broken pipe", Code: 1}
	for _, script := range []string{"ssh-keygen", "mv -f", " true", "--token-stdin"} {
		for _, when := range []string{"before", "after"} {
			t.Run(when+script, func(t *testing.T) {
				t.Parallel()
				r := newRentalsAPI(t)
				var once sync.Once
				breaks := func(c hetznertest.Call) (out *hetznertest.Answer) {
					if c.Program == "ssh" && strings.Contains(c.Line(), script) {
						once.Do(func() { out = lost })
					}
					return out
				}
				if when == "before" {
					r.computer.Before(breaks)
				} else {
					r.computer.After(breaks)
				}
				got := r.run(startWith("--yes")...)
				if got.code == 0 || !strings.Contains(got.errOut, "windkraft rentals continue burst-1") {
					t.Fatalf("start = %d %q", got.code, got.errOut)
				}
				if got = r.run("rentals", "continue", "burst-1"); got.code != 0 {
					t.Fatalf("continue = %d %q", got.code, got.errOut)
				}
				if s := r.slots(); s[gen.Claude] != 4 || s[gen.Codex] != 2 {
					t.Errorf("slots = %v", s)
				}
				if n := len(slices.DeleteFunc(r.project.Left(), func(s string) bool { return !strings.HasPrefix(s, "servers/") })); n != 1 {
					t.Errorf("%d servers were bought", n)
				}
			})
		}
	}
	t.Run("the set-up fails once", func(t *testing.T) {
		t.Parallel()
		r := newRentalsAPI(t)
		r.setupFails = 1
		if got := r.run(startWith("--yes")...); got.code == 0 || !strings.Contains(got.errOut, "set-up failed") {
			t.Fatalf("start = %d %q", got.code, got.errOut)
		}
		if got := r.run("rentals", "continue", "burst-1"); got.code != 0 || len(r.setups) != 2 || r.tokens != 1 {
			t.Errorf("continue = %d %q, %d set-ups, %d tokens", got.code, got.errOut, len(r.setups), r.tokens)
		}
	})
	t.Run("during the sign-ins", func(t *testing.T) {
		t.Parallel()
		r := newRentalsAPI(t)
		r.signInAfter = 0
		r.signedIn[gen.Claude] = true
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var out, errOut bytes.Buffer
		done := make(chan int)
		go func() {
			done <- execute(ctx, startWith("--yes"), strings.NewReader(""), &out, &errOut, func(k string) (string, bool) { v, ok := r.env[k]; return v, ok })
		}()
		for deadline := time.Now().Add(20 * time.Second); r.slots()[gen.Claude] != 4; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the account that is signed in does not take work while another one is missing")
			}
		}
		cancel()
		if code := <-done; code == 0 || !strings.Contains(errOut.String(), "stopped") {
			t.Errorf("start = %d %q", code, errOut.String())
		}
		if s := r.slots(); s[gen.Codex] != 0 {
			t.Errorf("slots = %v before the sign-in of codex", s)
		}
		r.mu.Lock()
		r.signedIn[gen.Codex] = true
		r.show()
		r.mu.Unlock()
		if got := r.run("rentals", "continue", rentalID.String(), "-o", "json"); got.code != 0 || !strings.Contains(got.out, `"state": "active"`) {
			t.Errorf("continue = %d %q %q", got.code, got.out, got.errOut)
		}
		if s := r.slots(); s[gen.Codex] != 2 || r.tokens != 1 || len(r.setups) != 1 {
			t.Errorf("slots = %v, %d tokens, %d set-ups", s, r.tokens, len(r.setups))
		}
	})
}

func TestRentalsStartNamesAProgramTheRunnerLacks(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	r.lacks = gen.Codex
	got := r.run(startWith("--yes")...)
	if got.code != 0 || !strings.Contains(got.out, "codex: the program is missing on the runner") || strings.Contains(got.out, "choose Sign in") {
		t.Errorf("start = %d\n%s\n%s", got.code, got.out, got.errOut)
	}
}

func TestRentalsContinueNeedsTheComputerOfTheStart(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	// The purchase itself fails, so no machine is known.
	r.computer.Before(func(c hetznertest.Call) *hetznertest.Answer {
		if strings.Contains(c.Line(), "server create") {
			return &hetznertest.Answer{Stdout: "canary-raw-output", Stderr: "hcloud: server limit reached (resource_limit_exceeded, 1a2b)", Code: 1}
		}
		return nil
	})
	got := r.run(startWith("--yes")...)
	if got.code == 0 || !strings.Contains(got.errOut, "resource_limit_exceeded") || strings.Contains(got.errOut+got.out, "canary-raw-output") || !strings.Contains(got.errOut, "rentals stop burst-1") {
		t.Errorf("start = %d %q", got.code, got.errOut)
	}
	if got = r.run("rentals", "continue", "burst-1"); got.code == 0 || !strings.Contains(got.errOut, "this computer did not buy") || !strings.Contains(got.errOut, "rentals stop burst-1") {
		t.Errorf("continue = %d %q", got.code, got.errOut)
	}
}

func TestRentalsStatusAndStop(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	if got := r.run("rentals", "status"); got.code != 0 || got.out != "No server is rented.\n" {
		t.Errorf("status = %d %q", got.code, got.out)
	}
	if got := r.run("rentals", "status", "-o", "json"); got.out != "[]\n" {
		t.Errorf("status = %q", got.out)
	}
	if got := r.run(startWith("--yes")...); got.code != 0 {
		t.Fatalf("start = %q", got.errOut)
	}
	r.mu.Lock()
	created := time.Now().Add(-90 * time.Minute)
	r.rental.ServerCreatedAt, r.rental.Cost = &created, 0.2
	r.rental.RunningTasks = []gen.RentalTask{{Id: task42, Number: 812, Title: "A " + strings.Repeat("long-", 60) + "title\x1b[31m\n"}}
	r.mu.Unlock()
	got := r.run("rentals", "status")
	if lines := strings.Split(strings.TrimSpace(got.out), "\n"); len(lines) != 2 || !strings.Contains(lines[1], "burst-1  active  cpx62   1h30m  0.20 EUR") {
		t.Errorf("status = %q", got.out)
	}
	got = r.run("rentals", "status", "burst-1")
	if !strings.Contains(got.out, "#812 A long-long-") || strings.Contains(got.out, "\x1b") || !strings.Contains(got.out, "cost so far     0.20 EUR") {
		t.Errorf("status of one = %q", got.out)
	}
	if _, err := os.Stat(r.knownHosts()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.out, "ssh -t -o") || !strings.Contains(got.out, r.knownHosts()) || !strings.Contains(got.out, "StrictHostKeyChecking=yes") || !strings.Contains(got.out, "root@"+hetznertest.Address) {
		t.Errorf("status of one shows no way in: %q", got.out)
	}

	// The end needs neither hcloud nor ssh.
	r.env["PATH"] = t.TempDir()
	before := len(r.computer.Calls())
	if got = r.run("rentals", "stop", "burst-1", "--no-wait"); got.code != 0 || !strings.Contains(got.out, "windkraft rentals status burst-1") {
		t.Errorf("stop --no-wait = %d %q", got.code, got.out)
	}
	r.mu.Lock()
	r.rental.State = gen.RentalEnding
	r.waits = []string{"1 live run on the runner has to end first.", "1 live run on the runner has to end first.", "Hetzner deletes the server."}
	r.mu.Unlock()
	got = r.run("rentals", "stop", rentalID.String(), "--stop-runs")
	if got.code != 0 || strings.Count(got.out, "1 live run") != 1 || !strings.Contains(got.out, "Hetzner deletes") || !strings.Contains(got.out, "The rental burst-1 is over. It cost 0.20 EUR.") {
		t.Errorf("stop = %d %q %q", got.code, got.out, got.errOut)
	}
	if !strings.Contains(strings.Join(r.f.bodies, "\n"), `"stop_runs":true`) {
		t.Error("--stop-runs did not reach the server")
	}
	if len(r.computer.Calls()) != before {
		t.Error("stop started a program")
	}
	if _, err := os.Stat(r.knownHosts()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file of the host key stays: %v", err)
	}
	// A name that is over is still found, and a second stop is no error.
	if got = r.run("rentals", "stop", "burst-1"); got.code != 0 || r.ends != 2 {
		t.Errorf("stop of an ended rental = %d %q, %d ends", got.code, got.errOut, r.ends)
	}
	if got = r.run("rentals", "status", "nobody"); got.code == 0 {
		t.Error("an unknown rental was found")
	}
}

func TestRentalsStartNeedsNoAgentsInTheSetupFile(t *testing.T) {
	t.Parallel()
	r := newRentalsAPI(t)
	file := filepath.Join(t.TempDir(), "setup.json")
	if err := os.WriteFile(file, []byte(`{"runner_name":"worker"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := r.run(startWith("--yes", "--setup-file", file)...)
	if got.code != 0 || len(r.setups) != 1 || *r.setups[0].RunnerName != "worker" || !*r.setups[0].Agents.Codex {
		t.Errorf("start = %d %s, setups = %+v", got.code, got.errOut, r.setups)
	}
}

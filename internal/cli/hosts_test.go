// SPDX-License-Identifier: Elastic-2.0

package cli

import (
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

func hostNamed(n int, name string) gen.Host {
	return gen.Host{Id: id(n), Name: name}
}

// hostsServer serves the hosts two to a page.
func hostsServer(t *testing.T, hosts []gen.Host) *Client {
	t.Helper()
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/hosts" && r.Method == http.MethodGet {
			start := 0
			if c := r.URL.Query().Get("cursor"); c != "" {
				for i, h := range hosts {
					if h.Id.String() == c {
						start = i
					}
				}
			}
			end := min(start+2, len(hosts))
			page := gen.HostList{Items: hosts[start:end]}
			if end < len(hosts) {
				next := hosts[end].Id.String()
				page.NextCursor = &next
			}
			_ = json.NewEncoder(w).Encode(page)
			return
		}
		for _, h := range hosts {
			if r.URL.Path != "/v1/hosts/"+h.Id.String() {
				continue
			}
			_ = json.NewEncoder(w).Encode(h)
			return
		}
		writeProblem(w, http.StatusNotFound, gen.NotFound)
	})
	return c
}

func TestFindHostAcrossPages(t *testing.T) {
	hosts := []gen.Host{hostNamed(1, "build-01"), hostNamed(2, "Build-02"), hostNamed(3, "twin"), hostNamed(4, "twin"), hostNamed(5, "last")}
	c := hostsServer(t, hosts)
	for name, tc := range map[string]struct {
		ref     string
		want    uuid.UUID
		wantErr string
	}{
		"by ID on the last page": {id(5).String(), id(5), ""},
		"unknown name":           {"nobody", uuid.Nil, `no host named "nobody"`},
		"name":                   {"last", id(5), ""},
		"name case-blind":        {"build-02", id(2), ""},
		"two with the name":      {"twin", uuid.Nil, "2 hosts are named"},
		"unknown ID":             {id(99).String(), uuid.Nil, "no host with the ID"},
		"empty":                  {" ", uuid.Nil, "empty"},
	} {
		got, err := c.FindHost(t.Context(), tc.ref)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got.Id != tc.want {
			t.Errorf("%s: %v, %v", name, got.Id, err)
		}
	}
	all, err := c.ListHosts(t.Context())
	if err != nil || len(all) != 5 {
		t.Errorf("ListHosts = %d hosts, %v", len(all), err)
	}
}

func TestReadHostSetupFile(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) string {
		p := filepath.Join(dir, "setup-"+uuid.NewString()+".json")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	add, err := ReadHostSetupFile(write(`{"add_agent":"codex"}`))
	if err != nil || add.AddAgent == nil || *add.AddAgent != "codex" || add.Agents != nil {
		t.Fatalf("add Codex: %v", err)
	}
	p := write(`{"runner_name":"r","allowed_repositories":["o/r"],"agents":{"codex":true},"gh_token":"ghp_SECRET","plugins":[{"marketplace":"m","plugin":"p","ref":"v1"}]}`)
	got, err := ReadHostSetupFile(p)
	if err != nil || got.RunnerName == nil || *got.RunnerName != "r" || got.GhToken == nil || *got.GhToken != "ghp_SECRET" || got.Plugins == nil || (*got.Plugins)[0].Ref == nil || *(*got.Plugins)[0].Ref != "v1" {
		t.Fatalf("ReadHostSetupFile = %+v, %v", got, err)
	}
	for name, tc := range map[string]struct {
		content string
		want    []string
	}{
		"unknown field":   {`{"runner_name":"r","gh_tokn":"ghp_SECRET"}`, []string{"unknown field", "gh_tokn"}},
		"wrong type":      {`{"runner_name":"r","gh_token":"ghp_SECRET","claude_slots":"ghp_SECRET2"}`, []string{"claude_slots", "wrong type"}},
		"nested type":     {`{"runner_name":"r","plugins":[{"ref":5}]}`, []string{"plugins", "ref"}},
		"syntax":          {`{"runner_name":"r","gh_token":"ghp_SECRET",,}`, []string{"not valid JSON at byte"}},
		"cut":             {`{"runner_name":"ghp_SECRET"`, []string{"ends before"}},
		"array":           {`["ghp_SECRET"]`, []string{"not one JSON object"}},
		"two objects":     {`{"runner_name":"r"} {"gh_token":"ghp_SECRET"}`, []string{"more than one JSON value"}},
		"empty":           {" \n", []string{"is empty"}},
		"mixed":           {`{"add_agent":"codex","gh_token":"ghp_SECRET"}`, []string{"add_agent"}},
		"unsupported":     {`{"add_agent":"opencode"}`, []string{"add_agent"}},
		"no choice":       {`{}`, []string{"agents"}},
		"wrong type root": {`{"agents":"ghp_SECRET"}`, []string{"agents"}},
	} {
		p := write(tc.content)
		_, err := ReadHostSetupFile(p)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if !strings.Contains(err.Error(), p) {
			t.Errorf("%s: the error does not name the file: %v", name, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: err = %v, want %q", name, err, w)
			}
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the error holds a value of the file: %v", name, err)
		}
	}
}

func TestAnErrorNeverHoldsTheRequestBody(t *testing.T) {
	const key = "BODY-THAT-MUST-STAY-OUT"
	bad, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "Hosts are off", Status: 409, Code: gen.Conflict})
	})
	k := key
	_, err := bad.CreateHost(t.Context(), gen.HostCreate{Name: k})
	if err == nil || !strings.Contains(err.Error(), "Hosts are off") || strings.Contains(err.Error(), key) {
		t.Errorf("409: %v", err)
	}
	// A connection that fails.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = bad.CreateHost(ctx, gen.HostCreate{Name: k})
	if err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("canceled: %v", err)
	}
}

func TestWaitHostOperationReportsEachStepOnce(t *testing.T) {
	hostID, opID := id(1), id(2)
	step := func(key string, state gen.HostStepState, msg string) gen.HostStep {
		return gen.HostStep{Key: key, State: state, Message: msg}
	}
	polls := [][]gen.HostStep{
		{step("connect", gen.HostStepStateRunning, ""), step("os", gen.HostStepStatePending, "")},
		{step("connect", gen.HostStepStateRunning, ""), step("os", gen.HostStepStatePending, "")},
		{step("connect", gen.HostStepStateSucceeded, "connected"), step("os", gen.HostStepStateRunning, "")},
		{step("connect", gen.HostStepStateSucceeded, "connected"), step("os", gen.HostStepStateSucceeded, "Debian 13")},
	}
	var mu sync.Mutex
	n := 0
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/hosts/"+hostID.String()+"/operations/"+opID.String() {
			t.Errorf("path = %s", r.URL.Path)
		}
		mu.Lock()
		i := min(n, len(polls)-1)
		n++
		mu.Unlock()
		state := gen.HostOperationStateRunning
		if i == len(polls)-1 {
			state = gen.HostOperationStateSucceeded
		}
		_ = json.NewEncoder(w).Encode(gen.HostOperation{Id: opID, HostId: hostID, State: state, Steps: polls[i]})
	})
	var got []string
	op, err := c.WaitHostOperation(t.Context(), hostID, opID, time.Millisecond, func(s gen.HostStep) {
		got = append(got, s.Key+" "+string(s.State)+" "+s.Message)
	})
	if err != nil || op.State != gen.HostOperationStateSucceeded {
		t.Fatalf("WaitHostOperation = %v, %v", op.State, err)
	}
	want := []string{"connect running ", "connect succeeded connected", "os running ", "os succeeded Debian 13"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

func TestWaitHostOperationStopsOnCancel(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(gen.HostOperation{Id: id(2), HostId: id(1), State: gen.HostOperationStateRunning, Steps: []gen.HostStep{}})
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := c.WaitHostOperation(ctx, id(1), id(2), time.Millisecond, nil)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error after cancel")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WaitHostOperation did not stop")
	}
}

func TestWaitHostOperationKeepsTheLastOperationWhenARequestIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	var mu sync.Mutex
	n := 0
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			_ = json.NewEncoder(w).Encode(gen.HostOperation{Id: id(2), HostId: id(1), State: gen.HostOperationStateRunning, Steps: []gen.HostStep{}})
			return
		}
		// The client sends this request only after it has read the first answer.
		cancel()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	// Runs before the cleanup of newClient closes the server, which waits for the handler.
	t.Cleanup(func() { close(release) })
	op, err := c.WaitHostOperation(ctx, id(1), id(2), time.Millisecond, nil)
	if err == nil || op.Id != id(2) {
		t.Errorf("WaitHostOperation = %v, %v: want the operation read before the cancel", op.Id, err)
	}
}

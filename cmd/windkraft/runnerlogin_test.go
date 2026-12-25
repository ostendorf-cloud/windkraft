// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const ghCanary = "ghp_CANARY_CLI_TOKEN_9"

// withRunnerLogin adds the stored login to the fake of the hosts.
func withRunnerLogin(api *hostsAPI, login gen.RunnerLogin, sent *string) {
	api.f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/runner-login" {
			return api.answer(w, r)
		}
		if r.Method == http.MethodPatch && sent != nil {
			*sent = api.f.lastBody()
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(login)
		return true
	}
}

func TestRunnerLoginSetReadsSecretsFromFilesAndNamesTheHosts(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	api.hosts[0].LoginState, api.hosts[1].LoginState = gen.HostLoginStateCurrent, gen.HostLoginStateNone
	var sent string
	withRunnerLogin(api, gen.RunnerLogin{GhTokenSet: true, Plugins: []gen.HostSetupPlugin{}}, &sent)

	res := run(t, env, "", "runner-login", "set", "--git-name", "Build Bot", "--gh-token-file", writeFile(t, "token", ghCanary+"\n"), "--generate-signing-key", "--clear", "git_email")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var in gen.RunnerLoginUpdate
	if err := json.Unmarshal([]byte(sent), &in); err != nil {
		t.Fatal(err)
	}
	if *in.GhToken != ghCanary || *in.GitName != "Build Bot" || *in.SigningKeySource != gen.Generate || in.GitEmail != nil || (*in.Clear)[0] != gen.GitEmail {
		t.Errorf("sent %s", sent)
	}
	if strings.Contains(res.out+res.errOut, ghCanary) {
		t.Error("the token was printed")
	}
	if !strings.Contains(res.out, "get the change now: build-01.") {
		t.Errorf("out = %s", res.out)
	}
	if res := run(t, env, "", "runner-login", "delete"); res.code != 0 || !strings.Contains(res.out, "keep their copy: build-01.") {
		t.Errorf("delete: %d %s %s", res.code, res.out, res.errOut)
	}
}

func TestRunnerLoginSetNamesTheFileNeverItsContent(t *testing.T) {
	t.Parallel()
	_, env := newHostsAPI(t)
	for name, args := range map[string][]string{
		"not plugins":    {"--plugins-file", writeFile(t, "plugins.json", `{"token":"`+ghCanary+`"}`)},
		"a large token":  {"--gh-token-file", writeFile(t, "token", ghCanary+strings.Repeat("x", 5000))},
		"an empty key":   {"--signing-key-file", writeFile(t, "key", "\n")},
		"nothing":        {},
		"an empty name":  {"--git-name", " "},
		"an odd field":   {"--clear", "password"},
		"two key inputs": {"--generate-signing-key", "--signing-key-file", "x"},
	} {
		res := run(t, env, "", append([]string{"runner-login", "set"}, args...)...)
		if res.code != 2 || strings.Contains(res.out+res.errOut, ghCanary) {
			t.Errorf("%s: code %d, %s", name, res.code, res.errOut)
		}
	}
}

func TestSetupWarnsWithoutALogin(t *testing.T) {
	t.Parallel()
	api, env := newHostsAPI(t)
	name := "Bot"
	withRunnerLogin(api, gen.RunnerLogin{GitName: &name, Plugins: []gen.HostSetupPlugin{}}, nil)
	setup := writeFile(t, "setup.json", `{"agents":{},"gh_token":"`+ghCanary+`"}`)
	res := run(t, env, "", "hosts", "operation", "build-01", "setup", "--setup-file", setup)
	if res.code != 0 || !strings.Contains(res.errOut, "no git email, signing key is stored") {
		t.Errorf("code %d, stderr %q", res.code, res.errOut)
	}
	has := true
	api.hosts[0].HasLogin = &has
	if res := run(t, env, "", "hosts", "operation", "build-01", "setup", "--setup-file", setup); res.errOut != "" {
		t.Errorf("a host with a login is warned: %q", res.errOut)
	}
}

// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

const webhookSecret = "webhook-secret-of-the-test"

// A red default branch holds the merge of a task, the repair task merges, and
// the held merge goes on once the branch is green.
func TestARedDefaultBranchHoldsTheMergesUntilItIsGreen(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	stub := githubstub.New(githubstub.Config{})
	api := httptest.NewServer(stub.Handler())
	t.Cleanup(api.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// The server starts again, with a GitHub App.
	w.githubChecksApp = config.GitHubChecksApp{
		ID: "1", APIURL: api.URL, WebhookSecret: webhookSecret,
		PrivateKey: config.Secret(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	}
	w.stopServer()
	w.startServer(w.addr)
	w.waitConnected(true)

	branch := func(conclusion string) {
		t.Helper()
		stub.SetChecks("example", "shop", "main", []githubstub.CheckRun{{Name: "test", Conclusion: conclusion}})
		body := []byte(`{"repository":{"name":"shop","owner":{"login":"example"}}}`)
		mac := hmac.New(sha256.New, []byte(webhookSecret))
		mac.Write(body)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.base()+"/hooks/github-checks", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("webhook = %d", resp.StatusCode)
		}
	}
	noQuestions := `{"outcome":"no_questions","comment":"Nothing to ask."}`
	research := []agentEntry{{Mode: "ok_no_commit", Result: noQuestions}, {Mode: "ok_no_commit", Result: namedPlanResult}}
	build := []agentEntry{
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	}
	approve := func(task gen.Task) {
		t.Helper()
		testutil.WriteGHScript(t, w.ghDir, ghScript(openPR(), openPR(), openPR(), mergedPR()))
		w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	}

	// The branch turns red: windkraft files the repair task, which starts by itself.
	w.script(research...)
	branch("failure")
	var project gen.Project
	w.eventually("the hold", func() bool {
		project = get[gen.Project](w, "/projects/"+w.project.Id.String())
		c := project.DefaultBranchChecks
		return c != nil && c.MergeHold != nil && c.MergeHold.RepairTaskId != nil
	})
	repair := w.waitAt(*project.DefaultBranchChecks.MergeHold.RepairTaskId, "plan_approval", "waiting_for_person")
	if repair.CreatedBy != "system" || repair.Priority != "urgent" {
		t.Errorf("repair task = %+v", repair)
	}

	// A task of a person reaches its merge step and is held there.
	w.script(research...)
	task := w.newTask("Add cursor pagination")
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")
	w.script(build...)
	approve(task)
	held := w.waitAt(task.Id, "merge", "checking")
	if held.MergeHeldSince == nil {
		t.Fatal("the merge is not held")
	}

	// The repair task merges during the hold.
	w.script(build...)
	approve(repair)
	w.waitState(repair.Id, "done")
	if got := w.task(task.Id); got.MergeHeldSince == nil || got.State != "active" {
		t.Fatalf("the held task went on while the branch was red: %+v", got)
	}

	testutil.WriteGHScript(t, w.ghDir, ghScript(openPR(), mergedPR()))
	branch("success")
	w.waitState(task.Id, "done")

	// Red again, and a person lifts the hold with an API token, as `windkraft` does.
	branch("failure")
	w.eventually("the second hold", func() bool {
		c := get[gen.Project](w, "/projects/"+w.project.Id.String()).DefaultBranchChecks
		return c != nil && c.MergeHold != nil
	})
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	client := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	lifted, err := client.LiftMergeHold(t.Context(), w.project.Id)
	if err != nil {
		t.Fatalf("LiftMergeHold: %v", err)
	}
	if c := lifted.DefaultBranchChecks; c == nil || c.MergeHold == nil || c.MergeHold.LiftedAt == nil {
		t.Errorf("after the lift = %+v", c)
	}
}

// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// personalClient is the command line tool of a person.
func (w *world) personalClient() *windkraftcli.Client {
	w.t.Helper()
	token := post[gen.ApiTokenCreated](w, "/me/tokens", map[string]any{"name": "files", "expires_in_days": 30}, http.StatusCreated).Token
	return windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(token)}, "e2e")
}

func TestTheAgentOfATurnReadsTheFilesOfAMessage(t *testing.T) {
	w := newWorld(t, 1)
	mode := gen.ModeBuiltIn
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	w.script(ok(`{"outcome":"done","comment":"Read it.","notes":{"text":"Read it.","open":[],"closed":[]}}`))
	m, err := w.personalClient().PostMessageWithFiles(t.Context(), "What is wrong here?",
		[]windkraftcli.Upload{{Name: "error.log", Content: []byte("the disk is full")}})
	if err != nil || len(m.Files) != 1 {
		t.Fatalf("send: %+v, %v", m.Files, err)
	}
	w.eventually("the turn", func() bool { return w.starts() == 1 })
	name := m.Files[0].Id.String() + ".txt"
	read, err := os.ReadFile(filepath.Join(w.agentDir, "files-"+strconv.Itoa(1)+".txt"))
	if err != nil || string(read) != name+"\nthe disk is full\n" {
		t.Fatalf("files of the agent = %q, %v", read, err)
	}
	if brief := w.brief(1); !strings.Contains(brief, "files/"+name+": error.log, text/plain, 16 bytes") || !strings.Contains(brief, "its orchestrator, for one turn") {
		t.Errorf("brief = %s", brief)
	}
}

func TestASessionOutsideSavesTheFilesOfAMessage(t *testing.T) {
	w := newWorld(t, 1)
	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	session := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	content := []byte("%PDF-1.7\nreport")
	m, err := w.personalClient().PostMessageWithFiles(t.Context(), "Look", []windkraftcli.Upload{{Name: "report.pdf", Content: content}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := session.TakeTurn(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := session.TakeTurn(t.Context(), &first.WaitId)
	if err != nil || delivery.Turn == nil {
		t.Fatalf("take: %+v, %v", delivery, err)
	}
	id := m.Files[0].Id
	for _, want := range []string{"- file " + id.String() + ": report.pdf", "windkraft messages file", "message_file"} {
		if !strings.Contains(delivery.Turn.Brief, want) {
			t.Errorf("the brief misses %q", want)
		}
	}
	path := filepath.Join(t.TempDir(), "report.pdf")
	if err := session.SaveFile(t.Context(), id, path, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path) //nolint:gosec // A path of the test.
	if err != nil || !bytes.Equal(saved, content) {
		t.Fatalf("saved = %q, %v", saved, err)
	}
	if err := session.SaveFile(t.Context(), id, path, nil); err == nil {
		t.Error("an existing file was overwritten")
	}
}

// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestSendSavesAndDeletesFilesOfAMessage(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	fileID := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1")
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/orchestrator/files":
			reply(http.StatusCreated, gen.OrchestratorFile{Id: fileID, Name: r.URL.Query().Get("name")})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/orchestrator/messages":
			reply(http.StatusCreated, gen.OrchestratorMessage{Id: message1})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/orchestrator/files/"+fileID.String():
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("boom"))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/orchestrator/files/"+fileID.String():
			w.WriteHeader(http.StatusNoContent)
		default:
			return false
		}
		return true
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "error.log")
	if err := os.WriteFile(source, []byte("boom"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := run(t, envFor(srv), "", "send", "--file", source, "Look")
	if r.code != 0 || !strings.Contains(f.lastBody(), `"file_ids":["`+fileID.String()+`"]`) {
		t.Fatalf("send: %d %q %s", r.code, r.errOut, f.lastBody())
	}
	// A file that cannot be read stops everything before the first upload.
	f.mu.Lock()
	before := len(f.requests)
	f.mu.Unlock()
	if r := run(t, envFor(srv), "", "send", "--file", source, "--file", filepath.Join(dir, "none"), "Look"); r.code != 2 {
		t.Errorf("send of a missing file: %d %q", r.code, r.errOut)
	}
	if len(f.requests) != before {
		t.Errorf("%d requests for a send that cannot work", len(f.requests)-before)
	}

	target := filepath.Join(dir, "saved.log")
	r = run(t, envFor(srv), "", "messages", "file", fileID.String(), "--to", target)
	saved, err := os.ReadFile(target) //nolint:gosec // A path of the test.
	if r.code != 0 || err != nil || string(saved) != "boom" {
		t.Fatalf("file: %d %q %q %v", r.code, r.errOut, saved, err)
	}
	if r := run(t, envFor(srv), "", "messages", "file", fileID.String(), "--to", source); r.code == 0 {
		t.Error("an existing file was overwritten")
	}
	if r := run(t, envFor(srv), "", "messages", "file", fileID.String(), "--to", "-"); r.code != 0 || r.out != "boom" {
		t.Errorf("file to the standard output: %d %q", r.code, r.out)
	}
	if r := run(t, envFor(srv), "", "messages", "delete-file", fileID.String()); r.code != 0 {
		t.Errorf("delete-file: %d %q", r.code, r.errOut)
	}
}

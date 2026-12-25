// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestTheToolsSendAndSaveFilesOfMessages(t *testing.T) {
	t.Parallel()
	var message string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case r.URL.Path == "/v1/orchestrator/files":
			reply(http.StatusCreated, gen.OrchestratorFile{Id: msgID})
		case r.URL.Path == "/v1/orchestrator/messages":
			var in gen.OrchestratorMessageCreate
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.FileIds != nil {
				message = (*in.FileIds)[0].String()
			}
			reply(http.StatusCreated, gen.OrchestratorMessage{Id: msgID})
		case r.URL.Path == "/v1/orchestrator/files/"+msgID.String():
			_, _ = w.Write([]byte("boom"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(api.Close)
	cs := connectTo(t, api.URL)
	dir := t.TempDir()
	source := filepath.Join(dir, "error.log")
	if err := os.WriteFile(source, []byte("boom"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := callTool(t, cs, "send_message", map[string]any{"text": "Look", "files": []string{source}})
	if res.IsError || message != msgID.String() {
		t.Fatalf("send_message: %s, file %q", text(res), message)
	}
	target := filepath.Join(dir, "saved.log")
	res = callTool(t, cs, "message_file", map[string]any{"file_id": msgID.String(), "path": target})
	saved, err := os.ReadFile(target) //nolint:gosec // A path of the test.
	if res.IsError || err != nil || string(saved) != "boom" {
		t.Fatalf("message_file: %s, %q, %v", text(res), saved, err)
	}
	for _, path := range []string{source, "-"} {
		res := callTool(t, cs, "message_file", map[string]any{"file_id": msgID.String(), "path": path})
		if !res.IsError || strings.Contains(text(res), "boom") {
			t.Errorf("message_file to %s: %s", path, text(res))
		}
	}
}

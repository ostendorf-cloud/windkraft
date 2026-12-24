// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// receiver keeps the bodies of the webhooks it gets.
type receiver struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, string(body))
		r.mu.Unlock()
		rw.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// caught is the first webhook about a caught secret, or empty.
func (r *receiver) caught() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range r.bodies {
		if strings.Contains(b, `"reason":"secret_caught"`) {
			return b
		}
	}
	return ""
}

// TestAPrintedLoginReachesNeitherTheRecordingNorTheTask lets the agent print the
// login of gh and put it into its result.
func TestAPrintedLoginReachesNeitherTheRecordingNorTheTask(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "leak"}, agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`})
	half := len(ghLogin) / 2
	task := post[gen.Task](w, "/tasks", map[string]any{
		"project_id": w.project.Id, "title": "Print the login", "description": "leak=" + ghLogin[:half] + " " + ghLogin[half:],
	}, http.StatusCreated)

	w.eventually("the webhook about the secret", func() bool { return w.webhook.caught() != "" })
	if body := w.webhook.caught(); !strings.Contains(body, `"source":"github_login"`) || !strings.Contains(body, `"runner":"local"`) || strings.Contains(body, ghLogin) {
		t.Errorf("webhook = %s", body)
	}
	w.eventually("the second run", func() bool { return w.starts() >= 2 })

	var marked bool
	err := filepath.WalkDir(w.dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // A path of the test.
		if err != nil {
			return err
		}
		if strings.Contains(string(data), ghLogin) {
			t.Errorf("the recording %s holds the login", path)
		}
		marked = marked || strings.Contains(string(data), "[secret removed: GitHub login]")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !marked {
		t.Error("no recording has the marker")
	}
	comments := string(w.list("/tasks/" + task.Id.String() + "/comments"))
	if strings.Contains(comments, ghLogin) || !strings.Contains(comments, `"secret_caught"`) {
		t.Errorf("comments = %s", comments)
	}
	inbox := string(w.list("/inbox"))
	if strings.Contains(inbox, ghLogin) || !strings.Contains(inbox, `"kind":"secret"`) || !strings.Contains(inbox, `"source":"github_login"`) {
		t.Errorf("inbox = %s", inbox)
	}
	if strings.Contains(w.logs.String(), ghLogin) {
		t.Error("the log of the server holds the login")
	}
}

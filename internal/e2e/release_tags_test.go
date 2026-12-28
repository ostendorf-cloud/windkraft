// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
)

// A published version is compared with the tags of the repository: a task whose
// commit is only in the next tag shows up as a difference in `releases show`.
func TestAPublishedReleaseShowsATaskOfTheNextTag(t *testing.T) {
	w := newWorld(t, 1)
	stub := githubstub.New(githubstub.Config{})
	api := httptest.NewServer(stub.Handler())
	t.Cleanup(api.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// The server starts again, with a GitHub App.
	w.githubChecksApp = config.GitHubChecksApp{
		ID: "1", APIURL: api.URL,
		PrivateKey: config.Secret(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	}
	w.stopServer()
	w.startServer(w.addr)
	stub.SetReleases("example", "shop", githubstub.Releases{
		Commits:      []string{"aaaaaaa1", "aaaaaaa2"},
		Tags:         []githubstub.Tag{{Name: "v0.9.0", SHA: "aaaaaaa1"}, {Name: "v0.10.0", SHA: "aaaaaaa2"}},
		PullRequests: []githubstub.PullRequest{{Number: 7, Merged: true, MergeCommitSHA: "aaaaaaa2"}},
	})
	// A task that merged and was finished before the version was published.
	task := w.newTask("Only in the next tag")
	w.exec(`UPDATE tasks SET state = 'done', step_key = NULL, step_status = NULL, target_release = '0.9.0',
		pull_request_url = 'https://github.com/example/shop/pull/7', state_changed_at = now() - interval '1 hour' WHERE id = $1`, task.Id)

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "windkraft")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../cmd/windkraft").CombinedOutput(); err != nil { //nolint:gosec // A path of the test.
		t.Fatalf("build the CLI: %v\n%s", err, out)
	}
	windkraft := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...) //nolint:gosec // The binary built above.
		cmd.Env = append(os.Environ(), "WINDKRAFT_SERVER=http://"+w.addr, "WINDKRAFT_TOKEN="+secret, "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("windkraft %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	windkraft("releases", "publish", "0.9.0", "--project", w.project.Id.String())

	client := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	w.eventually("the tag check", func() bool {
		r, err := client.GetRelease(t.Context(), w.project.Id, "0.9.0")
		if err != nil {
			t.Fatal(err)
		}
		return r.TagCheck.State == "done"
	})
	out := windkraft("releases", "show", "0.9.0", "--project", w.project.Id.String())
	for _, want := range []string{"0 matching, 1 different, 0 not checked", "Released in 0.9.0, first tag 0.10.0", "Only in the next tag"} {
		if !strings.Contains(out, want) {
			t.Errorf("releases show lacks %q:\n%s", want, out)
		}
	}
}

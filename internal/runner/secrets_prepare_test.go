// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// An error of the preparation reaches the server without the secret it holds:
// as a failed run, as a refused one and for the starts refused after it.
func TestAPreparationErrorIsSentWithoutItsSecret(t *testing.T) {
	t.Parallel()
	token := "known-" + "token-0123456789"
	for name, f := range map[string]failure{"failed": {}, "refused": {cause: gen.Network}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWithoutBox(t, Options{})
			u := newRun(uuid.New(), uuid.New(), uuid.New(), 1, 1<<20, r.log)
			u.useSecrets(secrets.NewSet([]secrets.Known{{Value: token, Source: secrets.GitHubLogin}}))
			r.reportCatches(u)

			r.failPreparation(u, f, "prepare the workspace: "+token+" was refused")
			later := r.refuseIfNotReady(uuid.New())
			if later != (f.cause != "") {
				t.Fatalf("a later start was refused: %v", later)
			}

			var sent strings.Builder
			for _, o := range r.outbox {
				sent.Write(o.data)
			}
			if u.finished != nil {
				data, err := json.Marshal(u.finished)
				if err != nil {
					t.Fatal(err)
				}
				sent.Write(data)
			}
			got := sent.String()
			want := wire.TypeRefused
			if f.cause == "" {
				want = wire.TypeFinished
			}
			if strings.Contains(got, token) || !strings.Contains(got, "[secret removed: ") || !strings.Contains(got, `"type":"`+want+`"`) {
				t.Errorf("sent %s", got)
			}
		})
	}
}

// SPDX-License-Identifier: Elastic-2.0

package runnerlogin_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

//nolint:gosec // A canary the tests look for, not a credential.
const canary = "ghp_CANARY_TOKEN_51"

type listener struct{ calls int }

func (l *listener) Changed(context.Context) { l.calls++ }

func newStore(t *testing.T) (*runnerlogin.Handlers, *listener) {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	h := runnerlogin.NewHandlers(pool, bytes.Repeat([]byte{3}, 32))
	l := &listener{}
	h.SetListener(l)
	return h, l
}

func patch(t *testing.T, h *runnerlogin.Handlers, in gen.RunnerLoginUpdate) (gen.RunnerLogin, error) {
	t.Helper()
	out, err := h.UpdateRunnerLogin(t.Context(), gen.UpdateRunnerLoginRequestObject{Body: &in})
	if err != nil {
		return gen.RunnerLogin{}, err
	}
	return gen.RunnerLogin(out.(gen.UpdateRunnerLogin200JSONResponse)), nil
}

func load(t *testing.T, h *runnerlogin.Handlers) runnerlogin.Login {
	t.Helper()
	l, err := h.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func keyFile(t *testing.T, passphrase string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

func ptr[T any](v T) *T { return &v }

func TestTheStoreKeepsClearsAndDeletes(t *testing.T) {
	t.Parallel()
	h, l := newStore(t)
	key := keyFile(t, "")
	out, err := patch(t, h, gen.RunnerLoginUpdate{
		GitName: ptr(" Build Bot "), GitEmail: ptr("bot@example.com"), GhToken: ptr(canary),
		SigningKeySource: ptr(gen.Paste), SigningKey: &key,
		Plugins: &[]gen.HostSetupPlugin{{Marketplace: "acme/skills", Plugin: "one@skills"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", out); strings.Contains(text, canary) || strings.Contains(text, "PRIVATE") {
		t.Errorf("the answer holds a secret: %s", text)
	}
	if !out.GhTokenSet || out.SigningPublicKey == nil || !strings.HasPrefix(*out.SigningPublicKey, "ssh-ed25519 ") || out.UpdatedAt == nil {
		t.Errorf("view = %+v", out)
	}
	first := load(t, h)
	if first.GhToken.Value != canary || first.GitName.Value != "Build Bot" || strings.TrimSpace(first.SigningKey.Value) != strings.TrimSpace(key) || first.GhToken.Version != 1 {
		t.Errorf("stored version %d, name %q", first.Version, first.GitName.Value)
	}

	// A field that is not sent stays.
	if _, err := patch(t, h, gen.RunnerLoginUpdate{GitName: ptr("Other Bot")}); err != nil {
		t.Fatal(err)
	}
	got := load(t, h)
	if got.GhToken != first.GhToken || got.GitName.Value != "Other Bot" || got.GitName.Version != 2 {
		t.Errorf("after one field: token version %d, name %+v", got.GhToken.Version, got.GitName)
	}

	// Clear.
	if _, err := patch(t, h, gen.RunnerLoginUpdate{Clear: &[]gen.RunnerLoginField{gen.GhToken, gen.SigningKey}}); err != nil {
		t.Fatal(err)
	}
	got = load(t, h)
	if !got.GhToken.ClearedSince(2) || !got.SigningKey.ClearedSince(2) || got.GitName.Value != "Other Bot" {
		t.Errorf("after clear: %+v %+v", got.GhToken, got.SigningKey.Version)
	}

	// Delete: never set again, the plugins stay and the counter grows.
	calls := l.calls
	if _, err := h.DeleteRunnerLogin(t.Context(), gen.DeleteRunnerLoginRequestObject{}); err != nil {
		t.Fatal(err)
	}
	got = load(t, h)
	if got.GitName != (runnerlogin.Field{}) || got.GhToken != (runnerlogin.Field{}) || len(got.Plugins) != 1 || got.Version != 4 {
		t.Errorf("after delete: version %d, %+v, %d plugins", got.Version, got.GitName, len(got.Plugins))
	}
	if l.calls != calls {
		t.Error("a delete sends something to the hosts")
	}

	// A generated key after the delete is newer than anything a host has.
	out, err = patch(t, h, gen.RunnerLoginUpdate{SigningKeySource: ptr(gen.Generate)})
	if err != nil || out.SigningPublicKey == nil {
		t.Fatal(out, err)
	}
	if got = load(t, h); got.SigningKey.Version != 5 {
		t.Errorf("version = %d, want 5", got.SigningKey.Version)
	}
	// A request without a change is not one.
	calls = l.calls
	if _, err := patch(t, h, gen.RunnerLoginUpdate{}); err != nil || l.calls != calls || load(t, h).Version != 5 {
		t.Error("an empty request changed something", err)
	}
}

func TestTheStoreRefuses(t *testing.T) {
	t.Parallel()
	h, l := newStore(t)
	locked := keyFile(t, "secret-pass")
	for name, tt := range map[string]struct {
		in    gen.RunnerLoginUpdate
		field string
	}{
		"an empty name":          {gen.RunnerLoginUpdate{GitName: ptr("")}, "git_name"},
		"a blank token":          {gen.RunnerLoginUpdate{GhToken: ptr("  ")}, "gh_token"},
		"a token with a newline": {gen.RunnerLoginUpdate{GhToken: ptr(canary + "\nx")}, "gh_token"},
		"a long email":           {gen.RunnerLoginUpdate{GitEmail: ptr(strings.Repeat("e", 201))}, "git_email"},
		"a passphrase":           {gen.RunnerLoginUpdate{SigningKeySource: ptr(gen.Paste), SigningKey: &locked}, "signing_key"},
		"no source":              {gen.RunnerLoginUpdate{SigningKey: &locked}, "signing_key_source"},
		"set and clear":          {gen.RunnerLoginUpdate{GhToken: ptr(canary), Clear: &[]gen.RunnerLoginField{gen.GhToken}}, "clear[0]"},
		"a bad plugin":           {gen.RunnerLoginUpdate{Plugins: &[]gen.HostSetupPlugin{{Marketplace: "a/b", Plugin: "x"}}}, "plugins[0].plugin"},
	} {
		_, err := patch(t, h, tt.in)
		var p *problem.Error
		if !errors.As(err, &p) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		data, err := json.Marshal(p.Fields)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, tt.field) {
			t.Errorf("%s: %s lacks %s", name, text, tt.field)
		}
		if strings.Contains(text, canary) || strings.Contains(text, "PRIVATE") {
			t.Errorf("%s: the error holds a value", name)
		}
	}
	if l.calls != 0 || load(t, h).Version != 0 {
		t.Error("a refused request changed the store")
	}
}

func TestAnotherMasterKeyAndNone(t *testing.T) {
	t.Parallel()
	h, _ := newStore(t)
	if _, err := patch(t, h, gen.RunnerLoginUpdate{GhToken: ptr(canary)}); err != nil {
		t.Fatal(err)
	}
	h.SetMasterKey(bytes.Repeat([]byte{4}, 32))
	var p *problem.Error
	if _, err := h.Load(t.Context()); !errors.As(err, &p) || p.Code != gen.Conflict || !strings.Contains(p.Detail, "enter it again") {
		t.Errorf("load = %v", err)
	}
	// Replacing and deleting still work.
	if _, err := patch(t, h, gen.RunnerLoginUpdate{GhToken: ptr(canary)}); err != nil {
		t.Errorf("replace: %v", err)
	}
	if _, err := h.DeleteRunnerLogin(t.Context(), gen.DeleteRunnerLoginRequestObject{}); err != nil {
		t.Errorf("delete: %v", err)
	}
	off := runnerlogin.NewHandlers(nil, nil)
	_, get := off.GetRunnerLogin(t.Context(), gen.GetRunnerLoginRequestObject{})
	_, set := off.UpdateRunnerLogin(t.Context(), gen.UpdateRunnerLoginRequestObject{Body: &gen.RunnerLoginUpdate{}})
	_, del := off.DeleteRunnerLogin(t.Context(), gen.DeleteRunnerLoginRequestObject{})
	for _, err := range []error{get, set, del} {
		if !errors.As(err, &p) || p.Code != gen.Conflict {
			t.Errorf("without a master key: %v", err)
		}
	}
}

func TestCheckLineCountsCharacters(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		value string
		ok    bool
	}{
		"at the limit, two bytes each": {strings.Repeat("ü", runnerlogin.MaxShort), true},
		"one character too long":       {strings.Repeat("ü", runnerlogin.MaxShort+1), false},
	} {
		if _, ok := runnerlogin.CheckLine(tt.value, runnerlogin.MaxShort); ok != tt.ok {
			t.Errorf("%s: ok = %v, want %v", name, ok, tt.ok)
		}
	}
}

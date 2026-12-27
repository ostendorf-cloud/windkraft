// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func codexRejected(line string) bool {
	line = strings.TrimPrefix(line, "Error: ")
	const prefix = "Not logged in. Run `codex login`"
	return line == prefix || line == prefix+"." || line == prefix+" or set CODEX_API_KEY."
}

type loginGate struct {
	path     string
	log      *slog.Logger
	mu       sync.Mutex
	rejected map[string]*rejection
}

type rejection struct {
	id              [sha256.Size]byte
	keyringSignedIn bool
}

// Keep the gate with the runner's restart state. Only the comparison
// digests survive, never credentials or a pending positive check.
func (g *loginGate) restore(root string, log *slog.Logger) error {
	g.path = filepath.Join(root, "codex-rejections.json")
	g.log = log
	data, err := os.ReadFile(g.path) //nolint:gosec // the runner's own work directory
	if os.IsNotExist(err) {
		return nil
	}
	var ids map[string][sha256.Size]byte
	if err != nil || json.Unmarshal(data, &ids) != nil {
		return errors.New("cannot read the rejected Codex logins")
	}
	g.rejected = make(map[string]*rejection, len(ids))
	for login, id := range ids {
		g.rejected[login] = &rejection{id: id}
	}
	return nil
}

func (g *loginGate) saveLocked() {
	if g.path == "" {
		return
	}
	ids := make(map[string][sha256.Size]byte, len(g.rejected))
	for login, r := range g.rejected {
		ids[login] = r.id
	}
	data, err := json.Marshal(ids)
	if err != nil || workspace.WriteFileAtomic(g.path, data) != nil {
		g.log.Error("cannot save the rejected Codex logins")
	}
}

// A successful device flow is evidence a status command alone cannot give
// for a keyring. Replace the snapshot so older checks cannot use that evidence.
func (g *loginGate) signedIn(login string, seen *rejection) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if seen != nil && g.rejected[login] == seen {
		g.rejected[login] = &rejection{id: seen.id, keyringSignedIn: true}
	}
}

func (g *loginGate) snapshot(login string) *rejection {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rejected[login]
}

func credentialID(env []string) [sha256.Size]byte { return commandCredential(env, nil) }

func commandCredential(env []string, box *runBox) [sha256.Size]byte {
	if key := strings.TrimSpace(lookupEnv(env)("CODEX_API_KEY")); key != "" {
		return sha256.Sum256([]byte(key))
	}
	if box != nil {
		if box.logins != nil && len(box.logins.files) == 1 {
			root, err := os.OpenRoot(box.logins.home)
			if err == nil {
				defer func() { _ = root.Close() }()
				data, err := readLogin(root, box.logins.files[0].name)
				if err == nil {
					return agent.CodexCredentialID(data)
				}
			}
		}
		return [sha256.Size]byte{}
	}
	if dir := agent.CodexHome(env); dir != "" && !agent.CodexKeyring(dir) {
		data, err := hostLogin(filepath.Join(dir, "auth.json"))
		if err == nil {
			return agent.CodexCredentialID(data)
		}
	}
	return [sha256.Size]byte{}
}

func (g *loginGate) blocked(f *wire.Start) bool {
	_, ok := g.rejected[f.Login]
	return f.AgentType == gen.Codex && ok
}

func (g *loginGate) reject(login string, id, current [sha256.Size]byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rejected == nil {
		g.rejected = make(map[string]*rejection)
	}
	// An older command can finish after the current login was rejected.
	// Keep that rejection but invalidate any status already in flight.
	if previous := g.rejected[login]; previous != nil && previous.id == current {
		id = current
	}
	g.rejected[login] = &rejection{id: id}
	g.saveLocked()
}

// A check already in flight at rejection cannot prove recovery. The new
// credential must be present both before and after the successful check.
func (g *loginGate) recover(login string, seen *rejection, before, after [sha256.Size]byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if seen != nil && g.rejected[login] == seen && before == after && ((after != ([sha256.Size]byte{}) && after != seen.id) || (after == ([sha256.Size]byte{}) && seen.keyringSignedIn)) {
		delete(g.rejected, login)
		g.saveLocked()
	}
}

func (g *loginGate) filter(frame wire.SignInStatus) {
	for i, e := range frame.Statuses {
		if _, ok := g.rejected[e.Login]; ok && e.AgentType == gen.Codex && e.Reason != agent.ReasonIncomplete {
			frame.Statuses[i] = wire.SignInStatusEntry{AgentType: e.AgentType, Login: e.Login, State: agent.StateSignedOut, Reason: agent.ReasonNotSignedIn}
		}
	}
}

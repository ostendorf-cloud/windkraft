// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func codexRejected(line string) bool {
	line = strings.TrimPrefix(line, "Error: ")
	const prefix = "Not logged in. Run `codex login`"
	return line == prefix || line == prefix+"." || line == prefix+" or set CODEX_API_KEY."
}

// Rejections survive reconnects but expire when the runner process stops.
type loginGate struct {
	mu       sync.Mutex
	rejected map[string]*rejection
}

type rejection struct {
	id              [sha256.Size]byte
	keyringSignedIn bool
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

type launchCredential struct {
	id         [sha256.Size]byte
	incomplete bool
}

func credentialID(env []string) [sha256.Size]byte {
	return commandCredential(env, agent.CodexHome(env), nil).id
}

func commandCredential(env []string, dir string, box *runBox) launchCredential {
	if key := strings.TrimSpace(lookupEnv(env)("CODEX_API_KEY")); key != "" {
		return launchCredential{id: sha256.Sum256([]byte(key))}
	}
	if box != nil {
		if box.logins == nil || len(box.logins.files) != 1 {
			return launchCredential{}
		}
		file := box.logins.files[0]
		if agent.CodexKeyring(filepath.Dir(file.host)) {
			return launchCredential{}
		}
		root, err := os.OpenRoot(box.logins.home)
		if err != nil {
			return launchCredential{incomplete: true}
		}
		defer func() { _ = root.Close() }()
		return fileCredential(boundedLogin(root, file.name))
	}
	if dir != "" && !agent.CodexKeyring(dir) {
		return fileCredential(hostLogin(filepath.Join(dir, "auth.json")))
	}
	return launchCredential{}
}

// Without a file Codex can still use a non-file login. A present file
// must supply a credential even when the status command succeeded.
func fileCredential(data []byte, err error) launchCredential {
	if os.IsNotExist(err) {
		return launchCredential{}
	}
	id := agent.CodexCredentialID(data)
	return launchCredential{id: id, incomplete: err != nil || id == ([sha256.Size]byte{})}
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
}

// A check already in flight at rejection cannot prove recovery. The new
// credential must be present both before and after the successful check.
func (g *loginGate) recover(login string, seen *rejection, before, after [sha256.Size]byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if seen != nil && g.rejected[login] == seen && before == after && ((after != ([sha256.Size]byte{}) && after != seen.id) || (after == ([sha256.Size]byte{}) && seen.keyringSignedIn)) {
		delete(g.rejected, login)
	}
}

func (g *loginGate) filter(frame wire.SignInStatus) {
	for i, e := range frame.Statuses {
		if _, ok := g.rejected[e.Login]; ok && e.AgentType == gen.Codex && e.Reason != agent.ReasonIncomplete {
			frame.Statuses[i] = wire.SignInStatusEntry{AgentType: e.AgentType, Login: e.Login, State: agent.StateSignedOut, Reason: agent.ReasonNotSignedIn}
		}
	}
}

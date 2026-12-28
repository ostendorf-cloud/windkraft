// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"time"
)

// DropArchive removes a pinned download, as if the pin of an architecture were missing.
func (s *Setup) DropArchive(agent, arch string) { delete(s.v.Agents[agent].Archives, arch) }

// DropUVArchive removes a pinned download of uv.
func (s *Setup) DropUVArchive(arch string) { delete(s.v.UV.Archives, arch) }

// DropProgramArchive removes a pinned download of mise or gh.
func (s *Setup) DropProgramArchive(name, arch string) {
	delete(map[string]Agent{"mise": s.v.Mise, "gh": s.v.Gh}[name].Archives, arch)
}

// BumpUV moves uv to a version the host does not have.
func (s *Setup) BumpUV() { s.v.UV.Version = "99.0.0" }

// SetDrain makes the update wait for the runs in small steps.
func (s *Setup) SetDrain(poll, longest, reserve time.Duration) {
	s.drain = drainConfig{poll: poll, max: longest, reserve: reserve}
}

// SetReconnect makes the hardening try the second connection in small steps.
func (s *Setup) SetReconnect(settle, pause, limit time.Duration) {
	s.reconnect = reconnectConfig{settle: settle, pause: pause, limit: limit, attempt: limit}
}

// SetRestart makes the update wait for the restarted service in small steps.
func (s *Setup) SetRestart(poll, settle, limit time.Duration) {
	s.restart = restartConfig{poll: poll, settle: settle, limit: limit}
}

// SetConnect makes an operation wait for the connection of the runner in small steps.
func (s *Setup) SetConnect(poll, limit time.Duration) {
	s.connect = connectConfig{poll: poll, limit: limit}
}

// SetSmokeClock sets the clock that tells whether the time limit ended the smoke run.
func (s *Setup) SetSmokeClock(now func() time.Time) { s.smoke.now = now }

// KeyScript reads the key files of an account, for the test with a real shell.
var KeyScript = keyScript

// WritableMarker starts the line of KeyScript for a file that others can write.
const WritableMarker = writableMarker

// WSLStaleScript is the check for a restart of WSL, for the test with a real shell.
var WSLStaleScript = wslStaleScript

// MatchScript is the search for Match blocks, for the test with a real shell.
var MatchScript = matchScript

// DrainBudget is how long the wait of an update may last in ctx.
func (s *Setup) DrainBudget(ctx context.Context) time.Duration { return s.drain.budget(ctx) }

// BumpVersions moves a package and an agent to a version the host does not have.
func (s *Setup) BumpVersions() {
	for i := range s.v.Packages {
		if s.v.Packages[i].Name == claudePackage {
			s.v.Packages[i].Version = "99.0.0-1"
		}
	}
	a := s.v.Agents["codex"]
	a.Version = "99.0.0"
	s.v.Agents["codex"] = a
}

// BumpClaude moves the pin of Claude Code, as a new release of windkraft does.
func (s *Setup) BumpClaude() {
	for i := range s.v.Packages {
		if s.v.Packages[i].Name == claudePackage {
			s.v.Packages[i].Version = "99.0.0-1"
		}
	}
}

// Options is what the server brings to a setup, for a test that builds a second Setup.
func (s *Setup) Options() Options { return s.opt }

// WriteScript and AsUserIn are the commands of the setup, for the test with a real shell.
var (
	WriteScript = writeScript
	AsUserIn    = asUserIn
)

// CodexDiff compares the checkout of a plugin with the cache of Codex.
func CodexDiff(checkout, cache string) string { return codexDiff(checkout, cache) }

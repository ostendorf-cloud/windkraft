// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const (
	// releaseAfter is the silence after which a short held end of the output shows,
	// so a prompt is not kept back.
	releaseAfter = 250 * time.Millisecond
	// ghTokenTimeout bounds the call that reads the login of gh.
	ghTokenTimeout = 10 * time.Second
)

// ghAuthToken reads the token gh is logged in with.
func ghAuthToken(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	cmd.Env = config.ChildEnv(os.Environ(), "GH_PROMPT_DISABLED=1")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("gh auth token failed: " + err.Error()) // never the output
	}
	return strings.TrimSpace(string(out)), nil
}

// secretSet is what is searched for now: the token of the runner, the read
// token of the run, the login of gh and the secret variables of the runner. It
// is read again each time, since a login can change.
func (r *Runner) secretSet(ctx context.Context, readToken string) *secrets.Set {
	known := secrets.FromEnviron(os.Environ())
	known = append(known,
		secrets.Known{Value: r.o.Token.Reveal(), Source: secrets.RunnerToken},
		secrets.Known{Value: readToken, Source: secrets.RunToken})
	ctx, cancel := context.WithTimeout(ctx, ghTokenTimeout)
	defer cancel()
	if token, err := r.o.GitHubToken(ctx); err != nil {
		// Said once, and again only after the login could be read in between.
		if !r.ghUnread.Swap(true) {
			r.log.Warn("the login of gh cannot be read, only the patterns find its token", "error", err)
		}
	} else {
		r.ghUnread.Store(false)
		known = append(known, secrets.Known{Value: token, Source: secrets.GitHubLogin})
	}
	return secrets.NewSet(known)
}

// reportCatches makes a run tell the server about the secrets it finds. A frame
// waits for a connection when there is none.
func (r *Runner) reportCatches(u *run) {
	u.onCatch = func(place string, m secrets.Match) {
		u.log.Warn("a secret was caught and removed", "place", place, "source", m.Source, "name", m.Name)
		r.emit(wire.SecretCaught{Type: wire.TypeSecretCaught, RunID: u.id, Place: place, Source: string(m.Source), Name: m.Name}, uuid.Nil)
	}
}

// useSecrets sets what the run searches for. It is called before the first output.
func (u *run) useSecrets(set *secrets.Set) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.secrets, u.filter = set, set.Filter()
}

func (u *run) secretSet() *secrets.Set {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.secrets
}

// redact replaces the secrets of a text of the run and reports them. place says
// what the text is.
func (u *run) redact(place, text string) string {
	out, found := u.secretSet().Redact(text)
	u.caught(place, found)
	return out
}

// caught reports each login once in a run.
func (u *run) caught(place string, found []secrets.Match) {
	var fresh []secrets.Match
	u.mu.Lock()
	for _, m := range found {
		if !u.reported[m] {
			if u.reported == nil {
				u.reported = map[secrets.Match]bool{}
			}
			u.reported[m] = true
			fresh = append(fresh, m)
		}
	}
	u.mu.Unlock()
	if u.onCatch == nil {
		return
	}
	for _, m := range fresh {
		u.onCatch(place, m)
	}
}

// flushOutput gives the held end of the output to the spool: the output ended.
func (u *run) flushOutput() {
	u.mu.Lock()
	found, err := u.flushLocked()
	u.mu.Unlock()
	u.caught(wire.PlaceOutput, found)
	if err != nil {
		u.log.Error("spool output", "error", err)
	}
}

func (u *run) flushLocked() ([]secrets.Match, error) {
	u.releaseSeq++
	out, found := u.filter.Flush()
	if u.failure != "" || u.spool == nil || len(out) == 0 {
		return found, nil
	}
	return found, u.storeLocked(out)
}

// armReleaseLocked releases a short held end when no byte follows for a while.
func (u *run) armReleaseLocked() {
	u.releaseSeq++
	if !u.filter.Releasable() {
		return
	}
	seq := u.releaseSeq
	time.AfterFunc(releaseAfter, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if seq != u.releaseSeq || u.finished != nil || u.failure != "" || u.spool == nil {
			return
		}
		if out := u.filter.Release(); len(out) > 0 {
			if err := u.storeLocked(out); err != nil {
				u.log.Error("spool output", "error", err)
			}
		}
	})
}

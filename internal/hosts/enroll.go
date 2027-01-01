// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// commandLifetime is how long the command of a host is valid when the request names no time.
const commandLifetime = time.Hour

// minCommandLifetime is the shortest time a request may name.
const minCommandLifetime = time.Minute

//go:embed install.sh
var installScript string

// ErrEnrollment is the answer to a token of a command that is unknown, used or ended.
var ErrEnrollment = errors.New("the token of the command is not valid")

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// SetCommand sets the release of the server and its public URL: what a command installs and where
// the machine connects to. Call it before the handlers serve.
func (h *Handlers) SetCommand(version, publicURL string) {
	h.version, h.publicURL = strings.TrimPrefix(version, "v"), strings.TrimRight(publicURL, "/")
}

func (h *Handlers) checkRelease() error {
	if !releaseVersion.MatchString(h.version) || h.publicURL == "" {
		return problem.Conflict("This server has no release version, so it cannot tell a machine what to install: run a released build")
	}
	return nil
}

// CreateHostCommand makes a new command for a host and ends the earlier one.
func (h *Handlers) CreateHostCommand(ctx context.Context, req gen.CreateHostCommandRequestObject) (gen.CreateHostCommandResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := h.checkRelease(); err != nil {
		return nil, err
	}
	lifetime := commandLifetime
	if req.Body != nil && req.Body.ExpiresInSeconds != nil {
		lifetime = time.Duration(*req.Body.ExpiresInSeconds) * time.Second
		if lifetime < minCommandLifetime || lifetime > commandLifetime {
			return nil, problem.Invalid(problem.Field("expires_in_seconds", gen.InvalidFormat))
		}
	}
	tok, hash, err := token.GenerateEnroll()
	if err != nil {
		return nil, fmt.Errorf("make the token of a command: %w", err)
	}
	var createdBy *uuid.UUID
	if u, ok := auth.UserFrom(ctx); ok && u.ID != uuid.Nil {
		id := u.ID
		createdBy = &id
	}
	ends := h.now().UTC().Add(lifetime).Truncate(time.Second)
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if _, err := q.GetHost(ctx, req.HostId); db.IsNoRows(err) {
			return problem.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("get host: %w", err)
		}
		if err := q.DeleteHostEnrollments(ctx, req.HostId); err != nil {
			return fmt.Errorf("end the earlier command: %w", err)
		}
		return q.CreateHostEnrollment(ctx, sqlcgen.CreateHostEnrollmentParams{HostID: req.HostId, TokenHash: hash, ExpiresAt: ends, CreatedBy: createdBy})
	})
	if err != nil {
		return nil, err
	}
	command := fmt.Sprintf("curl -fsSL %s/v1/host-install | sudo sh -s -- --token %s", h.publicURL, tok)
	return gen.CreateHostCommand201JSONResponse{Command: command, Token: tok, ExpiresAt: ends}, nil
}

// Enroll exchanges the token of a command for the lasting token of the service. A token works
// once. It returns ErrEnrollment for a token that does not count.
func (h *Handlers) Enroll(ctx context.Context, presented string) (gen.HostEnrollment, error) {
	var none gen.HostEnrollment
	if err := h.enabled(); err != nil {
		return none, err
	}
	if !token.Shape(presented, token.EnrollPrefix) {
		return none, ErrEnrollment
	}
	tok, hash, err := token.GenerateHost()
	if err != nil {
		return none, fmt.Errorf("make the token of a host: %w", err)
	}
	var hostID uuid.UUID
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		id, err := q.ClaimHostEnrollment(ctx, sqlcgen.ClaimHostEnrollmentParams{TokenHash: token.Hash(presented), Now: h.now().UTC()})
		if db.IsNoRows(err) {
			return ErrEnrollment
		}
		if err != nil {
			return fmt.Errorf("claim the token of a command: %w", err)
		}
		hostID = id
		return q.SetHostServiceToken(ctx, sqlcgen.SetHostServiceTokenParams{ID: id, ServiceTokenHash: hash})
	})
	if err != nil {
		return none, err
	}
	// A service with the old token, on this or another machine, is done.
	h.dropService(hostID, "the host was added again")
	h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	return gen.HostEnrollment{HostId: hostID, Token: tok}, nil
}

// InstallScript is the script of the command for this server. It holds no secret.
func (h *Handlers) InstallScript() (string, error) {
	if err := h.checkRelease(); err != nil {
		return "", err
	}
	if h.setup == nil {
		return "", problem.Conflict("The setup of hosts is off in this build")
	}
	cosign, base, identity, issuer := h.setup.Release()
	r := strings.NewReplacer(
		"@@SERVER@@", ops.Quote(h.publicURL), "@@VERSION@@", ops.Quote(h.version),
		"@@RELEASE_BASE@@", ops.Quote(base), "@@IDENTITY@@", ops.Quote(identity), "@@ISSUER@@", ops.Quote(issuer),
		"@@COSIGN_URL_AMD64@@", ops.Quote(cosign.URL["amd64"]), "@@COSIGN_SHA_AMD64@@", ops.Quote(cosign.SHA256["amd64"]),
		"@@COSIGN_URL_ARM64@@", ops.Quote(cosign.URL["arm64"]), "@@COSIGN_SHA_ARM64@@", ops.Quote(cosign.SHA256["arm64"]),
	)
	return r.Replace(installScript), nil
}

// GetHostInstallScript serves the script.
func (h *Handlers) GetHostInstallScript(context.Context, gen.GetHostInstallScriptRequestObject) (gen.GetHostInstallScriptResponseObject, error) {
	script, err := h.InstallScript()
	if err != nil {
		return nil, err
	}
	return gen.GetHostInstallScript200TextxShellscriptResponse{Body: strings.NewReader(script), ContentLength: int64(len(script))}, nil
}

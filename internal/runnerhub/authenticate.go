// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// maxTokenLength bounds the header before it is hashed.
const maxTokenLength = 200

// runnerIdentity is the runner a valid token belongs to.
type runnerIdentity struct {
	ID        uuid.UUID
	Name      string
	Enabled   bool
	TokenHash []byte
	// Host says that the token is the one of the service of a host: ID is the one of the host.
	Host bool
}

type identityKey struct{}

var rateLimited = &problem.Error{Code: gen.RateLimited, Title: "Too many requests"}

// errRateLimited is returned to a client address with too many failed checks.
func errRateLimited(wait time.Duration) *problem.Error {
	e := *rateLimited
	e.Header = http.Header{"Retry-After": {strconv.Itoa(max(1, int(wait/time.Second)+1))}}
	return &e
}

// bearer reads the token of a request. Only the Authorization header counts:
// a token in the query string is refused, so it never lands in a log or a
// history.
func bearer(r *http.Request) (string, bool) {
	q := r.URL.Query()
	for _, name := range []string{"token", "access_token", "authorization", "bearer"} {
		if q.Has(name) {
			return "", false
		}
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, tok, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || tok == "" || len(tok) > maxTokenLength || strings.ContainsAny(tok, " \t\r\n") {
		return "", false
	}
	return tok, true
}

// authenticate checks the bearer token of a request. A failure counts against
// the client address, and an address over its limit is answered without a
// look at the token.
func (h *Hub) authenticate(ctx context.Context, r *http.Request) (runnerIdentity, error) {
	key := auth.ClientKey(r, h.ipHeader)
	if over, wait := h.failedAuth.Over(key); over {
		return runnerIdentity{}, errRateLimited(wait)
	}
	fail := func() (runnerIdentity, error) {
		if ok, wait := h.failedAuth.Allow(key); !ok {
			return runnerIdentity{}, errRateLimited(wait)
		}
		return runnerIdentity{}, auth.ErrUnauthenticated
	}
	tok, ok := bearer(r)
	if !ok {
		return fail()
	}
	hash := token.Hash(tok)
	if strings.HasPrefix(tok, token.HostPrefix) {
		row, err := h.q.GetHostByServiceToken(ctx, hash)
		if db.IsNoRows(err) || h.hosts == nil {
			return fail()
		}
		if err != nil {
			return runnerIdentity{}, fmt.Errorf("look up the host: %w", err)
		}
		if subtle.ConstantTimeCompare(row.ServiceTokenHash, hash) != 1 {
			return fail()
		}
		return runnerIdentity{ID: row.ID, TokenHash: hash, Host: true}, nil
	}
	row, err := h.q.GetRunnerAuth(ctx, hash)
	if db.IsNoRows(err) {
		return fail()
	}
	if err != nil {
		return runnerIdentity{}, fmt.Errorf("look up the runner: %w", err)
	}
	// The lookup went by the hash. The comparison keeps the check of the
	// secret in one place that does not depend on the database.
	if subtle.ConstantTimeCompare(row.TokenHash, hash) != 1 {
		return fail()
	}
	return runnerIdentity{ID: row.ID, Name: row.Name, Enabled: row.Enabled, TokenHash: row.TokenHash}, nil
}

// AuthenticateRunner is the hook the router calls before the connection. It
// accepts every valid token, also of a disabled runner: the connection
// refuses that one with a close code. It returns the request with the runner
// in its context, so the connection does not look the token up again. An
// error that is not auth.ErrUnauthenticated or a problem is a fault of the
// server.
func (h *Hub) AuthenticateRunner(r *http.Request) (*http.Request, error) {
	id, err := h.authenticate(r.Context(), r)
	if err != nil {
		return r, err
	}
	return r.WithContext(context.WithValue(r.Context(), identityKey{}, id)), nil
}

// identityFor returns the runner the hook found, or looks the token up when
// the route was mounted without the hook.
func (h *Hub) identityFor(r *http.Request) (runnerIdentity, error) {
	if id, ok := r.Context().Value(identityKey{}).(runnerIdentity); ok {
		return id, nil
	}
	return h.authenticate(r.Context(), r)
}

// writeProblemJSON answers with a problem document.
func writeProblemJSON(w http.ResponseWriter, status int, code gen.ErrorCode, title string, header http.Header) {
	body, err := json.Marshal(gen.Problem{Type: "about:blank", Title: title, Status: status, Code: code})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	for k, v := range header {
		w.Header()[k] = v
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeError answers with the problem of an error.
func writeError(w http.ResponseWriter, err error) {
	var pe *problem.Error
	if !errors.As(err, &pe) {
		pe = problem.ErrInternal
	}
	status := pe.Status
	if status == 0 {
		status = problem.StatusByCode[pe.Code]
	}
	writeProblemJSON(w, status, pe.Code, pe.Title, pe.Header)
}

// AuthenticateRunRead checks the read token of an agent run, the bearer token
// of a request without a session. It returns the ID of the run. A valid token
// belongs to a live run whose runner allows read access, also while the runner
// is paused: an unknown token, a token of an ended run and a token of a runner
// without read access give auth.ErrUnauthenticated. A failure counts against
// the client address, like the check of a runner token.
func (h *Hub) AuthenticateRunRead(r *http.Request) (uuid.UUID, bool, error) {
	key := auth.ClientKey(r, h.ipHeader)
	if over, wait := h.failedAuth.Over(key); over {
		return uuid.Nil, false, errRateLimited(wait)
	}
	fail := func() (uuid.UUID, bool, error) {
		if ok, wait := h.failedAuth.Allow(key); !ok {
			return uuid.Nil, false, errRateLimited(wait)
		}
		return uuid.Nil, false, auth.ErrUnauthenticated
	}
	tok, ok := bearer(r)
	if !ok || !token.Shape(tok, token.ReadPrefix) {
		return fail()
	}
	row, err := h.q.GetRunByReadToken(r.Context(), token.Hash(tok))
	if db.IsNoRows(err) {
		return fail()
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("look up the run of a read token: %w", err)
	}
	return row.ID, row.OrchestratorTurnID != nil, nil
}

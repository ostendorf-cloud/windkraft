// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// maxEnrollHeader bounds the header before the token in it is looked at.
const maxEnrollHeader = 200

// EnrollHost exchanges the token of a command for the token of a host. The token is the bearer
// token of the request: it needs no session. Failures count per client address.
func (a *API) EnrollHost(ctx context.Context, _ gen.EnrollHostRequestObject) (gen.EnrollHostResponseObject, error) {
	r := requestFrom(ctx)
	if r == nil {
		return nil, ErrInternal
	}
	key := auth.ClientKey(r, a.clientIPHeader)
	limited := func(wait time.Duration) error {
		e := *ErrRateLimited
		e.Header = http.Header{"Retry-After": {strconv.Itoa(max(1, int(wait/time.Second)+1))}}
		return &e
	}
	if a.enrollLimit != nil {
		if over, wait := a.enrollLimit.Over(key); over {
			return nil, limited(wait)
		}
	}
	scheme, tok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || len(tok) > maxEnrollHeader {
		tok = ""
	}
	out, err := a.Hosts().Enroll(ctx, tok)
	if errors.Is(err, hosts.ErrEnrollment) {
		if a.enrollLimit != nil {
			if ok, wait := a.enrollLimit.Allow(key); !ok {
				return nil, limited(wait)
			}
		}
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	return gen.EnrollHost201JSONResponse(out), nil
}

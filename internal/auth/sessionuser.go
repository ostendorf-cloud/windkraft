// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// SessionUser returns the user of the request when it came with a session. A
// request with an API token gets problem.ErrSessionRequired: no token mints or
// revokes tokens, and none approves an initiative.
func SessionUser(ctx context.Context) (User, error) {
	if _, ok := APITokenFrom(ctx); ok {
		return User{}, problem.ErrSessionRequired
	}
	u, ok := UserFrom(ctx)
	if !ok {
		return User{}, problem.ErrUnauthenticated
	}
	return u, nil
}

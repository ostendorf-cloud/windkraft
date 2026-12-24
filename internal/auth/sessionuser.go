// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// SessionUser returns the user of the request when it came with a session. A
// request with an API token gets problem.ErrSessionRequired. It guards
// everything only a session may do, for example that no token mints tokens,
// redirects the notifications of its owner or approves in their place.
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

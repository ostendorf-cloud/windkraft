// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestSessionUser(t *testing.T) {
	t.Parallel()
	user := auth.User{ID: uuid.New(), Login: "octocat"}
	signedIn := auth.WithUser(context.Background(), user)

	got, err := auth.SessionUser(signedIn)
	if err != nil || got.ID != user.ID {
		t.Errorf("a session: user = %+v, err = %v", got, err)
	}
	if _, err := auth.SessionUser(auth.WithAPIToken(signedIn, auth.APIToken{ID: uuid.New(), Access: "full"})); !errors.Is(err, problem.ErrSessionRequired) {
		t.Errorf("a token: err = %v, want session required", err)
	}
	if _, err := auth.SessionUser(context.Background()); !errors.Is(err, problem.ErrUnauthenticated) {
		t.Errorf("nobody: err = %v, want unauthenticated", err)
	}
}

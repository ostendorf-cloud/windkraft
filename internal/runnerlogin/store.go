// SPDX-License-Identifier: Elastic-2.0

// Package runnerlogin stores the GitHub login of the installation once, sealed
// with the master key, together with the list of plugins the hosts get. It
// knows nothing of hosts, so a runner that is not reached over SSH can use it.
package runnerlogin

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// The associated data of the ciphertexts: the table and the field.
var (
	ghTokenPlace    = []byte("runner_login.gh_token")
	signingKeyPlace = []byte("runner_login.signing_key")
)

// keyVersion is the version of the master key, as for the keys of the hosts.
const keyVersion = 1

// Field is one field of the login.
type Field struct {
	// Value is empty while the field has none.
	Value string
	// Version is the counter value of the last change, 0 while the field was never set.
	Version int64
}

// ClearedSince reports whether the field was cleared after the version a host has.
func (f Field) ClearedSince(host int64) bool { return f.Value == "" && f.Version > host }

// Login is the stored login, opened, for the code of the server.
type Login struct {
	// Version is the counter of the store.
	Version    int64
	GitName    Field
	GitEmail   Field
	GhToken    Field
	SigningKey Field
	Plugins    []gen.HostSetupPlugin
}

func openSealed(key, place, sealed []byte) (string, error) {
	if sealed == nil {
		return "", nil
	}
	plain, err := seal.Open(key, place, sealed)
	if err != nil {
		return "", problem.Conflict("The stored login does not open with the master key: enter it again").WithCause(err)
	}
	return string(plain), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func plugins(raw []byte) ([]gen.HostSetupPlugin, error) {
	out := []gen.HostSetupPlugin{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("read the plugins: %w", err)
	}
	return out, nil
}

// load reads and opens the stored login.
func load(ctx context.Context, pool *pgxpool.Pool, masterKey []byte) (Login, error) {
	row, err := sqlcgen.New(pool).GetRunnerLogin(ctx)
	if err != nil {
		return Login{}, fmt.Errorf("get the stored login: %w", err)
	}
	token, err := openSealed(masterKey, ghTokenPlace, row.GhTokenCiphertext)
	if err != nil {
		return Login{}, err
	}
	key, err := openSealed(masterKey, signingKeyPlace, row.SigningKeyCiphertext)
	if err != nil {
		return Login{}, err
	}
	list, err := plugins(row.Plugins)
	if err != nil {
		return Login{}, err
	}
	return Login{
		Version:    row.Version,
		GitName:    Field{deref(row.GitName), row.GitNameVersion},
		GitEmail:   Field{deref(row.GitEmail), row.GitEmailVersion},
		GhToken:    Field{token, row.GhTokenVersion},
		SigningKey: Field{key, row.SigningKeyVersion},
		Plugins:    list,
	}, nil
}

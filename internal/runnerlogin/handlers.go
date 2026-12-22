// SPDX-License-Identifier: Elastic-2.0

package runnerlogin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// Listener is told after a change of the store was committed.
type Listener interface{ Changed(ctx context.Context) }

// Handlers implements the operations on the stored login.
type Handlers struct {
	pool *pgxpool.Pool
	// masterKey is nil while the hosts are off.
	masterKey []byte
	listener  Listener
}

// NewHandlers returns the handlers. A nil masterKey turns them off: every operation answers 409.
func NewHandlers(pool *pgxpool.Pool, masterKey []byte) *Handlers {
	return &Handlers{pool: pool, masterKey: masterKey}
}

// SetMasterKey turns the store on. Call it before the handlers serve.
func (h *Handlers) SetMasterKey(key []byte) { h.masterKey = key }

// SetListener sets who is told of a change. Call it before the handlers serve.
func (h *Handlers) SetListener(l Listener) { h.listener = l }

// Load returns the stored login, opened, for the code of the server. A value
// that does not open with the master key is a conflict.
func (h *Handlers) Load(ctx context.Context) (Login, error) { return load(ctx, h.pool, h.masterKey) }

func (h *Handlers) enabled() error {
	if h.masterKey == nil {
		return problem.Conflict("Hosts are off: set WINDKRAFT_HOSTS_SECRET or WINDKRAFT_HOSTS_SECRET_FILE to 32 random bytes in base64")
	}
	return nil
}

// view is what a person sees of the store: never a secret.
func view(row sqlcgen.RunnerLogin) (gen.RunnerLogin, error) {
	list, err := plugins(row.Plugins)
	if err != nil {
		return gen.RunnerLogin{}, err
	}
	out := gen.RunnerLogin{
		GitName: row.GitName, GitEmail: row.GitEmail, GhTokenSet: row.GhTokenCiphertext != nil,
		SigningPublicKey: row.SigningPublicKey, Plugins: list,
	}
	if row.Version > 0 {
		out.UpdatedAt = &row.UpdatedAt
	}
	return out, nil
}

// GetRunnerLogin returns the stored login without its secrets.
func (h *Handlers) GetRunnerLogin(ctx context.Context, _ gen.GetRunnerLoginRequestObject) (gen.GetRunnerLoginResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	row, err := sqlcgen.New(h.pool).GetRunnerLogin(ctx)
	if err != nil {
		return nil, fmt.Errorf("get the stored login: %w", err)
	}
	out, err := view(row)
	if err != nil {
		return nil, err
	}
	return gen.GetRunnerLogin200JSONResponse(out), nil
}

// change is a checked request: nil values stay as they are.
type change struct {
	gitName, gitEmail, ghToken *string
	// key is the new private key, public its line.
	key     []byte
	public  string
	plugins *[]gen.HostSetupPlugin
	clear   []gen.RunnerLoginField
}

func (c change) empty() bool {
	return c.gitName == nil && c.gitEmail == nil && c.ghToken == nil && c.key == nil && c.plugins == nil && len(c.clear) == 0
}

// check validates a request. A field error names the field and never holds a value.
func check(in gen.RunnerLoginUpdate) (change, []gen.FieldError, error) {
	var out change
	var fields []gen.FieldError
	bad := func(field string, code gen.FieldErrorCode) { fields = append(fields, problem.Field(field, code)) }
	line := func(field string, v *string, limit int) *string {
		if v == nil {
			return nil
		}
		s := strings.TrimSpace(*v)
		// An empty value is refused: nothing is cleared by accident.
		if s == "" {
			bad(field, gen.Required)
			return nil
		}
		if code, ok := CheckLine(*v, limit); !ok {
			bad(field, code)
			return nil
		}
		return &s
	}
	out.gitName = line("git_name", in.GitName, MaxShort)
	out.gitEmail = line("git_email", in.GitEmail, MaxShort)
	out.ghToken = line("gh_token", in.GhToken, MaxToken)

	switch source := in.SigningKeySource; {
	case source == nil:
		if in.SigningKey != nil {
			bad("signing_key_source", gen.Required)
		}
	case *source == gen.Generate:
		if in.SigningKey != nil {
			bad("signing_key", gen.InvalidFormat)
			break
		}
		private, public, err := seal.GenerateKey()
		if err != nil {
			return out, nil, err
		}
		out.key, out.public = private, public
	case *source == gen.Paste:
		if in.SigningKey == nil || strings.TrimSpace(*in.SigningKey) == "" {
			bad("signing_key", gen.Required)
			break
		}
		if f := SigningKeyError("signing_key", *in.SigningKey); f != nil {
			fields = append(fields, *f)
			break
		}
		private, public, err := seal.ParseKey(*in.SigningKey)
		if err != nil {
			return out, nil, fmt.Errorf("read the signing key: %w", err)
		}
		out.key, out.public = private, public
	default:
		bad("signing_key_source", gen.InvalidFormat)
	}
	if in.Plugins != nil {
		fields = append(fields, PluginErrors("plugins", *in.Plugins)...)
		out.plugins = in.Plugins
	}
	if in.Clear != nil {
		sent := map[gen.RunnerLoginField]bool{
			gen.GitName: in.GitName != nil, gen.GitEmail: in.GitEmail != nil, gen.GhToken: in.GhToken != nil,
			gen.SigningKey: in.SigningKey != nil || in.SigningKeySource != nil,
		}
		for i, f := range *in.Clear {
			// A field is set or cleared, not both.
			if !f.Valid() || sent[f] {
				bad(fmt.Sprintf("clear[%d]", i), gen.InvalidFormat)
				continue
			}
			if !slices.Contains(out.clear, f) {
				out.clear = append(out.clear, f)
			}
		}
	}
	return out, fields, nil
}

func params(row sqlcgen.RunnerLogin) sqlcgen.UpdateRunnerLoginParams {
	return sqlcgen.UpdateRunnerLoginParams{
		Version: row.Version, GitName: row.GitName, GitEmail: row.GitEmail, GhTokenCiphertext: row.GhTokenCiphertext,
		SigningKeyCiphertext: row.SigningKeyCiphertext, SigningPublicKey: row.SigningPublicKey, KeyVersion: row.KeyVersion,
		Plugins: row.Plugins, GitNameVersion: row.GitNameVersion, GitEmailVersion: row.GitEmailVersion,
		GhTokenVersion: row.GhTokenVersion, SigningKeyVersion: row.SigningKeyVersion, PluginsVersion: row.PluginsVersion,
	}
}

// apply writes a change into the row. Every changed field takes the new value of the counter.
func (h *Handlers) apply(row *sqlcgen.RunnerLogin, c change) error {
	row.Version++
	v := row.Version
	row.KeyVersion = keyVersion
	if c.gitName != nil {
		row.GitName, row.GitNameVersion = c.gitName, v
	}
	if c.gitEmail != nil {
		row.GitEmail, row.GitEmailVersion = c.gitEmail, v
	}
	if c.ghToken != nil {
		sealed, err := seal.Seal(h.masterKey, ghTokenPlace, []byte(*c.ghToken))
		if err != nil {
			return err
		}
		row.GhTokenCiphertext, row.GhTokenVersion = sealed, v
	}
	if c.key != nil {
		sealed, err := seal.Seal(h.masterKey, signingKeyPlace, c.key)
		if err != nil {
			return err
		}
		row.SigningKeyCiphertext, row.SigningPublicKey, row.SigningKeyVersion = sealed, &c.public, v
	}
	if c.plugins != nil {
		data, err := json.Marshal(*c.plugins)
		if err != nil {
			return fmt.Errorf("encode the plugins: %w", err)
		}
		row.Plugins, row.PluginsVersion = data, v
	}
	for _, f := range c.clear {
		switch f {
		case gen.GitName:
			row.GitName, row.GitNameVersion = nil, v
		case gen.GitEmail:
			row.GitEmail, row.GitEmailVersion = nil, v
		case gen.GhToken:
			row.GhTokenCiphertext, row.GhTokenVersion = nil, v
		case gen.SigningKey:
			row.SigningKeyCiphertext, row.SigningPublicKey, row.SigningKeyVersion = nil, nil, v
		}
	}
	return nil
}

// write changes the row in one transaction and returns what a person sees of it.
func (h *Handlers) write(ctx context.Context, edit func(*sqlcgen.RunnerLogin) error) (gen.RunnerLogin, error) {
	var out gen.RunnerLogin
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := q.LockRunnerLogin(ctx)
		if err != nil {
			return fmt.Errorf("lock the stored login: %w", err)
		}
		if err := edit(&row); err != nil {
			return err
		}
		if err := q.UpdateRunnerLogin(ctx, params(row)); err != nil {
			return fmt.Errorf("update the stored login: %w", err)
		}
		row, err = q.GetRunnerLogin(ctx)
		if err != nil {
			return fmt.Errorf("get the stored login: %w", err)
		}
		out, err = view(row)
		return err
	})
	return out, err
}

// UpdateRunnerLogin changes the fields the request names and tells the listener.
func (h *Handlers) UpdateRunnerLogin(ctx context.Context, req gen.UpdateRunnerLoginRequestObject) (gen.UpdateRunnerLoginResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	c, fields, err := check(*req.Body)
	if err != nil {
		return nil, err
	}
	if len(fields) > 0 {
		return nil, problem.Invalid(fields...)
	}
	if c.empty() {
		row, err := sqlcgen.New(h.pool).GetRunnerLogin(ctx)
		if err != nil {
			return nil, fmt.Errorf("get the stored login: %w", err)
		}
		out, err := view(row)
		if err != nil {
			return nil, err
		}
		return gen.UpdateRunnerLogin200JSONResponse(out), nil
	}
	out, err := h.write(ctx, func(row *sqlcgen.RunnerLogin) error { return h.apply(row, c) })
	if err != nil {
		return nil, err
	}
	if h.listener != nil {
		h.listener.Changed(ctx)
	}
	return gen.UpdateRunnerLogin200JSONResponse(out), nil
}

// DeleteRunnerLogin puts the four fields back to never set, so the hosts keep
// their copy and nothing is sent. The counter keeps growing, the plugins stay.
func (h *Handlers) DeleteRunnerLogin(ctx context.Context, _ gen.DeleteRunnerLoginRequestObject) (gen.DeleteRunnerLoginResponseObject, error) {
	if err := h.enabled(); err != nil {
		return nil, err
	}
	_, err := h.write(ctx, func(row *sqlcgen.RunnerLogin) error {
		row.Version++
		row.GitName, row.GitNameVersion = nil, 0
		row.GitEmail, row.GitEmailVersion = nil, 0
		row.GhTokenCiphertext, row.GhTokenVersion = nil, 0
		row.SigningKeyCiphertext, row.SigningPublicKey, row.SigningKeyVersion = nil, nil, 0
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteRunnerLogin204Response{}, nil
}

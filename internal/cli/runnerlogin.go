// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const runnerLoginPath = "/runner-login"

// GetRunnerLogin reads the stored GitHub login. The answer holds no secret.
func (c *Client) GetRunnerLogin(ctx context.Context) (gen.RunnerLogin, error) {
	var out gen.RunnerLogin
	err := c.do(ctx, http.MethodGet, runnerLoginPath, nil, nil, &out)
	return out, err
}

// UpdateRunnerLogin changes the fields the body names.
func (c *Client) UpdateRunnerLogin(ctx context.Context, in gen.RunnerLoginUpdate) (gen.RunnerLogin, error) {
	var out gen.RunnerLogin
	err := c.do(ctx, http.MethodPatch, runnerLoginPath, nil, in, &out)
	return out, err
}

// DeleteRunnerLogin deletes the stored login. The hosts keep their copy.
func (c *Client) DeleteRunnerLogin(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, runnerLoginPath, nil, nil, nil)
}

// Limits of the files a stored login comes from.
const (
	maxGhTokenFile    = 4096
	maxSigningKeyFile = 16384
	maxPluginsFile    = 64 << 10
)

// ReadTokenFile reads a GitHub token from a file. An error names the file and never the content.
func ReadTokenFile(path string) (string, error) {
	data, err := readLimited(path, maxGhTokenFile)
	if err != nil {
		return "", fmt.Errorf("the token file %s: %w", path, err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", fmt.Errorf("the token file %s is empty", path)
	}
	return token, nil
}

// ReadSigningKeyFile reads a signing key from a file. An error names the file and never the content.
func ReadSigningKeyFile(path string) (string, error) {
	data, err := readLimited(path, maxSigningKeyFile)
	if err != nil {
		return "", fmt.Errorf("the signing key file %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("the signing key file %s is empty", path)
	}
	return string(data), nil
}

// ReadPluginsFile reads the list of plugins from a file with one JSON array. An empty array is a
// list without plugins.
func ReadPluginsFile(path string) ([]gen.HostSetupPlugin, error) {
	data, err := readLimited(path, maxPluginsFile)
	if err != nil {
		return nil, fmt.Errorf("the plugins file %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var out []gen.HostSetupPlugin
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, fmt.Errorf("the plugins file %s is not a JSON array of plugins with marketplace, plugin and an optional ref", path)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the plugins file %s holds more than one JSON value: use one array", path)
	}
	return out, nil
}

// MissingLogin names the values of a login that neither the store nor the setup form has.
func MissingLogin(stored gen.RunnerLogin, form gen.HostSetup) []string {
	has := func(stored bool, sent *string) bool { return stored || (sent != nil && strings.TrimSpace(*sent) != "") }
	var out []string
	for _, v := range []struct {
		name string
		ok   bool
	}{
		{"git name", has(stored.GitName != nil, form.GitName)},
		{"git email", has(stored.GitEmail != nil, form.GitEmail)},
		{"signing key", has(stored.SigningPublicKey != nil, form.SigningKey)},
		{"GitHub token", has(stored.GhTokenSet, form.GhToken)},
	} {
		if !v.ok {
			out = append(out, v.name)
		}
	}
	return out
}

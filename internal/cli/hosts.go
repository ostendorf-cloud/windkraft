// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const (
	// MaxPrivateKey is the most bytes of a private key the API takes.
	MaxPrivateKey = 8000
	// maxSetupFile is the most bytes the client reads from a setup file.
	maxSetupFile = 1 << 20
)

func hostPath(id uuid.UUID) string { return "/hosts/" + id.String() }

// ListHosts returns all hosts, following the cursor.
func (c *Client) ListHosts(ctx context.Context) ([]gen.Host, error) {
	var out []gen.Host
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.HostList
		if err := c.do(ctx, http.MethodGet, "/hosts", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// GetHost returns one host by its ID.
func (c *Client) GetHost(ctx context.Context, id uuid.UUID) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodGet, hostPath(id), nil, nil, &out)
	return out, err
}

// FindHost returns the host a person names by ID or by name. The name is compared as it is first, then
// without regard to case. It is an error when the name fits no host or more than one.
func (c *Client) FindHost(ctx context.Context, ref string) (gen.Host, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gen.Host{}, errors.New("the host is empty")
	}
	hosts, err := c.ListHosts(ctx)
	if err != nil {
		return gen.Host{}, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		for _, h := range hosts {
			if h.Id == id {
				return h, nil
			}
		}
		return gen.Host{}, fmt.Errorf("no host with the ID %s", ref)
	}
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []gen.Host
		for _, h := range hosts {
			if same(h.Name, ref) {
				found = append(found, h)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return gen.Host{}, fmt.Errorf("%d hosts are named %q: use the ID", len(found), ref)
		}
	}
	return gen.Host{}, fmt.Errorf("no host named %q", ref)
}

// CreateHost adds a host. The answer holds the public key, never the private one.
func (c *Client) CreateHost(ctx context.Context, in gen.HostCreate) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodPost, "/hosts", nil, in, &out)
	return out, err
}

// ReplaceHost writes the whole host. A field the body leaves out is reset, except the key: without
// key_source it stays. Change a host with ChangeHost.
func (c *Client) ReplaceHost(ctx context.Context, id uuid.UUID, in gen.HostUpdate) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodPut, hostPath(id), nil, in, &out)
	return out, err
}

// DeleteHost removes the record of a host. A runner that was set up on the host stays on it.
func (c *Client) DeleteHost(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodDelete, hostPath(id), nil, nil, nil)
}

// CreateHostCommand makes the command that adds a machine as the host. It ends a command that was
// made before.
func (c *Client) CreateHostCommand(ctx context.Context, id uuid.UUID) (gen.HostCommand, error) {
	var out gen.HostCommand
	err := c.do(ctx, http.MethodPost, hostPath(id)+"/command", nil, nil, &out)
	return out, err
}

// HostUpdateOf copies the fields of a read host that a write takes. It sets no key_source and no
// private_key, so the key stays.
func HostUpdateOf(h gen.Host) gen.HostUpdate {
	return gen.HostUpdate{Name: h.Name, Address: h.Address, Port: h.Port, LoginUser: h.LoginUser}
}

// ChangeHost reads a host, lets change edit what the API takes, and writes the whole object back. The
// API has no change of single fields, so a change made in the web app between the read and the write
// is lost.
func (c *Client) ChangeHost(ctx context.Context, ref string, change func(*gen.HostUpdate) error) (gen.Host, error) {
	found, err := c.FindHost(ctx, ref)
	if err != nil {
		return gen.Host{}, err
	}
	// The list may be a little older than the host: read it again before the write.
	h, err := c.GetHost(ctx, found.Id)
	if err != nil {
		return gen.Host{}, err
	}
	in := HostUpdateOf(h)
	if err := change(&in); err != nil {
		return gen.Host{}, err
	}
	return c.ReplaceHost(ctx, h.Id, in)
}

// ConfirmHostKey pins the key the host showed. The server pins it only when the fingerprint is the one
// it holds.
func (c *Client) ConfirmHostKey(ctx context.Context, id uuid.UUID, fingerprint string) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodPost, hostPath(id)+"/host-key", nil, gen.HostKeyConfirm{Fingerprint: fingerprint}, &out)
	return out, err
}

// ForgetHostKey removes the pinned and the shown host key.
func (c *Client) ForgetHostKey(ctx context.Context, id uuid.UUID) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodDelete, hostPath(id)+"/host-key", nil, nil, &out)
	return out, err
}

// StartHostOperation starts an operation in the background. The answer is 202 with the operation
// running.
func (c *Client) StartHostOperation(ctx context.Context, hostID uuid.UUID, in gen.HostOperationStart) (gen.HostOperation, error) {
	var out gen.HostOperation
	err := c.do(ctx, http.MethodPost, hostPath(hostID)+"/operations", nil, in, &out)
	return out, err
}

// GetHostOperation reads one operation of a host with the result of each step.
func (c *Client) GetHostOperation(ctx context.Context, hostID, opID uuid.UUID) (gen.HostOperation, error) {
	var out gen.HostOperation
	err := c.do(ctx, http.MethodGet, hostPath(hostID)+"/operations/"+opID.String(), nil, nil, &out)
	return out, err
}

// WaitHostOperation reads an operation every `every` until its state is no longer running or ctx ends.
// onStep is called for every step whose state or message is new since the poll before, in the order of
// the steps; the first poll reports every step that is not pending. On a canceled ctx it returns the
// last operation it read and the error of ctx.
func (c *Client) WaitHostOperation(ctx context.Context, hostID, opID uuid.UUID, every time.Duration, onStep func(gen.HostStep)) (gen.HostOperation, error) {
	type seen struct {
		state   gen.HostStepState
		message string
	}
	last := map[string]seen{}
	var op gen.HostOperation
	for {
		// A failed read keeps the last operation that was read.
		read, err := c.GetHostOperation(ctx, hostID, opID)
		if err != nil {
			return op, err
		}
		op = read
		for _, s := range op.Steps {
			now := seen{s.State, s.Message}
			if prev, ok := last[s.Key]; ok && prev == now {
				continue
			}
			if _, ok := last[s.Key]; !ok && s.State == gen.HostStepStatePending && s.Message == "" {
				continue
			}
			last[s.Key] = now
			if onStep != nil {
				onStep(s)
			}
		}
		if op.State != gen.HostOperationStateRunning {
			return op, nil
		}
		select {
		case <-ctx.Done():
			return op, ctx.Err()
		case <-time.After(every):
		}
	}
}

// ReadPrivateKeyFile reads the private key of a host from a file. It refuses an empty file and a file
// over MaxPrivateKey bytes. An error names the file and never the content.
func ReadPrivateKeyFile(path string) (string, error) {
	data, err := readLimited(path, MaxPrivateKey)
	if err != nil {
		return "", fmt.Errorf("the private key file %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("the private key file %s is empty", path)
	}
	return string(data), nil
}

// readLimited reads a file of at most limit bytes. The error says why and never holds the content.
func readLimited(path string, limit int) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // The person names the path.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("does not exist")
		}
		if errors.Is(err, fs.ErrPermission) {
			return nil, errors.New("is not readable: permission denied")
		}
		return nil, errors.New("cannot be read")
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, errors.New("cannot be read")
	}
	if len(data) > limit {
		return nil, fmt.Errorf("is larger than %d bytes", limit)
	}
	return data, nil
}

// ReadHostSetupFile reads the form of a setup from a file with one JSON object. An unknown field and a
// field of the wrong type are errors. An error names the file and the field or the offset and never a
// value of the file, because the file holds secrets.
func ReadHostSetupFile(path string) (gen.HostSetup, error) {
	data, err := readLimited(path, maxSetupFile)
	if err != nil {
		return gen.HostSetup{}, fmt.Errorf("the setup file %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return gen.HostSetup{}, fmt.Errorf("the setup file %s is empty", path)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var setup gen.HostSetup
	if err := dec.Decode(&setup); err != nil {
		return gen.HostSetup{}, setupFileError(path, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return gen.HostSetup{}, fmt.Errorf("the setup file %s holds more than one JSON value: use one object", path)
	}
	return setup, nil
}

// setupFileError describes a decoding error without any value of the file.
func setupFileError(path string, err error) error {
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &typeErr):
		if typeErr.Field == "" {
			return fmt.Errorf("the setup file %s is not one JSON object", path)
		}
		return fmt.Errorf("the setup file %s: the field %s has the wrong type, use %s", path, typeErr.Field, typeErr.Type.String())
	case errors.As(err, &syntaxErr):
		return fmt.Errorf("the setup file %s is not valid JSON at byte %d", path, syntaxErr.Offset)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("the setup file %s ends before its JSON object does", path)
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("the setup file %s has the unknown field %s", path, name)
	}
	return fmt.Errorf("the setup file %s cannot be read as a setup", path)
}

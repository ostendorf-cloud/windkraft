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
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// maxSetupFile is the most bytes the client reads from a setup file.
const maxSetupFile = 1 << 20

func hostPath(id uuid.UUID) string { return "/hosts/" + id.String() }

// ListHosts returns all hosts, following the cursor.
func (c *Client) ListHosts(ctx context.Context) ([]gen.Host, error) {
	var out []gen.Host
	err := walkPages(ctx, c, "/hosts", url.Values{}, allPages, func(page gen.HostList) (int, *string) {
		out = append(out, page.Items...)
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetHost returns one host by its ID.
func (c *Client) GetHost(ctx context.Context, id uuid.UUID) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodGet, hostPath(id), nil, nil, &out)
	return out, err
}

// FindHost returns the host a person names by ID or by name, by the rule of find.
func (c *Client) FindHost(ctx context.Context, ref string) (gen.Host, error) {
	return find(ctx, "host", ref, c.ListHosts, func(h gen.Host) (uuid.UUID, string) { return h.Id, h.Name })
}

// CreateHost adds a host. CreateHostCommand then gives the command that adds its machine.
func (c *Client) CreateHost(ctx context.Context, in gen.HostCreate) (gen.Host, error) {
	var out gen.Host
	err := c.do(ctx, http.MethodPost, "/hosts", nil, in, &out)
	return out, err
}

// ReplaceHost renames a host.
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
	setup, err := readSetupFile(path)
	if err != nil {
		return gen.HostSetup{}, err
	}
	if setup.AddAgent != nil && (!setup.AddAgent.Valid() || setup != (gen.HostSetup{AddAgent: setup.AddAgent})) || setup.AddAgent == nil && setup.Agents == nil {
		return gen.HostSetup{}, fmt.Errorf("the setup file %s needs agents or only add_agent (claude, codex or antigravity)", path)
	}
	return setup, nil
}

// ReadRentalSetupFile is ReadHostSetupFile for a rented server. Its agent programs come from the
// slots, so the file needs no agents, and add_agent is refused because nothing is set up yet.
func ReadRentalSetupFile(path string) (gen.HostSetup, error) {
	setup, err := readSetupFile(path)
	if err != nil {
		return gen.HostSetup{}, err
	}
	if setup.AddAgent != nil {
		return gen.HostSetup{}, fmt.Errorf("the setup file %s has add_agent, which needs a host that is set up. The slots name the agent programs of a rental", path)
	}
	return setup, nil
}

func readSetupFile(path string) (gen.HostSetup, error) {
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

// HostDetails keeps the host fields and includes the report of its linked runner when readable.
type HostDetails struct {
	gen.Host
	Runner *gen.Runner `json:"runner,omitempty"`
}

// HostDetails reads the runner separately so a host stays readable without access to runners.
func (c *Client) HostDetails(ctx context.Context, id uuid.UUID) (HostDetails, error) {
	h, err := c.GetHost(ctx, id)
	out := HostDetails{Host: h}
	if err == nil && h.RunnerId != nil {
		if r, e := c.GetRunner(ctx, *h.RunnerId); e == nil {
			out.Runner = &r
		}
	}
	return out, err
}
